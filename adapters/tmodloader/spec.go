package tmodloader

import (
	"context"
	"net/http"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
)

const AppID = "1281930"

const (
	EventGameReady = "game_ready"
	EventWorldSaved = "world_saved"
	EventModLoaded = "mod_loaded"
	EventModError  = "mod_error"
)

// Adapter implements RealmDeck's declarative and runtime contract for Terraria tModLoader.
type Adapter struct {
	ReleasesAPIURL      string
	SteamAPIBase        string
	SteamCMDDownloadURL string
	HTTPClient          *http.Client
	DownloadItemsFn     func(ctx context.Context, dataDir, appID string, ids []string, progress func(pct int, msg string)) (map[string]string, error)
	consoleLookup       func(instID string) adapter.ConsoleSink
}

func NewAdapter() *Adapter {
	return &Adapter{}
}

func (a *Adapter) SetConsoleLookup(fn func(instID string) adapter.ConsoleSink) {
	a.consoleLookup = fn
}

func (a *Adapter) Spec() adapter.Spec {
	return adapter.Spec{
		ID:   "tmodloader",
		Name: "泰拉瑞亚 · 模组服 (tModLoader)",
		Ports: []adapter.PortSpec{
			{Name: "game_tcp", Protocol: "tcp", DefaultPort: 7777, Count: 1, Step: 1},
		},
		Lifecycle: adapter.Lifecycle{
			SaveCommand:       "save",
			StopCommand:       "exit",
			ReadyProbe:        "Listening on port",
			SaveCompleteProbe: "World saved",
			GracefulTimeoutS:  35,
		},
		Players: adapter.PlayersSpec{
			List:         "console_command",
			OfflineQuery: false,
			Inventory:    adapter.InventorySpec{View: "unsupported", Offline: false},
			Actions: map[string]bool{
				"kick":      true,
				"ban":       true,
				"broadcast": true,
			},
			DataWriteSafety:   adapter.WriteSafetySpec{Method: "console_command"},
			InGamePermissions: "none",
		},
		Saves: adapter.SavesSpec{
			DefaultPathTemplate: "saves",
			RedirectMethod:      "cli",
			SupportsHotBackup:   true,
		},
		Mods: adapter.ModsSpec{
			Dir:                "mods",
			DisabledDir:        "mods_disabled",
			AllowedExtensions:  []string{".tmod", ".json", ".txt"},
			ClientSyncRequired: true,
			ModEventTypes:      []string{EventModError, EventModLoaded},
		},
		Features: adapter.FeatureSpec{
			Theme:         "tshock",
			Snapshots:     true,
			Commands:      true,
			Mods:          true,
			ModsLabel:     "创意工坊 / Mod",
			ModsWorkshop:  true,
			WorkshopAppID: AppID,
			ItemCatalog:   false,
			Players:       true,
		},
		Commands: []adapter.Command{
			{ID: "save", Name: "保存世界", Template: "save", Description: "立即落盘保存当前泰拉瑞亚模组世界"},
			{ID: "say", Name: "全服广播", Template: "say {{message}}", Description: "向在线玩家发送全服公告"},
			{ID: "playing", Name: "查询在线玩家", Template: "playing", Description: "列出当前在线玩家名称"},
			{ID: "dawn", Name: "设为黎明", Template: "dawn", Description: "将世界时间切换为黎明 (04:30)"},
			{ID: "noon", Name: "设为正午", Template: "noon", Description: "将世界时间切换为正午 (12:00)"},
			{ID: "dusk", Name: "设为黄昏", Template: "dusk", Description: "将世界时间切换为黄昏 (19:30)"},
			{ID: "midnight", Name: "设为午夜", Template: "midnight", Description: "将世界时间切换为午夜 (00:00)"},
			{ID: "seed", Name: "查看世界种子", Template: "seed", Description: "输出当前世界生成种子"},
			{ID: "version", Name: "查看服务端版本", Template: "version", Description: "输出当前 tModLoader / Terraria 版本"},
		},
		Console:  adapter.ConsoleSpec{Method: "stdin"},
		Runtimes: []string{"dotnet"},
		Setup: adapter.SetupSpec{
			Summary:             "需 tModLoader 客户端 · 支持 Steam 创意工坊单个/合集模组 (.tmod) 直接下载与自动同步。",
			SupportsAutoInstall: true,
			SupportsLocalImport: true,
			AllowCustomVersion:  true,
			VersionHint:         "自动从 GitHub Release 下载 tModLoader 服务端（跨平台包含 Windows/Linux 启动脚本与自动 .NET 引导）；也可导入本地 tModLoader 目录。",
			LocalImportHint:     "选择包含 tModLoader.dll 或 start-tModLoaderServer 的目录",
			Versions: []adapter.VersionOption{
				{ID: "latest", Label: "最新稳定版 (latest)", Description: "自动选择 GitHub 最新稳定版 Release"},
			},
			WorldFields: []adapter.FieldSpec{
				{Key: "game_name", Label: "世界文件名 (.wld)", Type: "text", Default: "MyModWorld", Placeholder: "MyModWorld", Required: true, Help: "不存在时将按以下尺寸、难度与种子自动生成新世界"},
				{
					Key: "worldsize", Label: "新建世界大小", Type: "select", Default: "2",
					Options: []adapter.FieldOption{
						{Value: "1", Label: "1 - 小型世界 (Small)"},
						{Value: "2", Label: "2 - 中型世界 (Medium)"},
						{Value: "3", Label: "3 - 大型世界 (Large)"},
					},
				},
				{
					Key: "difficulty", Label: "游戏难度", Type: "select", Default: "1",
					Options: []adapter.FieldOption{
						{Value: "0", Label: "0 - 经典 (Classic)"},
						{Value: "1", Label: "1 - 专家 (Expert)"},
						{Value: "2", Label: "2 - 大师 (Master)"},
						{Value: "3", Label: "3 - 旅途 (Journey)"},
					},
				},
				{Key: "seed", Label: "世界种子 (Seed，可选)", Type: "text", Placeholder: "留空随机生成"},
			},
			ServerFields: []adapter.FieldSpec{
				{Key: "ServerName", Label: "服务器名称 / MOTD", Type: "text", Default: "RealmDeck tModLoader Server", Required: true},
				{Key: "MaxSlots", Label: "最大玩家数", Type: "number", Default: "8", Required: true},
				{Key: "ServerPassword", Label: "进服密码（可留空）", Type: "password", Secret: true, Help: "仅写入本机 serverconfig.txt，不回显"},
				{Key: "memory_threshold_mb", Label: "内存告警重启阈值 (MB)", Type: "number", Default: "6144"},
			},
		},
	}
}
