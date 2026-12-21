package steamcmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const DefaultSteamAPIBase = "https://api.steampowered.com"

var (
	reWorkshopDigits = regexp.MustCompile(`^[0-9]{5,15}$`)
	reBBCode         = regexp.MustCompile(`\[/?[a-zA-Z0-9_=*#:/.\s-]+\]`)
	reMultiSpace     = regexp.MustCompile(`\s+`)
	reItemDLStart    = regexp.MustCompile(`(?i)downloading item\s+([0-9]{5,15})`)
	reItemDLSuccess  = regexp.MustCompile(`(?i)success\.\s*downloaded item\s+([0-9]{5,15})`)
	reItemDLFail     = regexp.MustCompile(`(?i)error!\s*download item\s+([0-9]{5,15})\s*failed(?:\s*\(([^)]*)\))?`)
)

func cleanSteamDesc(raw string, maxRunes int) string {
	s := reBBCode.ReplaceAllString(raw, " ")
	s = reMultiSpace.ReplaceAllString(strings.TrimSpace(s), " ")
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

// WorkshopItem describes one resolved Steam Workshop item.
type WorkshopItem struct {
	PublishedFileID  string   `json:"published_file_id"`
	Title            string   `json:"title"`
	Description      string   `json:"description,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	FileSize         int64    `json:"file_size"`
	ConsumerAppID    int      `json:"consumer_app_id"`
	PreviewURL       string   `json:"preview_url,omitempty"`
	TimeUpdated      int64    `json:"time_updated,omitempty"`
	Subscriptions    int64    `json:"subscriptions,omitempty"`
	AppMatch         bool     `json:"app_match"`
	AlreadyInstalled bool     `json:"already_installed,omitempty"`
}

// WorkshopResolveResult contains metadata for either a single item or an expanded collection.
type WorkshopResolveResult struct {
	Kind        string         `json:"kind"` // item | collection
	RootID      string         `json:"root_id"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	AppID       string         `json:"app_id"`
	Items       []WorkshopItem `json:"items"`
	Warnings    []string       `json:"warnings,omitempty"`
	TotalSize   int64          `json:"total_size"`
}

// ParseWorkshopRef extracts a numeric Steam Workshop publishedfileid from an ID or URL.
func ParseWorkshopRef(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("请输入创意工坊模组或合集的 ID / 链接")
	}
	if reWorkshopDigits.MatchString(s) {
		return s, nil
	}
	if strings.Contains(s, "://") || strings.Contains(s, "steamcommunity.com") {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err == nil {
			if id := strings.TrimSpace(u.Query().Get("id")); reWorkshopDigits.MatchString(id) {
				return id, nil
			}
		}
	}
	return "", fmt.Errorf("无法识别的创意工坊 ID 或链接 %q", raw)
}

