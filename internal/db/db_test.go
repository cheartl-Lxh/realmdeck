package db

import (
	"path/filepath"
	"testing"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func TestOpenSyncAuditAndJobRecovery(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	mode, err := st.JournalMode()
	if err != nil {
		t.Fatalf("JournalMode failed: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode=%q, want wal", mode)
	}

	inst := &config.Instance{
		ID:          "7dtd-main",
		DisplayName: "Main",
		Game:        "7dtd",
		Version:     "public",
		ServerDir:   "server",
		SaveDir:     "saves",
		GameWorld:   "Redeker City",
		GameName:    "MyRWG08",
		Mods: []config.ModEntry{
			{Name: "TeleportScroll", Version: "1.0.0", Enabled: true, SourceFile: "zzzz_TeleportScroll"},
		},
	}
	if err := st.SyncInstanceIndex(inst); err != nil {
		t.Fatalf("SyncInstanceIndex failed: %v", err)
	}
	if err := st.SetInstanceRuntime("7dtd-main", "running", 1234); err != nil {
		t.Fatalf("SetInstanceRuntime failed: %v", err)
	}
	// Re-syncing config must preserve runtime status/pid.
	inst.DisplayName = "Main Renamed"
	if err := st.SyncInstanceIndex(inst); err != nil {
		t.Fatalf("second SyncInstanceIndex failed: %v", err)
	}
	status, pid, err := st.GetInstanceStatus("7dtd-main")
	if err != nil || status != "running" || pid != 1234 {
		t.Fatalf("runtime state overwritten: status=%q pid=%d err=%v", status, pid, err)
	}

	if _, err := st.StartJob("7dtd-main", "backup"); err != nil {
		t.Fatalf("StartJob failed: %v", err)
	}
	recovered, err := st.RecoverInterruptedJobs()
	if err != nil || recovered != 1 {
		t.Fatalf("RecoverInterruptedJobs=%d err=%v, want 1", recovered, err)
	}

	if err := st.AppendAudit(AuditEntry{
		Actor:         "admin",
		Role:          "admin",
		Action:        "rollback",
		Target:        "7dtd-main",
		ParamsSummary: "snapshot=20261218-120000Z",
		Result:        "ok",
	}); err != nil {
		t.Fatalf("AppendAudit failed: %v", err)
	}
	logs, err := st.ListAudit(10)
	if err != nil || len(logs) != 1 || logs[0].Action != "rollback" {
		t.Fatalf("ListAudit mismatch: %+v err=%v", logs, err)
	}

	if err := st.UpsertUser("admin", "$2a$10$hash", "admin"); err != nil {
		t.Fatalf("UpsertUser failed: %v", err)
	}
	sum, err := st.Summary()
	if err != nil {
		t.Fatalf("Summary failed: %v", err)
	}
	if sum.InstanceCount != 1 || sum.UserCount != 1 || sum.InterruptedJobs != 1 || sum.AuditCount != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}

	if err := st.AppendEvent(EventEntry{InstanceID: "7dtd-main", EventType: "game_ready", Message: "StartGame done"}); err != nil {
		t.Fatal(err)
	}
	if evs, err := st.ListEvents("7dtd-main", 10); err != nil || len(evs) != 1 || evs[0].EventType != "game_ready" {
		t.Fatalf("ListEvents mismatch: %+v err=%v", evs, err)
	}
	if err := st.RecordSnapshot("7dtd-main", "20261218-120000Z", "bak/snap", 123, "scheduled_6h", "hash"); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceItemCatalog("7dtd-main", []ItemCatalogEntry{
		{ItemID: "modBlade", DisplayName: "模组光剑", IconPath: "loose:blade.png", ModSource: "DemoMod"},
		{ItemID: "wood", DisplayName: "木头", ModSource: "vanilla"},
	}); err != nil {
		t.Fatal(err)
	}
	if items, err := st.SearchItemCatalog("7dtd-main", "光剑", 10); err != nil || len(items) != 1 || items[0].ItemID != "modBlade" {
		t.Fatalf("SearchItemCatalog mismatch: %+v err=%v", items, err)
	}
	if items, total, sources, err := st.SearchItemCatalogFiltered("7dtd-main", "", "DemoMod", 10); err != nil || total != 1 || len(items) != 1 || len(sources) != 2 {
		t.Fatalf("SearchItemCatalogFiltered mismatch: items=%+v total=%d sources=%+v err=%v", items, total, sources, err)
	}
}
