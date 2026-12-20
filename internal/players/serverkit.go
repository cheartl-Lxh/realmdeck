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
	ItemID  string `json:"item_id"`
	Count   int    `json:"count"`
	Quality int    `json:"quality,omitempty"`
	Slot    int    `json:"slot,omitempty"`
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

// FetchInventory queries an optional ServerKit HTTP endpoint for player inventory data.
func FetchInventory(ctx context.Context, baseURL, playerID string) (*Inventory, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("serverkit_url is not configured")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return nil, fmt.Errorf("invalid serverkit_url scheme")
	}
	target := base + "/api/players/" + url.PathEscape(playerID) + "/inventory"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query serverkit inventory: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("serverkit returned HTTP %d", resp.StatusCode)
	}
	var inv Inventory
	if err := json.NewDecoder(resp.Body).Decode(&inv); err != nil {
		return nil, fmt.Errorf("decode serverkit inventory: %w", err)
	}
	if inv.PlayerID == "" {
		inv.PlayerID = playerID
	}
	return &inv, nil
}
