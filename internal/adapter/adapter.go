package adapter

import (
	"context"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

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
	Features  FeatureSpec `yaml:"features,omitempty" json:"features,omitempty"`
	Setup     SetupSpec   `yaml:"setup,omitempty" json:"setup,omitempty"`
}

// FeatureSpec declares UI-visible operational capabilities for a game adapter.
type FeatureSpec struct {
	Theme           string `yaml:"theme,omitempty" json:"theme,omitempty"`
	Snapshots       bool   `yaml:"snapshots" json:"snapshots"`
	Commands        bool   `yaml:"commands" json:"commands"`
	Mods            bool   `yaml:"mods" json:"mods"`
	ModsLabel       string `yaml:"mods_label,omitempty" json:"mods_label,omitempty"`
	ModsWorkshop    bool   `yaml:"mods_workshop,omitempty" json:"mods_workshop,omitempty"`
	WorkshopAppID   string `yaml:"workshop_app_id,omitempty" json:"workshop_app_id,omitempty"`
	ItemCatalog     bool   `yaml:"item_catalog" json:"item_catalog"`
	ItemQuality     bool   `yaml:"item_quality" json:"item_quality"`
	ItemQualityHint string `yaml:"item_quality_hint,omitempty" json:"item_quality_hint,omitempty"`
	Players         bool   `yaml:"players" json:"players"`
}

// SetupSpec declares game-specific onboarding steps, versions, and config fields for the launch wizard.
type SetupSpec struct {
	Summary               string          `yaml:"summary,omitempty" json:"summary,omitempty"`
	SupportsAutoInstall   bool            `yaml:"supports_auto_install" json:"supports_auto_install"`
	SupportsLocalImport   bool            `yaml:"supports_local_import" json:"supports_local_import"`
	SupportsModpackImport bool            `yaml:"supports_modpack_import,omitempty" json:"supports_modpack_import,omitempty"`
	AllowCustomVersion    bool            `yaml:"allow_custom_version" json:"allow_custom_version"`
	VersionHint         string          `yaml:"version_hint,omitempty" json:"version_hint,omitempty"`
	LocalImportHint     string          `yaml:"local_import_hint,omitempty" json:"local_import_hint,omitempty"`
	SupportsSteamAuth   bool            `yaml:"supports_steam_auth,omitempty" json:"supports_steam_auth,omitempty"`
	Versions            []VersionOption `yaml:"versions,omitempty" json:"versions,omitempty"`
	WorldFields         []FieldSpec     `yaml:"world_fields,omitempty" json:"world_fields,omitempty"`
	ServerFields        []FieldSpec     `yaml:"server_fields,omitempty" json:"server_fields,omitempty"`
}

