package players

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/mods"
)

type Detection struct {
	ServerKitInstalled bool   `json:"serverkit_installed"`
	HarmonyInstalled   bool   `json:"harmony_installed"`
	ServerKitURL       string `json:"serverkit_url,omitempty"`
	InventoryAvailable bool   `json:"inventory_available"`
	Note               string `json:"note"`
}

type InventoryItem struct {
	ItemID       string `json:"item_id"`
	Name         string `json:"name,omitempty"`
	Count        int    `json:"count"`
	Quality      int    `json:"quality,omitempty"`
	QualityColor string `json:"quality_color,omitempty"`
	Slot         int    `json:"slot,omitempty"`
}

type Inventory struct {
	PlayerID  string          `json:"player_id"`
	Belt      []InventoryItem `json:"belt"`
	Bag       []InventoryItem `json:"bag"`
	Equipment []InventoryItem `json:"equipment"`
}

// DetectServerKit checks enabled mod folders for optional ServerKit and 0_TFP_Harmony prerequisites.
func DetectServerKit(instDir, serverKitURL string) Detection {
	return DetectServerKitIn(instDir, filepath.Join(instDir, "server"), serverKitURL)
}

// DetectServerKitIn checks both <instDir>/mods and the resolved <serverDir>/Mods for ServerKit prerequisites.
func DetectServerKitIn(instDir, serverDir, serverKitURL string) Detection {
	det := Detection{ServerKitURL: strings.TrimSpace(serverKitURL)}
	scanDirs := []string{
		filepath.Join(instDir, "mods"),
		filepath.Join(serverDir, "Mods"),
	}
	for _, dir := range scanDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name, _, _ := mods.ParseModInfo(filepath.Join(dir, e.Name()))
			lower := strings.ToLower(e.Name() + " " + name)
			if strings.Contains(lower, "serverkit") {
				det.ServerKitInstalled = true
			}
			if strings.Contains(lower, "harmony") {
				det.HarmonyInstalled = true
			}
		}
	}
	switch {
	case det.ServerKitInstalled && det.HarmonyInstalled && det.ServerKitURL != "":
		det.InventoryAvailable = true
		det.Note = "ServerKit 与 0_TFP_Harmony 已就绪，可读取玩家背包（部分生态需关闭 EAC）"
	case det.ServerKitInstalled && !det.HarmonyInstalled:
		det.Note = "已检测到 ServerKit，但缺少 0_TFP_Harmony 依赖，背包查询暂不可用"
	case det.ServerKitInstalled && det.ServerKitURL == "":
		det.Note = "已检测到 ServerKit，请在实例配置中填写可选 serverkit_url 以启用背包读取"
	default:
		det.Note = "未安装 ServerKit（可选）：安装 ServerKit + 0_TFP_Harmony 并配置 serverkit_url 后可查看玩家背包"
	}
	return det
}

// ReadServerKitAppSettings inspects installed SdtdServerKit Config/appsettings.json if present.
func ReadServerKitAppSettings(instDir, serverDir string) (webURL, user, pass string) {
	scanDirs := []string{
		filepath.Join(instDir, "mods"),
		filepath.Join(serverDir, "Mods"),
	}
	for _, dir := range scanDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.Contains(strings.ToLower(e.Name()), "serverkit") {
				continue
			}
			cfgPath := filepath.Join(dir, e.Name(), "Config", "appsettings.json")
			raw, err := os.ReadFile(cfgPath)
			if err != nil {
				continue
			}
			var cfg struct {
				WebUrl   string `json:"WebUrl"`
				UserName string `json:"UserName"`
				Password string `json:"Password"`
			}
			if json.Unmarshal(raw, &cfg) == nil {
				return strings.TrimSpace(cfg.WebUrl), strings.TrimSpace(cfg.UserName), cfg.Password
			}
		}
	}
	return "", "", ""
}

// FetchInventory queries an optional ServerKit HTTP endpoint for player inventory data.
func FetchInventory(ctx context.Context, baseURL, playerID string) (*Inventory, error) {
	return FetchInventoryWithAuth(ctx, baseURL, "", "", playerID)
}