// ResolveWorkshopTarget expands a single Workshop item or collection (including nested collections up to depth 2)
// using Steam Web API ISteamRemoteStorage endpoints.
func ResolveWorkshopTarget(ctx context.Context, client *http.Client, apiBase, expectedAppID, input string) (WorkshopResolveResult, error) {
	rootID, err := ParseWorkshopRef(input)
	if err != nil {
		return WorkshopResolveResult{}, err
	}
	if expectedAppID != "" && rootID == expectedAppID {
		return WorkshopResolveResult{}, fmt.Errorf("%s 是游戏本体 AppID，不是模组或合集 ID；请粘贴具体创意工坊链接，或点击下方「热门排行」浏览", rootID)
	}
	if strings.TrimSpace(apiBase) == "" {
		apiBase = DefaultSteamAPIBase
	}
	apiBase = strings.TrimRight(apiBase, "/")
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}

	out := WorkshopResolveResult{
		RootID: rootID,
		AppID:  expectedAppID,
	}

	seenItems := map[string]bool{}
	seenCols := map[string]bool{}
	var itemIDs []string
	var collect func(colID string, depth int) error
	collect = func(colID string, depth int) error {
		if depth > 2 || seenCols[colID] {
			return nil
		}
		seenCols[colID] = true
		col, err := fetchCollectionDetails(ctx, client, apiBase, colID)
		if err != nil || col.Result != 1 {
			return err
		}
		for _, ch := range col.Children {
			id := strings.TrimSpace(ch.PublishedFileID)
			if id == "" {
				continue
			}
			// filetype 2 denotes a nested Steam Workshop collection.
			if ch.FileType == 2 {
				_ = collect(id, depth+1)
				continue
			}
			if !seenItems[id] {
				seenItems[id] = true
				itemIDs = append(itemIDs, id)
			}
		}
		return nil
	}

	if col, err := fetchCollectionDetails(ctx, client, apiBase, rootID); err == nil && col.Result == 1 {
		out.Kind = "collection"
		_ = collect(rootID, 0)
	} else {
		out.Kind = "item"
		itemIDs = []string{rootID}
	}

	if len(itemIDs) == 0 {
		return WorkshopResolveResult{}, fmt.Errorf("合集 %s 内未发现任何可下载模组条目", rootID)
	}

	// Fetch root title separately when resolving a collection so we can label the pack accurately.
	fetchIDs := append([]string{}, itemIDs...)
	if out.Kind == "collection" {
		fetchIDs = append(fetchIDs, rootID)
	}
	details, err := fetchPublishedDetailsBatch(ctx, client, apiBase, fetchIDs)
	if err != nil {
		return WorkshopResolveResult{}, err
	}

	detailByID := make(map[string]steamPublishedDetail, len(details))
	for _, d := range details {
		detailByID[d.PublishedFileID] = d
	}

	expAppInt, _ := strconv.Atoi(expectedAppID)
	if rootDet, ok := detailByID[rootID]; ok {
		if strings.TrimSpace(rootDet.Title) != "" {
			out.Title = strings.TrimSpace(rootDet.Title)
		} else {
			out.Title = "Workshop-" + rootID
		}
		out.Description = cleanSteamDesc(rootDet.Description, 280)
	} else {
		out.Title = "Workshop-" + rootID
	}

	var matched []WorkshopItem
	var warnings []string
	var totalSize int64
	for _, id := range itemIDs {
		d, ok := detailByID[id]
		if !ok || d.Result != 1 {
			warnings = append(warnings, fmt.Sprintf("条目 %s 查询失败或已被设为私密/删除", id))
			continue
		}
		appID := d.ConsumerAppID
		if appID == 0 {
			appID = d.CreatorAppID
		}
		appMatch := expAppInt == 0 || appID == expAppInt
		if !appMatch {
			warnings = append(warnings, fmt.Sprintf("%s (%s) 属于 AppID %d，非目标游戏 %s", d.Title, id, appID, expectedAppID))
		}
		sz, _ := strconv.ParseInt(strings.Trim(string(d.FileSize), `" `), 10, 64)
		title := strings.TrimSpace(d.Title)
		if title == "" {
			title = id
		}
		var tags []string
		for _, tg := range d.Tags {
			if t := strings.TrimSpace(tg.Tag); t != "" {
				tags = append(tags, t)
			}
		}
		matched = append(matched, WorkshopItem{
			PublishedFileID: id,
			Title:           title,
			Description:     cleanSteamDesc(d.Description, 140),
			Tags:            tags,
			FileSize:        sz,
			ConsumerAppID:   appID,
			PreviewURL:      d.PreviewURL,
			TimeUpdated:     d.TimeUpdated,
			Subscriptions:   d.Subscriptions,
			AppMatch:        appMatch,
		})
		totalSize += sz
	}
	if len(matched) == 0 {
		return WorkshopResolveResult{}, fmt.Errorf("未找到有效的创意工坊条目（请确认链接或 ID %s 是否公开）", rootID)
	}
	out.Items = matched
	out.Warnings = warnings
	out.TotalSize = totalSize
	return out, nil
}

// DownloadWorkshopItems runs a batched SteamCMD command anonymously.
func DownloadWorkshopItems(ctx context.Context, steamBin, stageDir, appID string, ids []string, progress func(pct int, msg string)) (map[string]string, error) {
	dirs, _, err := DownloadWorkshopItemsWithAuth(ctx, steamBin, stageDir, appID, ids, Auth{}, progress)
	return dirs, err
}