type VersionOption struct {
	ID          string `yaml:"id" json:"id"`
	Label       string `yaml:"label" json:"label"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}

type FieldSpec struct {
	Key         string        `yaml:"key" json:"key"`
	Label       string        `yaml:"label" json:"label"`
	Type        string        `yaml:"type" json:"type"` // text | number | select | password | boolean
	Default     string        `yaml:"default,omitempty" json:"default,omitempty"`
	Placeholder string        `yaml:"placeholder,omitempty" json:"placeholder,omitempty"`
	Required    bool          `yaml:"required,omitempty" json:"required,omitempty"`
	Secret      bool          `yaml:"secret,omitempty" json:"secret,omitempty"`
	Help        string        `yaml:"help,omitempty" json:"help,omitempty"`
	Options     []FieldOption `yaml:"options,omitempty" json:"options,omitempty"`
}

type FieldOption struct {
	Value string `yaml:"value" json:"value"`
	Label string `yaml:"label" json:"label"`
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
	ModEventTypes      []string `yaml:"mod_event_types,omitempty" json:"mod_event_types,omitempty"`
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

// InstanceDirs passes RealmDeck-managed instance directories to adapter runtime hooks.
type InstanceDirs struct {
	InstDir       string
	SaveRoot      string
	EarlyDir      string
	QuarantineDir string
}

// RuntimeEvent is a game-agnostic event emitted by pre-start checks or log monitors.
type RuntimeEvent struct {
	EventType string
	Message   string
	Result    string
	GameReady bool
}

// OnlinePlayer represents an active player returned by any adapter (client IPs excluded).
type OnlinePlayer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Pos        string `json:"pos,omitempty"`
	Health     int    `json:"health,omitempty"`
	Deaths     int    `json:"deaths,omitempty"`
	Zombies    int    `json:"zombies,omitempty"`
	Level      int    `json:"level,omitempty"`
	PlatformID string `json:"platform_id,omitempty"`
	Ping       int    `json:"ping,omitempty"`
	Group      string `json:"group,omitempty"`
	LoggedIn   bool   `json:"logged_in,omitempty"`
}

// ItemEntry is a normalized catalog row stored in SQLite for search and item giving.
type ItemEntry struct {
	ItemID      string
	DisplayName string
	IconPath    string
	ModSource   string
}

// PlayerActionRequest holds validated fields for player moderation/item actions.
type PlayerActionRequest struct {
	Action  string
	Player  string
	Reason  string
	Amount  string
	Unit    string
	Target  string
	Item    string
	Count   string
	Quality string
	Message string
}

// InventoryStatus describes optional inventory inspection support (e.g., 7dtd ServerKit).
type InventoryStatus struct {
	ServerKitInstalled bool   `json:"serverkit_installed"`
	HarmonyInstalled   bool   `json:"harmony_installed"`
	ServerKitURL       string `json:"serverkit_url,omitempty"`
	InventoryAvailable bool   `json:"inventory_available"`
	SetupSupported     bool   `json:"setup_supported,omitempty"`
	Note               string `json:"note"`
}

// InventorySetupRequest installs or configures optional inventory plugin support (e.g., 7dtd ServerKit).
type InventorySetupRequest struct {
	Install       bool   `json:"install"`
	Version       string `json:"version,omitempty"`
	ServerKitURL  string `json:"serverkit_url"`
	ServerKitUser string `json:"serverkit_user,omitempty"`
	ServerKitPass string `json:"serverkit_pass,omitempty"`
}

// InventorySetupProvider is optionally implemented by adapters with built-in inventory plugin setup.
type InventorySetupProvider interface {
	SetupInventoryPlugin(ctx context.Context, inst *config.Instance, instDir string, req InventorySetupRequest) (InventoryStatus, error)
}

// ConsoleSink sends a single command line to a running instance's stdin pipe.
type ConsoleSink interface {
	SendCommand(ctx context.Context, line string) (string, error)
}

// StdinAware is implemented by adapters (e.g., tModLoader) that control running processes via stdin.
type StdinAware interface {
	SetConsoleLookup(fn func(instID string) ConsoleSink)
}

// WorkshopItem describes one resolved Steam Workshop entry.
type WorkshopItem struct {
	PublishedFileID  string   `json:"published_file_id"`
	Title            string   `json:"title"`
	Description      string   `json:"description,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	FileSize         int64    `json:"file_size"`
	ConsumerAppID    int      `json:"consumer_app_id"`
	PreviewURL       string   `json:"preview_url,omitempty"`
	TimeUpdated      int64    `json:"time_updated,omitempty"`
	Subscriptions    int64    `json:"subscriptions,omitempty"`
	AppMatch         bool     `json:"app_match"`
	AlreadyInstalled bool     `json:"already_installed,omitempty"`
}

