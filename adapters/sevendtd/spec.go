package sevendtd

import (
	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

type Adapter struct {
	TelnetPasswordFn func(inst *config.Instance, instDir string) string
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
	}
}
