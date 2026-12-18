package adapter

// Spec defines the declarative contract each game adapter must expose.
// Core layers depend only on these structs and interfaces, never on game specifics.
type Spec struct {
	ID        string      `yaml:"id" json:"id"`
	Name      string      `yaml:"name" json:"name"`
	Ports     []PortSpec  `yaml:"ports" json:"ports"`
	Lifecycle Lifecycle   `yaml:"lifecycle" json:"lifecycle"`
	Players   PlayersSpec `yaml:"players" json:"players"`
	Saves     SavesSpec   `yaml:"saves" json:"saves"`
	Mods      ModsSpec    `yaml:"mods" json:"mods"`
	Commands  []Command   `yaml:"commands" json:"commands"`
	Console   ConsoleSpec `yaml:"console" json:"console"`
	Runtimes  []string    `yaml:"runtimes" json:"runtimes"`
}

type PortSpec struct {
	Name        string `yaml:"name" json:"name"`
	Protocol    string `yaml:"protocol" json:"protocol"` // tcp | udp
	DefaultPort int    `yaml:"default_port" json:"default_port"`
	Count       int    `yaml:"count" json:"count"`
	Step        int    `yaml:"step" json:"step"` // offset step when allocating multiple instances
	Optional    bool   `yaml:"optional" json:"optional"`
}

type Lifecycle struct {
	SaveCommand       string `yaml:"save_command" json:"save_command"`
	StopCommand       string `yaml:"stop_command" json:"stop_command"`
	ReadyProbe        string `yaml:"ready_probe" json:"ready_probe"`
	SaveCompleteProbe string `yaml:"save_complete_probe" json:"save_complete_probe"`
	GracefulTimeoutS  int    `yaml:"graceful_timeout_s" json:"graceful_timeout_s"`
}

type ConsoleSpec struct {
	Method string `yaml:"method" json:"method"` // telnet | rcon | http | stdin
}

type SavesSpec struct {
	DefaultPathTemplate string `yaml:"default_path_template" json:"default_path_template"`
	RedirectMethod      string `yaml:"redirect_method" json:"redirect_method"` // config | cli | symlink
	SupportsHotBackup   bool   `yaml:"supports_hot_backup" json:"supports_hot_backup"`
}

type ModsSpec struct {
	Dir                string   `yaml:"dir" json:"dir"`
	DisabledDir        string   `yaml:"disabled_dir" json:"disabled_dir"`
	AllowedExtensions  []string `yaml:"allowed_extensions" json:"allowed_extensions"`
	ClientSyncRequired bool     `yaml:"client_sync_required" json:"client_sync_required"`
}

type Command struct {
	ID          string `yaml:"id" json:"id"`
	Name        string `yaml:"name" json:"name"`
	Template    string `yaml:"template" json:"template"`
	Description string `yaml:"description" json:"description"`
}

type PlayersSpec struct {
	List              string          `yaml:"list" json:"list"` // telnet | rcon | console_command | rest_api
	OfflineQuery      bool            `yaml:"offline_query" json:"offline_query"`
	Inventory         InventorySpec   `yaml:"inventory" json:"inventory"`
	Actions           map[string]bool `yaml:"actions" json:"actions"`
	DataWriteSafety   WriteSafetySpec `yaml:"data_write_safety" json:"data_write_safety"`
	InGamePermissions string          `yaml:"in_game_permissions" json:"in_game_permissions"` // supported | limited | none
}

type InventorySpec struct {
	View    string `yaml:"view" json:"view"` // api | plugin_command | file | unsupported
	Offline bool   `yaml:"offline" json:"offline"`
}

type WriteSafetySpec struct {
	Method string `yaml:"method" json:"method"` // runtime_api | console_command | file_direct | unsupported
}

// Adapter is implemented by each built-in game integration.
type Adapter interface {
	Spec() Spec
}