// WorkshopResolveResult contains expanded metadata for a Steam Workshop item or collection.
type WorkshopResolveResult struct {
	Kind        string         `json:"kind"` // item | collection
	RootID      string         `json:"root_id"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	AppID       string         `json:"app_id"`
	Items       []WorkshopItem `json:"items"`
	Warnings    []string       `json:"warnings,omitempty"`
	TotalSize   int64          `json:"total_size"`
}

// WorkshopInstalledMod summarizes a mod installed or updated from Steam Workshop.
type WorkshopInstalledMod struct {
	PublishedFileID string `json:"published_file_id"`
	Folder          string `json:"folder"`
	Name            string `json:"name"`
	Version         string `json:"version"`
	SourceFile      string `json:"source_file"`
	SHA256          string `json:"sha256"`
}

// WorkshopInstaller is optionally implemented by adapters supporting Steam Workshop mod downloads.
type WorkshopInstaller interface {
	WorkshopAppID() string
	ResolveWorkshop(ctx context.Context, instDir, query string) (WorkshopResolveResult, error)
	InstallWorkshop(ctx context.Context, inst *config.Instance, instDir, dataDir string, items []WorkshopItem, progress func(pct int, msg string)) ([]WorkshopInstalledMod, error)
}

// CommandResolver locates the dedicated server executable and startup arguments.
type CommandResolver interface {
	ResolveCommand(inst *config.Instance, instDir string) (bin string, args []string, workDir string, err error)
}

// PreStartPreparer updates game configs, syncs mods/plugins, and validates saves before launch.
type PreStartPreparer interface {
	PreStart(inst *config.Instance, dirs InstanceDirs, now time.Time) ([]RuntimeEvent, error)
}

// ConsoleController executes runtime commands, flushes world saves, and triggers graceful stops.
type ConsoleController interface {
	ExecCommand(ctx context.Context, inst *config.Instance, instDir, command string) (string, error)
	SaveWorld(ctx context.Context, inst *config.Instance, instDir string) error
	GracefulStop(ctx context.Context, inst *config.Instance, instDir string) error
}

// LogMonitor returns an incremental log polling function scoped to one running instance.
type LogMonitor interface {
	NewLogPoller(inst *config.Instance, dirs InstanceDirs) func(now time.Time) []RuntimeEvent
}

// PlayerController provides online player queries and adapter-specific moderation templates.
type PlayerController interface {
	OnlineCount(ctx context.Context, inst *config.Instance, instDir string) (int, error)
	ListOnlinePlayers(ctx context.Context, inst *config.Instance, instDir string) ([]OnlinePlayer, error)
	BuildPlayerAction(req PlayerActionRequest) (Command, map[string]string, error)
}

// ItemCatalogProvider builds searchable item catalogs and serves optional loose icon files.
type ItemCatalogProvider interface {
	BuildItemCatalog(inst *config.Instance, instDir string) ([]ItemEntry, error)
	ResolveIconFile(inst *config.Instance, instDir, filename string) (string, error)
}

// InventoryProvider exposes optional player inventory inspection.
type InventoryProvider interface {
	InventoryStatus(inst *config.Instance, instDir string) InventoryStatus
	FetchInventory(ctx context.Context, inst *config.Instance, instDir, playerID string) (any, error)
}

// InstallStatus describes whether the game server binary is ready on disk.
type InstallStatus struct {
	Installed   bool   `json:"installed"`
	Executable  string `json:"executable,omitempty"`
	Message     string `json:"message"`
	MissingHint string `json:"missing_hint,omitempty"`
}

// InstallOptions carries transient setup parameters (credentials stay in memory only).
type InstallOptions struct {
	Source    string `json:"source"` // auto | local | link
	Version   string `json:"version"`
	LocalDir  string `json:"local_dir"`
	ServerDir string `json:"server_dir,omitempty"`
	DataDir   string `json:"-"`
	SteamUser string `json:"steam_user,omitempty"`
	SteamPass string `json:"steam_pass,omitempty"`
}

// ServerInstaller checks, lists versions for, and downloads/imports dedicated server files.
type ServerInstaller interface {
	CheckInstalled(inst *config.Instance, instDir string) InstallStatus
	ListVersions(ctx context.Context) ([]VersionOption, error)
	InstallServer(ctx context.Context, inst *config.Instance, instDir string, opts InstallOptions, progress func(pct int, msg string)) error
}

// SettingsConfigurator reads and persists game-specific world and server settings.
type SettingsConfigurator interface {
	ReadSettings(inst *config.Instance, instDir string) (map[string]string, error)
	ApplySettings(inst *config.Instance, instDir, saveRoot string, values map[string]string) error
}

// WorldLister discovers selectable world maps on disk for a game instance.
type WorldLister interface {
	ListWorlds(inst *config.Instance, instDir string) []FieldOption
}
