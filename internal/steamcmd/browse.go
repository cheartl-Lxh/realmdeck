package steamcmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var reBrowseID = regexp.MustCompile(`filedetails/\?id=([0-9]{5,15})`)

// BrowseWorkshopRankings returns popular Steam Workshop mods or collections.
// Uses official IPublishedFileService/QueryFiles/v1/ when apiKey is set; otherwise falls back to
// extracting IDs from Steam Community's public browse page and enriching via GetPublishedFileDetails/v1/.
func BrowseWorkshopRankings(ctx context.Context, client *http.Client, apiBase, appID, apiKey, kind, sortBy string, page int) ([]WorkshopItem, string, error) {
	if strings.TrimSpace(apiBase) == "" {
		apiBase = DefaultSteamAPIBase
	}
	apiBase = strings.TrimRight(apiBase, "/")
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	if page < 1 {
		page = 1
	}
	if kind != "collections" {
		kind = "mods"
	}
	if sortBy != "popular" && sortBy != "updated" {
		sortBy = "trend"
	}

	var ids []string
	source := "community"
	var err error
	if strings.TrimSpace(apiKey) != "" {
		source = "webapi"
		ids, err = queryRankedIDsWebAPI(ctx, client, apiBase, appID, apiKey, kind, sortBy, page)
	} else {
		ids, err = queryRankedIDsCommunity(ctx, client, appID, kind, sortBy, page)
	}
	if err != nil {
		return nil, source, err
	}
	if len(ids) == 0 {
		return []WorkshopItem{}, source, nil
	}
	if len(ids) > 20 {
		ids = ids[:20]
	}

	details, err := fetchPublishedDetailsBatch(ctx, client, apiBase, ids)
	if err != nil {
		return nil, source, err
	}
	byID := make(map[string]steamPublishedDetail, len(details))
	for _, d := range details {
		byID[d.PublishedFileID] = d
	}

	expAppInt, _ := strconv.Atoi(appID)
	out := make([]WorkshopItem, 0, len(ids))
	for _, id := range ids {
		d, ok := byID[id]
		if !ok || d.Result != 1 {
			continue
		}
		sz, _ := strconv.ParseInt(strings.Trim(string(d.FileSize), `" `), 10, 64)
		var tags []string
		for _, tg := range d.Tags {
			if t := strings.TrimSpace(tg.Tag); t != "" {
				tags = append(tags, t)
			}
		}
		title := strings.TrimSpace(d.Title)
		if title == "" {
			title = id
		}
		itemApp := d.ConsumerAppID
		if itemApp == 0 {
			itemApp = d.CreatorAppID
		}
		out = append(out, WorkshopItem{
			PublishedFileID: id,
			Title:           title,
			Description:     cleanSteamDesc(d.Description, 140),
			Tags:            tags,
			FileSize:        sz,
			ConsumerAppID:   itemApp,
			PreviewURL:      d.PreviewURL,
			TimeUpdated:     d.TimeUpdated,
			Subscriptions:   d.Subscriptions,
			AppMatch:        expAppInt == 0 || itemApp == expAppInt,
		})
	}
	return out, source, nil
}

func queryRankedIDsWebAPI(ctx context.Context, client *http.Client, apiBase, appID, apiKey, kind, sortBy string, page int) ([]string, error) {
	queryType := "1" // RankedByTrend
	switch sortBy {
	case "popular":
		queryType = "9" // RankedByTotalUniqueSubscriptions
	case "updated":
		queryType = "12" // RankedByLastUpdatedDate
	}
	fileType := "0" // items/mods
	if kind == "collections" {
		fileType = "2"
	}
	q := url.Values{}
	q.Set("key", apiKey)
	q.Set("appid", appID)
	q.Set("query_type", queryType)
	q.Set("filetype", fileType)
	q.Set("numperpage", "20")
	q.Set("page", strconv.Itoa(page))
	q.Set("return_metadata", "false")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/IPublishedFileService/QueryFiles/v1/?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "RealmDeck/0.5")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("查询 Steam 排行失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Steam QueryFiles API 返回 HTTP %d（请检查 Web API Key 是否有效）", resp.StatusCode)
	}
	var payload struct {
		Response struct {
			PublishedFileDetails []struct {
				PublishedFileID string `json:"publishedfileid"`
			} `json:"publishedfiledetails"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(payload.Response.PublishedFileDetails))
	for _, it := range payload.Response.PublishedFileDetails {
		if it.PublishedFileID != "" {
			ids = append(ids, it.PublishedFileID)
		}
	}
	return ids, nil
}

func queryRankedIDsCommunity(ctx context.Context, client *http.Client, appID, kind, sortBy string, page int) ([]string, error) {
	section := "readytouseitems"
	if kind == "collections" {
		section = "collections"
	}
	browseSort := "trend"
	switch sortBy {
	case "popular":
		browseSort = "mostrecent"
		if kind == "collections" {
			browseSort = "toprated"
		} else {
			browseSort = "totaluniquesubscribers"
		}
	case "updated":
		browseSort = "lastupdated"
	}
	u := fmt.Sprintf("https://steamcommunity.com/workshop/browse/?appid=%s&browsesort=%s&section=%s&actualsort=%s&days=7&p=%d",
		url.QueryEscape(appID), browseSort, section, browseSort, page)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; RealmDeck/0.5)")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("访问 Steam 创意工坊排行失败（可在「Steam 凭证设置」填写 Web API Key 或直接粘贴模组链接）: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Steam 创意工坊返回 HTTP %d（可填写 Steam Web API Key 走官方接口）", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var ids []string
	for _, m := range reBrowseID.FindAllStringSubmatch(string(body), 80) {
		id := m[1]
		if id == appID || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= 20 {
			break
		}
	}
	return ids, nil
}