// FetchInventoryWithAuth supports both simple /api/players/{id}/inventory endpoints
// and real SdtdServerKit OAuth (/api/oauth/token + /api/Inventories/{id}) endpoints.
func FetchInventoryWithAuth(ctx context.Context, baseURL, user, pass, playerID string) (*Inventory, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("serverkit_url is not configured")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return nil, fmt.Errorf("invalid serverkit_url scheme")
	}
	client := &http.Client{Timeout: 6 * time.Second}

	// 1. Try simple direct endpoint (also used by lightweight mocks/custom bridges).
	directURL := base + "/api/players/" + url.PathEscape(playerID) + "/inventory"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, directURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query serverkit inventory: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		return decodeFlexibleInventory(resp.Body, playerID)
	}
	directStatus := resp.StatusCode
	_ = resp.Body.Close()

	// 2. Fall back to SdtdServerKit OAuth + /api/Inventories/{playerId} on 401/403/404.
	if directStatus != http.StatusNotFound && directStatus != http.StatusUnauthorized && directStatus != http.StatusForbidden {
		return nil, fmt.Errorf("serverkit returned HTTP %d", directStatus)
	}

	token, authErr := fetchServerKitToken(ctx, client, base, user, pass)
	if authErr != nil {
		return nil, fmt.Errorf("serverkit returned HTTP %d (%v)", directStatus, authErr)
	}

	invURL := base + "/api/Inventories/" + url.PathEscape(playerID)
	invReq, err := http.NewRequestWithContext(ctx, http.MethodGet, invURL, nil)
	if err != nil {
		return nil, err
	}
	invReq.Header.Set("Authorization", "Bearer "+token)
	invResp, err := client.Do(invReq)
	if err != nil {
		return nil, fmt.Errorf("query serverkit inventory: %w", err)
	}
	defer func() { _ = invResp.Body.Close() }()
	if invResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("serverkit returned HTTP %d", invResp.StatusCode)
	}
	return decodeFlexibleInventory(invResp.Body, playerID)
}

func fetchServerKitToken(ctx context.Context, client *http.Client, base, user, pass string) (string, error) {
	if strings.TrimSpace(user) == "" {
		user = "admin"
	}
	if pass == "" {
		pass = "123456"
	}
	form := url.Values{
		"grant_type": {"password"},
		"username":   {user},
		"password":   {pass},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("oauth token HTTP %d", resp.StatusCode)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return "", err
	}
	if tok.AccessToken == "" {
		return "", fmt.Errorf("empty access_token")
	}
	return tok.AccessToken, nil
}

type rawInvItem struct {
	ItemID           string `json:"item_id"`
	ItemName         string `json:"ItemName"`
	LocalizationName string `json:"LocalizationName"`
	Name             string `json:"name"`
	Count            int    `json:"Count"`
	CountLower       int    `json:"count"`
	Quality          int    `json:"Quality"`
	QualityLower     int    `json:"quality"`
	QualityColor     string `json:"QualityColor"`
	QualityColorLow  string `json:"quality_color"`
	Slot             int    `json:"slot"`
}

func normalizeInvItems(raw []rawInvItem) []InventoryItem {
	out := make([]InventoryItem, 0, len(raw))
	for _, r := range raw {
		id := strings.TrimSpace(r.ItemID)
		if id == "" {
			id = strings.TrimSpace(r.ItemName)
		}
		if id == "" {
			continue
		}
		name := strings.TrimSpace(r.LocalizationName)
		if name == "" {
			name = strings.TrimSpace(r.Name)
		}
		cnt := r.CountLower
		if cnt == 0 {
			cnt = r.Count
		}
		qual := r.QualityLower
		if qual == 0 {
			qual = r.Quality
		}
		qc := r.QualityColorLow
		if qc == "" {
			qc = r.QualityColor
		}
		out = append(out, InventoryItem{
			ItemID:       id,
			Name:         name,
			Count:        cnt,
			Quality:      qual,
			QualityColor: qc,
			Slot:         r.Slot,
		})
	}
	return out
}

func decodeFlexibleInventory(r interface{ Read([]byte) (int, error) }, playerID string) (*Inventory, error) {
	var raw struct {
		PlayerID   string       `json:"player_id"`
		Belt       []rawInvItem `json:"belt"`
		BeltCap    []rawInvItem `json:"Belt"`
		Bag        []rawInvItem `json:"bag"`
		BagCap     []rawInvItem `json:"Bag"`
		Equip      []rawInvItem `json:"equipment"`
		EquipCap   []rawInvItem `json:"Equipment"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode serverkit inventory: %w", err)
	}
	belt := raw.Belt
	if len(belt) == 0 {
		belt = raw.BeltCap
	}
	bag := raw.Bag
	if len(bag) == 0 {
		bag = raw.BagCap
	}
	equip := raw.Equip
	if len(equip) == 0 {
		equip = raw.EquipCap
	}
	pid := raw.PlayerID
	if pid == "" {
		pid = playerID
	}
	return &Inventory{
		PlayerID:  pid,
		Belt:      normalizeInvItems(belt),
		Bag:       normalizeInvItems(bag),
		Equipment: normalizeInvItems(equip),
	}, nil
}
