package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	SchemaVersion      = 1
	InstanceFilename   = "instance.yaml"
	TimestampLayoutUTC = "20060102-150405Z"
)

var validInstanceID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,39}$`)

// Instance is the single source of truth persisted as instance.yaml.
type Instance struct {
	SchemaVersion int         `yaml:"schema_version" json:"schema_version"`
	ID            string      `yaml:"id" json:"id"`
	DisplayName   string      `yaml:"display_name" json:"display_name"`
	Game          string      `yaml:"game" json:"game"`
	Version       string      `yaml:"version" json:"version"`
	ServerDir     string      `yaml:"server_dir" json:"server_dir"`
	SaveDir       string      `yaml:"save_dir" json:"save_dir"`
	GameWorld     string      `yaml:"game_world" json:"game_world"`
	GameName      string      `yaml:"game_name" json:"game_name"`
	Ports         PortsConfig `yaml:"ports" json:"ports"`
	Backup        BackupCfg   `yaml:"backup" json:"backup"`
	Guard         GuardCfg    `yaml:"guard" json:"guard"`
	ServerKitURL  string      `yaml:"serverkit_url,omitempty" json:"serverkit_url,omitempty"`
	ServerKitUser string      `yaml:"serverkit_user,omitempty" json:"-"`
	ServerKitPass string      `yaml:"serverkit_pass,omitempty" json:"-"`
	Mods          []ModEntry  `yaml:"mods" json:"mods"`
}

type PortsConfig struct {
	GameTCP         int `yaml:"game_tcp" json:"game_tcp"`
	GameUDPStart    int `yaml:"game_udp_start" json:"game_udp_start"`
	GameUDPEnd      int `yaml:"game_udp_end" json:"game_udp_end"`
	TelnetTCP       int `yaml:"telnet_tcp" json:"telnet_tcp"`
	WebDashboardTCP int `yaml:"web_dashboard_tcp" json:"web_dashboard_tcp"`
}

type BackupCfg struct {
	IntervalHours   int  `yaml:"interval_hours"`
	KeepCount       int  `yaml:"keep_count"`
	BackupAllWorlds bool `yaml:"backup_all_worlds"`
}

type GuardCfg struct {
	CrashRestart       bool   `yaml:"crash_restart"`
	MemoryThresholdMB  int    `yaml:"memory_threshold_mb"`
	DailyRestartTime   string `yaml:"daily_restart_time"`
	RequireEmptyServer bool   `yaml:"require_empty_server"`
}

type ModEntry struct {
	Name       string `yaml:"name"`
	Version    string `yaml:"version"`
	Enabled    bool   `yaml:"enabled"`
	SourceFile string `yaml:"source_file"`
	SHA256     string `yaml:"sha256"`
}

// WorldChangeWarning reports when saving would silently switch the active save directory.
type WorldChangeWarning struct {
	OldWorld string
	NewWorld string
	OldName  string
	NewName  string
}

func (w *WorldChangeWarning) String() string {
	return fmt.Sprintf("world binding changed: %s/%s -> %s/%s", w.OldWorld, w.OldName, w.NewWorld, w.NewName)
}

func FormatUTCTimestamp(t time.Time) string {
	return t.UTC().Format(TimestampLayoutUTC)
}

func ValidateInstanceID(id string) error {
	if !validInstanceID.MatchString(id) {
		return fmt.Errorf("invalid instance id %q: must match %s", id, validInstanceID.String())
	}
	return nil
}

func (inst *Instance) Validate() error {
	if inst.SchemaVersion == 0 {
		inst.SchemaVersion = SchemaVersion
	}
	if err := ValidateInstanceID(inst.ID); err != nil {
		return err
	}
	if inst.Game == "" {
		return fmt.Errorf("instance %q: game is required", inst.ID)
	}
	if inst.ServerDir == "" || inst.SaveDir == "" {
		return fmt.Errorf("instance %q: server_dir and save_dir are required", inst.ID)
	}
	if err := validateDirSetting("server_dir", inst.ServerDir); err != nil {
		return fmt.Errorf("instance %q: %w", inst.ID, err)
	}
	if err := validateDirSetting("save_dir", inst.SaveDir); err != nil {
		return fmt.Errorf("instance %q: %w", inst.ID, err)
	}
	if inst.Backup.IntervalHours < 0 || inst.Backup.KeepCount < 0 {
		return fmt.Errorf("instance %q: backup interval/keep_count cannot be negative", inst.ID)
	}
	for name, p := range map[string]int{
		"game_tcp":          inst.Ports.GameTCP,
		"game_udp_start":    inst.Ports.GameUDPStart,
		"game_udp_end":      inst.Ports.GameUDPEnd,
		"telnet_tcp":        inst.Ports.TelnetTCP,
		"web_dashboard_tcp": inst.Ports.WebDashboardTCP,
	} {
		if p < 0 || p > 65535 {
			return fmt.Errorf("instance %q: port %s=%d out of range", inst.ID, name, p)
		}
	}
	if inst.Ports.GameUDPEnd > 0 && inst.Ports.GameUDPStart > inst.Ports.GameUDPEnd {
		return fmt.Errorf("instance %q: game_udp_start (%d) > game_udp_end (%d)", inst.ID, inst.Ports.GameUDPStart, inst.Ports.GameUDPEnd)
	}
	if inst.ServerKitURL != "" && !strings.HasPrefix(inst.ServerKitURL, "http://") && !strings.HasPrefix(inst.ServerKitURL, "https://") {
		return fmt.Errorf("instance %q: serverkit_url must use http:// or https://", inst.ID)
	}
	return nil
}

func validateDirSetting(field, val string) error {
	clean := filepath.Clean(strings.TrimSpace(val))
	if clean == "" || clean == "." {
		return fmt.Errorf("%s cannot be empty", field)
	}
	if !filepath.IsAbs(clean) {
		for _, seg := range strings.Split(filepath.ToSlash(clean), "/") {
			if seg == ".." {
				return fmt.Errorf("%s relative path cannot contain '..'", field)
			}
		}
	}
	return nil
}

// ResolveDir resolves configured (relative to baseDir or absolute) cleanly.
func ResolveDir(baseDir, configured string) string {
	clean := filepath.Clean(strings.TrimSpace(configured))
	if clean == "" || clean == "." {
		return baseDir
	}
	if filepath.IsAbs(clean) {
		return clean
	}
	return filepath.Join(baseDir, clean)
}

func (inst *Instance) ResolvedServerDir(instDir string) string {
	if inst == nil || inst.ServerDir == "" {
		return filepath.Join(instDir, "server")
	}
	return ResolveDir(instDir, inst.ServerDir)
}

func (inst *Instance) ResolvedSaveDir(instDir string) string {
	if inst == nil || inst.SaveDir == "" {
		return filepath.Join(instDir, "saves")
	}
	return ResolveDir(instDir, inst.SaveDir)
}

func LoadInstance(path string) (*Instance, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read instance config %s: %w", path, err)
	}
	var inst Instance
	if err := yaml.Unmarshal(b, &inst); err != nil {
		return nil, fmt.Errorf("parse instance config %s: %w", path, err)
	}
	if err := inst.Validate(); err != nil {
		return nil, err
	}
	return &inst, nil
}

// SaveInstance atomically writes instance.yaml and returns a warning if GameWorld/GameName changed.
func SaveInstance(path string, inst *Instance) (*WorldChangeWarning, error) {
	if err := inst.Validate(); err != nil {
		return nil, err
	}

	var warn *WorldChangeWarning
	if prev, err := LoadInstance(path); err == nil {
		if (prev.GameWorld != "" && prev.GameWorld != inst.GameWorld) ||
			(prev.GameName != "" && prev.GameName != inst.GameName) {
			warn = &WorldChangeWarning{
				OldWorld: prev.GameWorld,
				NewWorld: inst.GameWorld,
				OldName:  prev.GameName,
				NewName:  inst.GameName,
			}
		}
	}

	data, err := yaml.Marshal(inst)
	if err != nil {
		return nil, fmt.Errorf("marshal instance %s: %w", inst.ID, err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".instance-*.yaml.tmp")
	if err != nil {
		return nil, fmt.Errorf("create temp config: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return nil, fmt.Errorf("rename temp config to %s: %w", path, err)
	}
	cleanup = false
	return warn, nil
}
