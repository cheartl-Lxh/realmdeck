package sevendtd

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLogWatcherIncrementalDedupAndParsing(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "output_log_dedi.txt")
	w := NewLogWatcher(logPath, 60*time.Second)

	batch1 := "" +
		"2026-12-06T00:00:47 WRN Sector offset < 3 R=-6/-6 C=-161/-174 Off=0 Len=1 DataLen=3764\n" +
		"2026-12-06T00:01:11 WRN Sector offset < 3 R=-6/-6 C=-161/-174 Off=1 Len=1 DataLen=3773\n" +
		"2026-12-06T17:56:12 [FELLTHROUGHWORLD] Player is under the world from (-3032.01, -0.03, -2809.39)\n" +
		"2026-12-06T15:32:01 INF createWorld() done\n" +
		"2026-12-06T15:32:02 INF StartGame done\n" +
		"2026-12-06T15:32:03 INF [EOS] Server registered\n" +
		"ERR Failed initializing ModAPI in mod Foo\n" +
		"WRN [MODS] Mod with same name (QuickStackNearby) already loaded, ignoring\n"
	if err := os.WriteFile(logPath, []byte(batch1), 0o640); err != nil {
		t.Fatal(err)
	}

	var snaps []LogEvent
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	events, err := w.Poll(t0, func(ev LogEvent) {
		snaps = append(snaps, ev)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 8 {
		t.Fatalf("got %d events, want 8: %+v", len(events), events)
	}
	// Two errors in r.-6.-6.7rg within 60s must trigger only 1 early snapshot.
	if len(snaps) != 1 || snaps[0].RegionFile != "r.-6.-6.7rg" {
		t.Fatalf("dedup failed: %+v", snaps)
	}
	if events[2].Kind != EventFellThrough || events[2].RegionFile != "r.-6.-6.7rg" {
		t.Fatalf("fell-through mapping mismatch: %+v", events[2])
	}

	// Append after dedup window expires -> triggers a second snapshot.
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("2026-12-06T00:02:00 EXC Incorrect region file header R=-6/-6\n")
	_ = f.Close()

	events2, err := w.Poll(t0.Add(65*time.Second), func(ev LogEvent) {
		snaps = append(snaps, ev)
	})
	if err != nil || len(events2) != 1 || len(snaps) != 2 {
		t.Fatalf("second poll mismatch: events2=%+v snaps=%+v err=%v", events2, snaps, err)
	}
}
