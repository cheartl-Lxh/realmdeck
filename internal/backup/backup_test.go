package backup

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func testInst() *config.Instance {
	return &config.Instance{
		ID:        "7dtd-main",
		Game:      "7dtd",
		Version:   "public",
		ServerDir: "server",
		SaveDir:   "saves",
	}
}

func TestSnapshotRestoreAndPrune(t *testing.T) {
	base := t.TempDir()
	saveRoot := filepath.Join(base, "Saves")
	bakRoot := filepath.Join(base, "backups", "7dtd-main")

	// Two separate worlds must both be included in backup.
	_ = os.MkdirAll(filepath.Join(saveRoot, "Redeker City", "MyRWG08"), 0o750)
	_ = os.MkdirAll(filepath.Join(saveRoot, "South Beehoji Valley", "MyRWG09"), 0o750)
	_ = os.WriteFile(filepath.Join(saveRoot, "Redeker City", "MyRWG08", "main.ttw"), []byte("v1"), 0o640)
	_ = os.WriteFile(filepath.Join(saveRoot, "South Beehoji Valley", "MyRWG09", "main.ttw"), []byte("s1"), 0o640)

	t1 := time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
	snap1, err := CreateSnapshot(testInst(), saveRoot, bakRoot, "scheduled", t1)
	if err != nil {
		t.Fatalf("CreateSnapshot 1 failed: %v", err)
	}
	if len(snap1.Manifest.Worlds) != 2 {
		t.Fatalf("expected 2 worlds in manifest, got %+v", snap1.Manifest.Worlds)
	}

	// Mutate live world, then restore snap1 -> must create prerollback_* and revert main.ttw to v1.
	_ = os.WriteFile(filepath.Join(saveRoot, "Redeker City", "MyRWG08", "main.ttw"), []byte("v2-mutated"), 0o640)
	pre, err := Restore(testInst(), snap1.Archive, saveRoot, bakRoot, t1.Add(time.Hour))
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !strings.Contains(filepath.Base(pre.Dir), "prerollback_") {
		t.Fatalf("expected prerollback dir, got %s", pre.Dir)
	}
	got, _ := os.ReadFile(filepath.Join(saveRoot, "Redeker City", "MyRWG08", "main.ttw"))
	if string(got) != "v1" {
		t.Fatalf("restored content=%q, want v1", string(got))
	}

	// Add two more regular snapshots and prune to keep 2 -> oldest removed, prerollback preserved.
	_, _ = CreateSnapshot(testInst(), saveRoot, bakRoot, "scheduled", t1.Add(6*time.Hour))
	_, _ = CreateSnapshot(testInst(), saveRoot, bakRoot, "scheduled", t1.Add(12*time.Hour))
	removed, err := Prune(bakRoot, 2)
	if err != nil || removed != 1 {
		t.Fatalf("Prune removed=%d err=%v, want 1", removed, err)
	}
	if _, err := os.Stat(pre.Dir); err != nil {
		t.Fatalf("prerollback backup should be preserved: %v", err)
	}
}

func TestExtractZipSafeBlocksZipSlip(t *testing.T) {
	base := t.TempDir()
	evilZip := filepath.Join(base, "evil.zip")
	f, err := os.Create(evilZip)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../escape.txt")
	_, _ = w.Write([]byte("pwned"))
	_ = zw.Close()
	_ = f.Close()

	if err := extractZipSafe(evilZip, filepath.Join(base, "dst")); err == nil {
		t.Fatal("expected ZipSlip entry to be rejected")
	}
}
