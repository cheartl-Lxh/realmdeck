package tshock

import (
	"net/http"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
)

const (
	EventGameReady    = "game_ready"
	EventWorldSaved   = "world_saved"
	EventPluginError  = "plugin_error"
	EventPluginLoaded = "plugin_loaded"
)

type Adapter struct {
	ReleasesAPIURL string
	HTTPClient     *http.Client
}

func NewAdapter() *Adapter { return &Adapter{} }

// Spec returns the declarative specification for Terraria TShock dedicated servers.
func (a *Adapter) Spec() adapter.Spec {
	return adapter.Spec{
		ID:   "tshock",
		Name: "泰拉瑞亚 · 原版服 (TShock)",
		Ports: []adapter.PortSpec{
			{Name: "game_tcp", Protocol: "tcp", DefaultPort: 7777, Count: 1, Step: 1},
			// Reuse web_dashboard_tcp for TShock's built-in REST API port.
			{Name: "web_dashboard_tcp", Protocol: "tcp", DefaultPort: 7878, Count: 1, Step: 1},
		},
		Lifecycle: adapter.Lifecycle{
			SaveCommand:       "save",
			StopCommand:       "exit",
			ReadyProbe:        "Server started",
			SaveCompleteProbe: "World saved",
			GracefulTimeoutS:  30,
		},
		Console: adapter.ConsoleSpec{Method: "http"},
		Saves: adapter.SavesSpec{
			DefaultPathTemplate: "<WorldName>.wld",
			RedirectMethod:      "cli",
			SupportsHotBackup:   true,
		},
		Mods: adapter.ModsSpec{
			Dir:                "mods",
			DisabledDir:        "mods_disabled",
			AllowedExtensions:  []string{".dll", ".json"},
			ClientSyncRequired: false,
			ModEventTypes:      []string{EventPluginError, EventPluginLoaded},
		},
		Commands: []adapter.Command{
			{ID: "save", Name: "保存世界", Template: "save", Description: "强制将当前世界数据落盘"},
			{ID: "say", Name: "全服广播", Template: `say "{{message}}"`, Description: "向在线玩家发送系统公告"},
			{ID: "time", Name: "切换时间", Template: "time {{time}}", Description: "设置游戏时间（day / noon / night / midnight）"},
			{ID: "give", Name: "刷取物品", Template: "give {{item}} {{player}} {{count}}", Description: "向指定玩家发放物品（ID 或名称）"},
			{ID: "kick", Name: "踢出玩家", Template: `kick {{player}} "{{reason}}"`, Description: "踢出指定在线玩家"},
			{ID: "ban", Name: "封禁玩家", Template: `ban add {{player}} "{{reason}}"`, Description: "封禁指定玩家"},
			{ID: "playing", Name: "在线列表", Template: "playing", Description: "查看当前在线玩家"},
			{ID: "exit", Name: "优雅停服", Template: "exit", Description: "保存并关闭 TShock 服务端"},
		},
		Players: adapter.PlayersSpec{
			List:         "rest_api",
			OfflineQuery: false,
			Inventory:    adapter.InventorySpec{View: "unsupported", Offline: false},
			Actions: map[string]bool{
				"give_item":        true,
				"remove_item":      false,
				"modify_attribute": false,
				"teleport":         false,
				"kick":             true,
				"ban":              true,
				"unban":            true,
				"ban_ip":           false,
				"whitelist":        false, // TShock built-in whitelist is IP-based
				"mute":             true,
				"warn":             false,
				"message":          false,
				"broadcast":        true,
				"reset":            false,
			},
			DataWriteSafety:   adapter.WriteSafetySpec{Method: "runtime_api"},
			InGamePermissions: "supported",
		},
		Runtimes: []string{"dotnet"},
		Features: adapter.FeatureSpec{
			Theme:       "tshock",
			Snapshots:   true,
			Commands:    true,
			Mods:        true,
			ModsLabel:   "插件管理",
			ItemCatalog: true,
			ItemQuality: false,
			Players:     true,
		},
		Setup: adapter.SetupSpec{
			Summary:             "原版客户端直连 · 支持服务端 C# 插件 (.dll)、物品目录与 REST API，自动从 GitHub Releases 下载。",
			SupportsAutoInstall: true,
			SupportsLocalImport: true,
			AllowCustomVersion:  true,
			VersionHint:         "默认拉取最新稳定 Release（如 v6.2.1）；也可手动输入指定 tag。",
			LocalImportHint:     "若本机已有 TShock 目录（含 TShock.Server.exe 或 TShock.Server），可直接导入。",
			Versions: []adapter.VersionOption{
				{ID: "latest", Label: "最新稳定版 (latest)", Description: "自动匹配 Pryaxis/TShock 最新正式 Release"},
				{ID: "v6.2.1", Label: "v6.2.1 (Terraria 1.4.5.8)", Description: "TShock 6.2.1"},
				{ID: "v6.1.0", Label: "v6.1.0 (Terraria 1.4.5.6)", Description: "TShock 6.1.0"},
				{ID: "v6.0.0", Label: "v6.0.0 (Terraria 1.4.5.5)", Description: "TShock 6.0.0"},
				{ID: "v5.2.4", Label: "v5.2.4 (Terraria 1.4.4.9)", Description: "TShock 5.2.4"},
			},
			WorldFields: []adapter.FieldSpec{
				{Key: "game_name", Label: "世界名称（对应 .wld 文件）", Type: "text", Default: "MyWorld", Placeholder: "MyWorld", Required: true},
			},
			ServerFields: []adapter.FieldSpec{
				{Key: "ServerName", Label: "服务器名称", Type: "text", Default: "RealmDeck Terraria", Required: true},
				{Key: "ServerPassword", Label: "进服密码（留空不改）", Type: "password", Secret: true, Placeholder: "可留空"},
				{Key: "MaxSlots", Label: "最大玩家数", Type: "number", Default: "8"},
				{Key: "memory_threshold_mb", Label: "内存守护重启阈值 (MB)", Type: "number", Default: "2048", Help: "达到阈值且无人在线时自动重启"},
			},
		},
	}
}