// DownloadWorkshopItemsWithAuth runs SteamCMD using optional credentials (anonymous when empty),
// preserves any items that succeeded on disk even if SteamCMD exits non-zero, and retries missing
// items once (up to 10 items) to survive transient exit-7 timeouts.
func DownloadWorkshopItemsWithAuth(ctx context.Context, steamBin, stageDir, appID string, ids []string, auth Auth, progress func(pct int, msg string)) (map[string]string, map[string]string, error) {
	if len(ids) == 0 {
		return nil, nil, fmt.Errorf("no workshop ids specified")
	}
	if err := os.MkdirAll(stageDir, 0o750); err != nil {
		return nil, nil, err
	}
	cleanIDs := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, raw := range ids {
		id, err := ParseWorkshopRef(raw)
		if err != nil {
			return nil, nil, err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		cleanIDs = append(cleanIDs, id)
	}

	runBatch := func(batchIDs []string, doneOffset int, total int) error {
		args := []string{"+force_install_dir", stageDir}
		if strings.TrimSpace(auth.Username) != "" {
			if auth.Password != "" {
				args = append(args, "+login", strings.TrimSpace(auth.Username), auth.Password)
			} else {
				args = append(args, "+login", strings.TrimSpace(auth.Username))
			}
		} else {
			args = append(args, "+login", "anonymous")
		}
		for _, id := range batchIDs {
			args = append(args, "+workshop_download_item", appID, id, "validate")
		}
		args = append(args, "+quit")

		doneCount := doneOffset
		return Run(ctx, steamBin, args, func(line string) {
			if m := reItemDLStart.FindStringSubmatch(line); len(m) == 2 && progress != nil {
				progress(-1, fmt.Sprintf("[item:%s:downloading] 正在下载模组 %s…", m[1], m[1]))
				return
			}
			if m := reItemDLSuccess.FindStringSubmatch(line); len(m) == 2 {
				doneCount++
				if progress != nil {
					pct := 20 + int(float64(doneCount)/float64(total)*65)
					if pct > 85 {
						pct = 85
					}
					progress(pct, fmt.Sprintf("[item:%s:installed] 已完成下载 %d / %d（%s）", m[1], doneCount, total, m[1]))
				}
				return
			}
			if m := reItemDLFail.FindStringSubmatch(line); len(m) >= 2 && progress != nil {
				reason := "下载失败"
				if len(m) >= 3 && strings.TrimSpace(m[2]) != "" {
					reason = strings.TrimSpace(m[2])
				}
				progress(-1, fmt.Sprintf("[item:%s:failed:%s] 模组 %s 下载失败（%s）", m[1], reason, m[1], reason))
				return
			}
			if pctVal, ok := ParseProgressPercent(line); ok && progress != nil {
				pct := 20 + int(pctVal*0.65)
				if pct > 85 {
					pct = 85
				}
				progress(pct, line)
			}
		})
	}

	if progress != nil {
		loginMode := "匿名模式"
		if strings.TrimSpace(auth.Username) != "" {
			loginMode = "账号 " + strings.TrimSpace(auth.Username)
		}
		progress(20, fmt.Sprintf("正在通过 SteamCMD（%s）拉取 %d 个创意工坊模组…", loginMode, len(cleanIDs)))
	}
	batchErr := runBatch(cleanIDs, 0, len(cleanIDs))

	out := make(map[string]string, len(cleanIDs))
	var missing []string
	for _, id := range cleanIDs {
		itemDir := filepath.Join(stageDir, "steamapps", "workshop", "content", appID, id)
		if _, statErr := os.Stat(itemDir); statErr == nil {
			out[id] = itemDir
		} else {
			missing = append(missing, id)
		}
	}

	failed := map[string]string{}
	if len(missing) > 0 && len(missing) <= 10 && ctx.Err() == nil {
		if progress != nil {
			progress(-1, fmt.Sprintf("检测到 %d 个模组未落盘，正在自动单条重试…", len(missing)))
		}
		for _, id := range missing {
			if progress != nil {
				progress(-1, fmt.Sprintf("[item:%s:downloading] 正在重试模组 %s…", id, id))
			}
			rErr := runBatch([]string{id}, len(out), len(cleanIDs))
			itemDir := filepath.Join(stageDir, "steamapps", "workshop", "content", appID, id)
			if _, statErr := os.Stat(itemDir); statErr == nil {
				out[id] = itemDir
				if progress != nil {
					progress(-1, fmt.Sprintf("[item:%s:installed] 重试成功：%s", id, id))
				}
			} else {
				reason := "下载未落盘"
				if rErr != nil {
					reason = rErr.Error()
				} else if batchErr != nil {
					reason = batchErr.Error()
				}
				failed[id] = reason
				if progress != nil {
					progress(-1, fmt.Sprintf("[item:%s:failed:%s] 模组 %s 重试失败", id, reason, id))
				}
			}
		}
	} else if len(missing) > 0 {
		reason := "下载未落盘"
		if batchErr != nil {
			reason = batchErr.Error()
		}
		for _, id := range missing {
			failed[id] = reason
		}
	}

	if len(out) == 0 {
		if batchErr != nil {
			return nil, failed, batchErr
		}
		return nil, failed, fmt.Errorf("未成功下载任何创意工坊模组")
	}
	return out, failed, nil
}

// FindBestTModInWorkshopDir chooses the newest version .tmod file from a downloaded Steam Workshop item folder.
func FindBestTModInWorkshopDir(itemDir string) (string, error) {
	type candidate struct {
		path    string
		verDir  string
		modTime time.Time
	}
	var cands []candidate
	err := filepath.WalkDir(itemDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".tmod") {
			return nil
		}
		rel, _ := filepath.Rel(itemDir, p)
		rel = filepath.ToSlash(rel)
		parts := strings.Split(rel, "/")
		verDir := ""
		if len(parts) > 1 {
			verDir = parts[0]
		}
		var mt time.Time
		if info, infoErr := d.Info(); infoErr == nil {
			mt = info.ModTime()
		}
		cands = append(cands, candidate{path: p, verDir: verDir, modTime: mt})
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(cands) == 0 {
		return "", fmt.Errorf("目录 %s 下未找到 .tmod 文件", itemDir)
	}
	sort.Slice(cands, func(i, j int) bool {
		// Higher dotted version folder (e.g. "2024.10" vs "2023.8") wins; root/unversioned loses to versioned folders.
		if cands[i].verDir != cands[j].verDir {
			if cands[i].verDir == "" {
				return false
			}
			if cands[j].verDir == "" {
				return true
			}
			return compareVersionStrings(cands[i].verDir, cands[j].verDir) > 0
		}
		return cands[i].modTime.After(cands[j].modTime)
	})
	return cands[0].path, nil
}

func compareVersionStrings(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		var sa, sb string
		if i < len(pa) {
			sa = pa[i]
			va, _ = strconv.Atoi(sa)
		}
		if i < len(pb) {
			sb = pb[i]
			vb, _ = strconv.Atoi(sb)
		}
		if va != vb {
			if va > vb {
				return 1
			}
			return -1
		}
		if sa != sb {
			if sa > sb {
				return 1
			}
			return -1
		}
	}
	return 0
}

