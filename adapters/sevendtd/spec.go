package sevendtd

import (
	"net/http"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

type Adapter struct {
	TelnetPasswordFn    func(inst *config.Instance, instDir string) string
	SteamCMDDownloadURL string
	HTTPClient          *http.Client
}

func NewAdapter() *Adapter { return &Adapter{} }

// Spec returns the declarative specification for 7 Days to Die dedicated servers.
func (a *Adapter) Spec() adapter.Spec {
	return adapter.Spec{
		ID:   "7dtd",
		Name: "七日杀 (7 Days to Die)",
		Ports: []adapter.PortSpec{
			{Name: "game_tcp", Protocol: "tcp", DefaultPort: 26900, Count: 1, Step: 5},
			{Name: "game_udp", Protocol: "udp", DefaultPort: 26900, Count: 4, Step: 5},
			{Name: "telnet_tcp", Protocol: "tcp", DefaultPort: 8081, Count: 1, Step: 1},
			{Name: "web_dashboard_tcp", Protocol: "tcp", DefaultPort: 0, Count: 1, Step: 1, Optional: true},
		},
		Lifecycle: adapter.Lifecycle{
			SaveCommand:       "saveworld",
			StopCommand:       "shutdown",
			ReadyProbe:        "StartGame done",
			SaveCompleteProbe: "World saved",
			GracefulTimeoutS:  60,
		},
		Console: adapter.ConsoleSpec{Method: "telnet"},
		Saves: adapter.SavesSpec{
			DefaultPathTemplate: "Saves/<GameWorld>/<GameName>",
			RedirectMethod:      "config",
			SupportsHotBackup:   true,
		},
		Mods: adapter.ModsSpec{
			Dir:                "mods",
			DisabledDir:        "mods_disabled",
			AllowedExtensions:  []string{".dll", ".xml", ".txt", ".csv", ".png", ".jpg", ".unity3d", ".json"},
			ClientSyncRequired: true,
			ModEventTypes: []string{
				string(EventModAPIFailed),
				string(EventDuplicateMod),
				string(EventWhitelistBlock),
			},
		},
		Commands: []adapter.Command{
			{ID: "saveworld", Name: "保存世界", Template: "saveworld", Description: "强制将当前世界与玩家数据落盘"},
			{ID: "say", Name: "全服广播", Template: `say "{{message}}"`, Description: "向在线玩家发送系统公告"},
			{ID: "kick", Name: "踢出玩家", Template: `kick {{player}} "{{reason}}"`, Description: "踢出指定在线玩家"},
			{ID: "give", Name: "刷取物品", Template: `give {{player}} {{item}} {{count}}`, Description: "向指定玩家发放物品"},
			{ID: "shutdown", Name: "优雅停服", Template: "shutdown", Description: "执行停服流程（需先 saveworld）"},
		},
		Players: adapter.PlayersSpec{
			List:         "telnet",
			OfflineQuery: false,
			Inventory:    adapter.InventorySpec{View: "api", Offline: true}, // requires optional ServerKit
			Actions: map[string]bool{
				"give_item":        true,
				"remove_item":      false, // M1.5 / ServerKit
				"modify_attribute": false,
				"teleport":         true,
				"kick":             true,
				"ban":              true,
				"unban":            true,
				"ban_ip":           false,
				"whitelist":        true,
				"mute":             false,
				"warn":             false,
				"message":          false,
				"broadcast":        true,
				"reset":            false,
			},
			DataWriteSafety:   adapter.WriteSafetySpec{Method: "console_command"},
			InGamePermissions: "limited",
		},
		Runtimes: []string{"steamcmd"},
		Setup: adapter.SetupSpec{
			Summary:             "通过 SteamCMD（AppID 294420）下载七日杀专用服务端，或导入本机已安装的服务端目录。",
			SupportsAutoInstall: true,
			SupportsLocalImport: true,
			AllowCustomVersion:  true,
			VersionHint:         "默认 public 为正式版；旧版或特殊分支可填写分支名（如 alpha21.2），部分旧分支需填写 Steam 账号。",
			LocalImportHint:     "若本机已有干净的七日杀服务端目录（含 7DaysToDieServer.exe / .x86_64），可直接导入免重下 ~15GB。",
			SupportsSteamAuth:   true,
			Versions: []adapter.VersionOption{
				{ID: "public", Label: "正式版 (public)", Description: "当前最新稳定公开版"},
				{ID: "latest_experimental", Label: "实验版 (latest_experimental)", Description: "最新测试分支"},
			},
			WorldFields: []adapter.FieldSpec{
				{Key: "game_world", Label: "世界地图 (GameWorld)", Type: "text", Default: "Navezgane", Placeholder: "Navezgane / RWG / Redeker City", Required: true},
				{Key: "game_name", Label: "存档名称 (GameName)", Type: "text", Default: "MyWorld01", Placeholder: "仅英文/数字建议", Required: true},
				{Key: "GameDifficulty", Label: "游戏难度 (0-5)", Type: "select", Default: "2", Options: []adapter.FieldOption{
					{Value: "0", Label: "0 - 拾荒者"},
					{Value: "1", Label: "1 - 冒险者"},
					{Value: "2", Label: "2 - 游牧者（默认）"},
					{Value: "3", Label: "3 - 战士"},
					{Value: "4", Label: "4 - 生存者"},
					{Value: "5", Label: "5 - 疯狂"},
				}},
				{Key: "DayNightLength", Label: "游戏一天时长（分钟）", Type: "number", Default: "60", Placeholder: "60"},
			},
			ServerFields: []adapter.FieldSpec{
				{Key: "ServerName", Label: "服务器显示名称", Type: "text", Default: "RealmDeck 7DTD", Required: true},
				{Key: "ServerPassword", Label: "进服密码（留空不改）", Type: "password", Secret: true, Placeholder: "可留空"},
				{Key: "ServerMaxPlayerCount", Label: "最大玩家数", Type: "number", Default: "8"},
				{Key: "EACEnabled", Label: "启用 EAC 反作弊", Type: "select", Default: "true", Options: []adapter.FieldOption{
					{Value: "true", Label: "开启（原版联机默认）"},
					{Value: "false", Label: "关闭（部分服务端模组需关闭）"},
				}},
				{Key: "memory_threshold_mb", Label: "内存守护重启阈值 (MB)", Type: "number", Default: "6144", Help: "达到阈值且无人在线时自动重启防爆内存写坏存档"},
			},
		},
	}
}
