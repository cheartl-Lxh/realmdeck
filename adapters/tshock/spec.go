package tshock

import "github.com/cheartl-Lxh/realmdeck/internal/adapter"

const (
	EventGameReady    = "game_ready"
	EventWorldSaved   = "world_saved"
	EventPluginError  = "plugin_error"
	EventPluginLoaded = "plugin_loaded"
)

type Adapter struct{}

func NewAdapter() *Adapter { return &Adapter{} }

// Spec returns the declarative specification for Terraria TShock dedicated servers.
func (a *Adapter) Spec() adapter.Spec {
	return adapter.Spec{
		ID:   "tshock",
		Name: "泰拉瑞亚 (Terraria / TShock)",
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
	}
}