type steamCollectionChild struct {
	PublishedFileID string `json:"publishedfileid"`
	SortOrder       int    `json:"sortorder"`
	FileType        int    `json:"filetype"`
}

type steamCollectionDetail struct {
	PublishedFileID string                 `json:"publishedfileid"`
	Result          int                    `json:"result"`
	Children        []steamCollectionChild `json:"children"`
}

type steamPublishedTag struct {
	Tag string `json:"tag"`
}

type steamPublishedDetail struct {
	PublishedFileID string              `json:"publishedfileid"`
	Result          int                 `json:"result"`
	CreatorAppID    int                 `json:"creator_app_id"`
	ConsumerAppID   int                 `json:"consumer_app_id"`
	FileSize        json.RawMessage     `json:"file_size"`
	PreviewURL      string              `json:"preview_url"`
	Title           string              `json:"title"`
	Description     string              `json:"description"`
	Tags            []steamPublishedTag `json:"tags"`
	Subscriptions   int64               `json:"subscriptions"`
	TimeUpdated     int64               `json:"time_updated"`
}

func fetchCollectionDetails(ctx context.Context, client *http.Client, apiBase, colID string) (steamCollectionDetail, error) {
	form := url.Values{}
	form.Set("collectioncount", "1")
	form.Set("publishedfileids[0]", colID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiBase+"/ISteamRemoteStorage/GetCollectionDetails/v1/", strings.NewReader(form.Encode()))
	if err != nil {
		return steamCollectionDetail{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "RealmDeck/0.5")
	resp, err := client.Do(req)
	if err != nil {
		return steamCollectionDetail{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return steamCollectionDetail{}, fmt.Errorf("steam collection API returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Response struct {
			CollectionDetails []steamCollectionDetail `json:"collectiondetails"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return steamCollectionDetail{}, err
	}
	if len(payload.Response.CollectionDetails) == 0 {
		return steamCollectionDetail{}, fmt.Errorf("empty collectiondetails response")
	}
	return payload.Response.CollectionDetails[0], nil
}

func fetchPublishedDetailsBatch(ctx context.Context, client *http.Client, apiBase string, ids []string) ([]steamPublishedDetail, error) {
	const chunkSize = 50
	var out []steamPublishedDetail
	for i := 0; i < len(ids); i += chunkSize {
		end := i + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[i:end]
		form := url.Values{}
		form.Set("itemcount", strconv.Itoa(len(chunk)))
		for idx, id := range chunk {
			form.Set(fmt.Sprintf("publishedfileids[%d]", idx), id)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiBase+"/ISteamRemoteStorage/GetPublishedFileDetails/v1/", strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", "RealmDeck/0.5")
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("steam published details request: %w", err)
		}
		var payload struct {
			Response struct {
				PublishedFileDetails []steamPublishedDetail `json:"publishedfiledetails"`
			} `json:"response"`
		}
		decErr := json.NewDecoder(resp.Body).Decode(&payload)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("steam published details API returned HTTP %d", resp.StatusCode)
		}
		if decErr != nil {
			return nil, fmt.Errorf("decode steam published details: %w", decErr)
		}
		out = append(out, payload.Response.PublishedFileDetails...)
	}
	return out, nil
}
