package minecraft

import (
	"context"
	"net/http"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
)

const (
	EventGameReady  = "game_ready"
	EventWorldSaved = "world_saved"
	EventServerErr  = "server_error"
)

// Adapter implements RealmDeck's contract for Minecraft Java Edition modpack dedicated servers.
type Adapter struct {
	FabricMetaBase string
	HTTPClient     *http.Client
	EnsureJavaFn   func(ctx context.Context, dataDir string, minMajor int, progress func(pct int, msg string)) (string, error)
	consoleLookup  func(instID string) adapter.ConsoleSink
}

func NewAdapter() *Adapter {
	return &Adapter{}
}

func (a *Adapter) SetConsoleLookup(fn func(instID string) adapter.ConsoleSink) {
	a.consoleLookup = fn
}

func (a *Adapter) Spec() adapter.Spec {
	return adapter.Spec{
		ID:   "minecraft",
		Name: "我的世界 · 模组整合包服 (Fabric/Forge/NeoForge)",
		Ports: []adapter.PortSpec{
			{Name: "game_tcp", Protocol: "tcp", DefaultPort: 25565, Count: 1, Step: 1},
		},
		Lifecycle: adapter.Lifecycle{
			SaveCommand:       "save-all flush",
			StopCommand:       "stop",
			ReadyProbe:        "Done (",
			SaveCompleteProbe: "Saved the game",
			GracefulTimeoutS:  40,
		},
		Players: adapter.PlayersSpec{
			List:         "console_command",
			OfflineQuery: false,
			Inventory:    adapter.InventorySpec{View: "unsupported", Offline: false},
			Actions: map[string]bool{
				"kick":      true,
				"ban":       true,
				"unban":     true,
				"whitelist": true,
				"broadcast": true,
			},
			DataWriteSafety:   adapter.WriteSafetySpec{Method: "console_command"},
			InGamePermissions: "supported",
		},
		Saves: adapter.SavesSpec{
			DefaultPathTemplate: "saves",
			RedirectMethod:      "config_file",
			SupportsHotBackup:   true,
		},
		Mods: adapter.ModsSpec{
			Dir:                "mods",
			DisabledDir:        "mods_disabled",
			AllowedExtensions:  []string{".jar", ".zip"},
			ClientSyncRequired: false,
			ModEventTypes:      []string{EventServerErr},
		},
		Features: adapter.FeatureSpec{
			Theme:       "minecraft",
			Snapshots:   true,
			Commands:    true,
			Mods:        true,
			ModsLabel:   "插件 / 模组",
			ItemCatalog: false,
			Players:     true,
		},
		Commands: []adapter.Command{
			{ID: "save", Name: "立即存档", Template: "save-all flush", Description: "强制将世界区块与玩家数据落盘"},
			{ID: "say", Name: "全服广播", Template: "say {{message}}", Description: "向所有在线玩家发送公告"},
			{ID: "list", Name: "在线玩家", Template: "list", Description: "查询当前在线玩家列表"},
			{ID: "time_day", Name: "设为白天", Template: "time set day", Description: "将世界时间设置为白天"},
			{ID: "time_night", Name: "设为夜晚", Template: "time set night", Description: "将世界时间设置为夜晚"},
			{ID: "weather_clear", Name: "放晴天气", Template: "weather clear", Description: "清除雨雪天气"},
			{ID: "whitelist_on", Name: "开启白名单", Template: "whitelist on", Description: "仅允许白名单玩家进服"},
			{ID: "op", Name: "赋予管理员", Template: "op {{player}}", Description: "给予指定玩家 OP 权限"},
		},
		Console:  adapter.ConsoleSpec{Method: "stdin"},
		Runtimes: []string{"java"},
		Setup: adapter.SetupSpec{
			Summary:               "第 2 步可直接上传/导入服务端整合包（.zip）或客户端整合包（.zip/.mrpack 自动剔除纯客户端模组），也可一键下载 Fabric 核心。",
			SupportsAutoInstall:   true,
			SupportsLocalImport:   true,
			SupportsModpackImport: true,
			AllowCustomVersion:    true,
			VersionHint:           "支持从 Fabric 官方 API 读取 MC 版本并自动下载核心（自动探测/引导 JDK 17/21）；若已有整合包，请切换到「导入整合包」页签直接部署。",
			LocalImportHint:     "选择包含 server.jar、fabric-server*.jar、forge-*.jar、neoforge-*.jar 或 run.bat/run.sh 的目录",
			Versions: []adapter.VersionOption{
				{ID: "latest", Label: "最新稳定版 (Fabric · latest)", Description: "自动选择 Fabric 官方最新正式 MC 版本"},
			},
			WorldFields: []adapter.FieldSpec{
				{Key: "game_name", Label: "世界名称 (level-name)", Type: "text", Default: "world", Placeholder: "world", Required: true},
				{Key: "level-seed", Label: "世界种子 (level-seed，可选)", Type: "text", Placeholder: "留空随机生成"},
				{
					Key: "gamemode", Label: "默认游戏模式", Type: "select", Default: "survival",
					Options: []adapter.FieldOption{
						{Value: "survival", Label: "生存 (survival)"},
						{Value: "creative", Label: "创造 (creative)"},
						{Value: "adventure", Label: "冒险 (adventure)"},
					},
				},
				{
					Key: "difficulty", Label: "游戏难度", Type: "select", Default: "normal",
					Options: []adapter.FieldOption{
						{Value: "peaceful", Label: "和平 (peaceful)"},
						{Value: "easy", Label: "简单 (easy)"},
						{Value: "normal", Label: "普通 (normal)"},
						{Value: "hard", Label: "困难 (hard)"},
					},
				},
			},
			ServerFields: []adapter.FieldSpec{
				{Key: "ServerName", Label: "服务器名称 / MOTD", Type: "text", Default: "RealmDeck Minecraft Server", Required: true},
				{Key: "MaxSlots", Label: "最大玩家数", Type: "number", Default: "20", Required: true},
				{
					Key: "online-mode", Label: "正版验证 (online-mode)", Type: "select", Default: "true",
					Options: []adapter.FieldOption{
						{Value: "true", Label: "开启（正版账户）"},
						{Value: "false", Label: "关闭（离线/内网）"},
					},
				},
				{
					Key: "white-list", Label: "白名单", Type: "select", Default: "false",
					Options: []adapter.FieldOption{
						{Value: "false", Label: "关闭"},
						{Value: "true", Label: "开启"},
					},
				},
				{Key: "memory_threshold_mb", Label: "守护内存阈值 (MB)", Type: "number", Default: "4096", Help: "JVM -Xmx 堆上限约为该值的 75%（预留约 25% 给元空间与原生缓冲，防止健康进程误触发守护重启）"},
				{
					Key: "eula_accepted", Label: "Minecraft EULA 协议确认", Type: "select", Default: "false", Required: true,
					Options: []adapter.FieldOption{
						{Value: "false", Label: "未同意（必须同意后方可启服）"},
						{Value: "true", Label: "我已阅读并同意 Minecraft EULA"},
					},
					Help: "同意后将自动写入 eula.txt (eula=true)",
				},
			},
		},
	}
}
