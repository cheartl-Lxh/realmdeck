package space

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectBreakdownAndLowSpaceGuard(t *testing.T) {
	base := t.TempDir()
	_ = os.MkdirAll(filepath.Join(base, "backups"), 0o750)
	_ = os.MkdirAll(filepath.Join(base, "logs"), 0o750)
	_ = os.WriteFile(filepath.Join(base, "backups", "a.zip"), make([]byte, 1024), 0o640)
	_ = os.WriteFile(filepath.Join(base, "logs", "app.log"), make([]byte, 256), 0o640)

	rep, err := Inspect(base, 1024)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if rep.TotalBytes == 0 || rep.FreeBytes == 0 {
		t.Fatalf("expected non-zero disk stats: %+v", rep)
	}
	if rep.Breakdown.BackupsBytes != 1024 || rep.Breakdown.LogsBytes != 256 {
		t.Fatalf("unexpected breakdown: %+v", rep.Breakdown)
	}

	// Requiring MaxInt64 bytes free must refuse startup.
	if err := EnsureCanStart(base, math.MaxInt64); err == nil {
		t.Fatal("expected EnsureCanStart to refuse startup under low-space threshold")
	}
}
