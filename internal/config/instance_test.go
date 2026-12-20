package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstanceRoundTripAndWorldWarning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, InstanceFilename)

	inst := &Instance{
		ID:          "7dtd-main",
		DisplayName: "Main Server",
		Game:        "7dtd",
		Version:     "public",
		ServerDir:   "server",
		SaveDir:     "saves",
		GameWorld:   "Redeker City",
		GameName:    "MyRWG08",
		Ports: PortsConfig{
			GameTCP:      26900,
			GameUDPStart: 26900,
			GameUDPEnd:   26903,
			TelnetTCP:    8081,
		},
		Backup: BackupCfg{IntervalHours: 6, KeepCount: 16, BackupAllWorlds: true},
		Guard:  GuardCfg{CrashRestart: true, MemoryThresholdMB: 6144, RequireEmptyServer: true},
	}

	warn, err := SaveInstance(path, inst)
	if err != nil {
		t.Fatalf("SaveInstance failed: %v", err)
	}
	if warn != nil {
		t.Fatalf("unexpected warning on first save: %v", warn)
	}

	got, err := LoadInstance(path)
	if err != nil {
		t.Fatalf("LoadInstance failed: %v", err)
	}
	if got.SchemaVersion != SchemaVersion || got.GameName != "MyRWG08" || got.Ports.GameUDPEnd != 26903 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}

	// Ensure no temp files were left behind.
	tmps, _ := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if len(tmps) != 0 {
		t.Fatalf("leftover temp files: %v", tmps)
	}

	got.GameName = "MyRWG09"
	warn, err = SaveInstance(path, got)
	if err != nil {
		t.Fatalf("second SaveInstance failed: %v", err)
	}
	if warn == nil || warn.OldName != "MyRWG08" || warn.NewName != "MyRWG09" {
		t.Fatalf("expected world change warning, got %+v", warn)
	}
}

func TestValidateInstanceID(t *testing.T) {
	bad := []string{"", "a", "../evil", "7dtd/main", "中文服", "UpperCase", "has space"}
	for _, id := range bad {
		if err := ValidateInstanceID(id); err == nil {
			t.Errorf("expected error for invalid id %q", id)
		}
	}
	good := []string{"7dtd-main", "mc_01", "terraria-friends"}
	for _, id := range good {
		if err := ValidateInstanceID(id); err != nil {
			t.Errorf("unexpected error for valid id %q: %v", id, err)
		}
	}
}

func TestFormatUTCTimestamp(t *testing.T) {
	ts := FormatUTCTimestamp(time.Date(2026, 12, 18, 20, 30, 5, 0, time.FixedZone("CST", 8*3600)))
	if ts != "20261218-123005Z" {
		t.Fatalf("got %q, want 20261218-123005Z", ts)
	}
	if strings.Contains(ts, ":") {
		t.Fatalf("timestamp contains NTFS-illegal colon: %q", ts)
	}
}

func TestResolveDirAndTraversalGuard(t *testing.T) {
	base := t.TempDir()
	abs := filepath.Join(t.TempDir(), "custom-srv")
	inst := &Instance{ID: "i1", Game: "7dtd", ServerDir: abs, SaveDir: "custom/saves"}
	if err := inst.Validate(); err != nil {
		t.Fatalf("expected valid custom dirs: %v", err)
	}
	if got := inst.ResolvedServerDir(base); got != filepath.Clean(abs) {
		t.Fatalf("expected abs server dir %q, got %q", abs, got)
	}
	if got := inst.ResolvedSaveDir(base); got != filepath.Join(base, "custom", "saves") {
		t.Fatalf("expected joined save dir, got %q", got)
	}
	bad := &Instance{ID: "i1", Game: "7dtd", ServerDir: "../escape", SaveDir: "saves"}
	if err := bad.Validate(); err == nil {
		t.Fatal("expected relative '..' server_dir to be rejected")
	}
}
