package tshock

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

type jsonItem struct {
	ItemID      string `json:"item_id"`
	DisplayName string `json:"display_name"`
	IconPath    string `json:"icon_path"`
	ModSource   string `json:"mod_source"`
}

// Verified canonical Terraria item IDs so search works before an external dump is supplied.
var builtinItems = []adapter.ItemEntry{
	{ItemID: "1", DisplayName: "铁镐 (Iron Pickaxe)", ModSource: "vanilla"},
	{ItemID: "2", DisplayName: "土块 (Dirt Block)", ModSource: "vanilla"},
	{ItemID: "3", DisplayName: "石块 (Stone Block)", ModSource: "vanilla"},
	{ItemID: "4", DisplayName: "铁阔剑 (Iron Broadsword)", ModSource: "vanilla"},
	{ItemID: "9", DisplayName: "木材 (Wood)", ModSource: "vanilla"},
	{ItemID: "23", DisplayName: "凝胶 (Gel)", ModSource: "vanilla"},
	{ItemID: "28", DisplayName: "弱效治疗药水 (Lesser Healing Potion)", ModSource: "vanilla"},
	{ItemID: "29", DisplayName: "生命水晶 (Life Crystal)", ModSource: "vanilla"},
	{ItemID: "50", DisplayName: "魔镜 (Magic Mirror)", ModSource: "vanilla"},
	{ItemID: "71", DisplayName: "铜币 (Copper Coin)", ModSource: "vanilla"},
	{ItemID: "72", DisplayName: "银币 (Silver Coin)", ModSource: "vanilla"},
	{ItemID: "73", DisplayName: "金币 (Gold Coin)", ModSource: "vanilla"},
	{ItemID: "74", DisplayName: "铂金币 (Platinum Coin)", ModSource: "vanilla"},
	{ItemID: "109", DisplayName: "魔力水晶 (Mana Crystal)", ModSource: "vanilla"},
	{ItemID: "188", DisplayName: "治疗药水 (Healing Potion)", ModSource: "vanilla"},
	{ItemID: "499", DisplayName: "强效治疗药水 (Greater Healing Potion)", ModSource: "vanilla"},
	{ItemID: "757", DisplayName: "泰拉刃 (Terra Blade)", ModSource: "vanilla"},
	{ItemID: "3063", DisplayName: "彩虹猫之刃 (Meowmere)", ModSource: "vanilla"},
	{ItemID: "3065", DisplayName: "狂星之怒 (Star Wrath)", ModSource: "vanilla"},
	{ItemID: "3507", DisplayName: "铜短剑 (Copper Shortsword)", ModSource: "vanilla"},
	{ItemID: "4956", DisplayName: "天顶剑 (Zenith)", ModSource: "vanilla"},
}

// BuildItemCatalog merges the built-in core Terraria catalog with optional items.json overrides.
func (a *Adapter) BuildItemCatalog(inst *config.Instance, instDir string) ([]adapter.ItemEntry, error) {
	byID := make(map[string]adapter.ItemEntry, len(builtinItems))
	order := make([]string, 0, len(builtinItems))
	for _, it := range builtinItems {
		byID[it.ItemID] = it
		order = append(order, it.ItemID)
	}
	for _, p := range []string{
		filepath.Join(inst.ResolvedServerDir(instDir), "items.json"),
		filepath.Join(instDir, "cache", "items.json"),
	} {
		raw, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
		var extras []jsonItem
		if err := json.Unmarshal(raw, &extras); err != nil {
			return nil, fmt.Errorf("parse %s: %w", p, err)
		}
		for _, e := range extras {
			id := strings.TrimSpace(e.ItemID)
			if id == "" {
				continue
			}
			src := strings.TrimSpace(e.ModSource)
			if src == "" {
				src = "custom"
			}
			if _, exists := byID[id]; !exists {
				order = append(order, id)
			}
			byID[id] = adapter.ItemEntry{
				ItemID:      id,
				DisplayName: strings.TrimSpace(e.DisplayName),
				IconPath:    strings.TrimSpace(e.IconPath),
				ModSource:   src,
			}
		}
	}
	out := make([]adapter.ItemEntry, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out, nil
}

// ResolveIconFile serves optional loose item icons from <instDir>/cache/item_icons/.
func (a *Adapter) ResolveIconFile(_ *config.Instance, instDir, filename string) (string, error) {
	base := filepath.Base(filename)
	if filename == "" || base != filename || base == "." || base == ".." || strings.ContainsAny(filename, `/\:`) {
		return "", fmt.Errorf("invalid icon filename %q", filename)
	}
	dir := filepath.Join(instDir, "cache", "item_icons")
	target := filepath.Join(dir, base)
	if !strings.HasPrefix(filepath.Clean(target), filepath.Clean(dir)+string(os.PathSeparator)) {
		return "", fmt.Errorf("icon path escapes cache dir")
	}
	if _, err := os.Stat(target); err != nil {
		return "", err
	}
	return target, nil
}
