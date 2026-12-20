package tshock

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func TestEnsureConfigPreservesUnknownFieldsAndToken(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "tshock", "config.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o750); err != nil {
		t.Fatal(err)
	}
	seed := `{"Settings":{"MaxSlots":12,"WorldEvil":"corruption"},"CustomKey":"keep"}`
	if err := os.WriteFile(cfgPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	inst := &config.Instance{
		ID:        "ts-1",
		Game:      "tshock",
		ServerDir: "server",
		SaveDir:   "saves",
		Ports:     config.PortsConfig{GameTCP: 7778, WebDashboardTCP: 7879},
	}

	tok1, err := EnsureConfig(cfgPath, inst)
	if err != nil {
		t.Fatalf("first EnsureConfig failed: %v", err)
	}
	if len(tok1) < 32 {
		t.Fatalf("expected strong random token, got len=%d", len(tok1))
	}
	if got := ReadRestToken(cfgPath); got != tok1 {
		t.Fatalf("ReadRestToken mismatch: got %q want %q", got, tok1)
	}

	tok2, err := EnsureConfig(cfgPath, inst)
	if err != nil {
		t.Fatalf("second EnsureConfig failed: %v", err)
	}
	if tok2 != tok1 {
		t.Fatalf("expected existing token to be reused, got %q != %q", tok2, tok1)
	}

	raw, _ := os.ReadFile(cfgPath)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["CustomKey"] != "keep" {
		t.Fatalf("unknown top-level key dropped: %+v", doc)
	}
	settings := doc["Settings"].(map[string]any)
	if settings["MaxSlots"].(float64) != 12 || settings["RestApiEnabled"] != true ||
		settings["RestApiPort"].(float64) != 7879 || settings["ServerPort"].(float64) != 7778 {
		t.Fatalf("settings mismatch: %+v", settings)
	}
}

func TestSyncPluginsLeavesUnmanagedDLLs(t *testing.T) {
	instDir := t.TempDir()
	srvPlugins := filepath.Join(instDir, "server", "ServerPlugins")
	_ = os.MkdirAll(srvPlugins, 0o750)
	_ = os.WriteFile(filepath.Join(srvPlugins, "TShockAPI.dll"), []byte("core"), 0o640)
	_ = os.WriteFile(filepath.Join(srvPlugins, "OldPlugin.dll"), []byte("old"), 0o640)

	_ = os.MkdirAll(filepath.Join(instDir, "mods", "GoodMod"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "mods", "GoodMod", "Good.dll"), []byte("good"), 0o640)
	_ = os.MkdirAll(filepath.Join(instDir, "mods_disabled", "OffMod"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "mods_disabled", "OffMod", "OldPlugin.dll"), []byte("old"), 0o640)

	synced, removed, err := SyncPlugins(instDir, srvPlugins)
	if err != nil {
		t.Fatalf("SyncPlugins failed: %v", err)
	}
	if synced != 1 || removed != 1 {
		t.Fatalf("got synced=%d removed=%d, want 1/1", synced, removed)
	}
	if _, err := os.Stat(filepath.Join(srvPlugins, "TShockAPI.dll")); err != nil {
		t.Fatalf("unmanaged TShockAPI.dll must not be removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvPlugins, "Good.dll")); err != nil {
		t.Fatalf("enabled Good.dll missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvPlugins, "OldPlugin.dll")); !os.IsNotExist(err) {
		t.Fatalf("disabled OldPlugin.dll should be removed, err=%v", err)
	}
}

func TestRestClientResponsesAndTokenRedaction(t *testing.T) {
	const secret = "super-secret-token-value-12345"
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/server/status", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"200","name":"Demo","serverversion":"1.4.4.9","port":7777,"playercount":1,"maxplayers":8}`))
	})
	mux.HandleFunc("/v3/server/rawcmd", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != secret {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"status":"403","error":"forbidden"}`))
			return
		}
		if r.URL.Query().Get("cmd") == "/single" {
			_, _ = w.Write([]byte(`{"status":200,"response":"ok-single"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"200","response":["line1","line2"]}`))
	})
	mux.HandleFunc("/v2/server/broadcast", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "200", "response": "sent:" + r.URL.Query().Get("msg")})
	})
	mux.HandleFunc("/v2/players/list", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"200","players":[{"nickname":"Hero","username":"hero","group":"vip","active":true,"state":10,"team":1}]}`))
	})
	mux.HandleFunc("/v2/world/save", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"200","response":"World saved."}`))
	})
	mux.HandleFunc("/v2/server/off", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("confirm") != "true" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"status":"200","response":"bye"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	rc := &RestClient{BaseURL: srv.URL, Token: secret}
	ctx := context.Background()

	st, err := rc.Status(ctx)
	if err != nil || st.PlayerCount != 1 || st.ServerVersion != "1.4.4.9" {
		t.Fatalf("Status mismatch: %+v err=%v", st, err)
	}
	if out, err := rc.RawCmd(ctx, "/list"); err != nil || out != "line1\nline2" {
		t.Fatalf("RawCmd array mismatch: %q err=%v", out, err)
	}
	if out, err := rc.RawCmd(ctx, "/single"); err != nil || out != "ok-single" {
		t.Fatalf("RawCmd string mismatch: %q err=%v", out, err)
	}
	if out, err := rc.Broadcast(ctx, "hello world"); err != nil || out != "sent:hello world" {
		t.Fatalf("Broadcast mismatch: %q err=%v", out, err)
	}
	pls, err := rc.PlayersList(ctx)
	if err != nil || len(pls) != 1 || pls[0].Nickname != "Hero" || pls[0].Group != "vip" {
		t.Fatalf("PlayersList mismatch: %+v err=%v", pls, err)
	}
	if err := rc.SaveWorld(ctx); err != nil {
		t.Fatalf("SaveWorld failed: %v", err)
	}
	if err := rc.Shutdown(ctx, true); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}

	// Token must never leak in transport error strings.
	bad := &RestClient{BaseURL: "http://127.0.0.1:1", Token: secret, Timeout: 200 * time.Millisecond}
	_, err = bad.RawCmd(ctx, "/help")
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("expected redacted transport error, got %v", err)
	}
}

func TestLogWatcherDetectsLifecycleAndTruncation(t *testing.T) {
	instDir := t.TempDir()
	logDir := filepath.Join(instDir, "logs")
	_ = os.MkdirAll(logDir, 0o750)
	logPath := filepath.Join(logDir, "2026-12-18.log")
	_ = os.WriteFile(logPath, []byte(
		"Plugin DemoPlugin v1.0 loaded.\n"+
			"Listening on port 7777\n"+
			"Failed to load plugin Bad.dll\n"+
			"World saved.\n",
	), 0o640)

	lw := NewLogWatcher(instDir)
	evs := lw.Poll(time.Now())
	if len(evs) != 4 || !evs[1].GameReady || evs[2].EventType != EventPluginError {
		t.Fatalf("unexpected events: %+v", evs)
	}
	if second := lw.Poll(time.Now()); len(second) != 0 {
		t.Fatalf("expected no duplicate events, got %+v", second)
	}
	// Truncation must reset offset and detect subsequent lines.
	_ = os.WriteFile(logPath, []byte("Server started\n"), 0o640)
	evs = lw.Poll(time.Now())
	if len(evs) != 1 || !evs[0].GameReady {
		t.Fatalf("expected game_ready after truncation, got %+v", evs)
	}
}

func TestItemCatalogAndIconSafety(t *testing.T) {
	instDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(instDir, "cache", "item_icons"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "cache", "items.json"),
		[]byte(`[{"item_id":"9999","display_name":"自定义刃 (Custom Blade)","mod_source":"custom"}]`), 0o640)
	_ = os.WriteFile(filepath.Join(instDir, "cache", "item_icons", "zenith.png"), []byte("png"), 0o640)

	ad := NewAdapter()
	items, err := ad.BuildItemCatalog(nil, instDir)
	if err != nil {
		t.Fatalf("BuildItemCatalog failed: %v", err)
	}
	foundZenith, foundCustom := false, false
	for _, it := range items {
		if it.ItemID == "4956" && strings.Contains(it.DisplayName, "天顶剑") {
			foundZenith = true
		}
		if it.ItemID == "9999" && strings.Contains(it.DisplayName, "自定义刃") {
			foundCustom = true
		}
	}
	if !foundZenith || !foundCustom {
		t.Fatalf("catalog missing expected items: zenith=%v custom=%v", foundZenith, foundCustom)
	}
	if _, err := ad.ResolveIconFile(nil, instDir, "../items.json"); err == nil {
		t.Fatal("expected traversal icon path to be rejected")
	}
	if p, err := ad.ResolveIconFile(nil, instDir, "zenith.png"); err != nil || !strings.HasSuffix(p, "zenith.png") {
		t.Fatalf("valid icon lookup failed: %q err=%v", p, err)
	}
	if _, err := ad.ResolveIconFile(nil, instDir, "missing.png"); !os.IsNotExist(err) {
		t.Fatalf("expected os.ErrNotExist for missing icon, got %v", err)
	}
}

func TestResolveCommandAndPlayerActions(t *testing.T) {
	instDir := t.TempDir()
	srvDir := filepath.Join(instDir, "server")
	saveDir := filepath.Join(instDir, "saves")
	_ = os.MkdirAll(srvDir, 0o750)
	_ = os.MkdirAll(saveDir, 0o750)
	_ = os.WriteFile(filepath.Join(srvDir, "TShock.Server.exe"), []byte("bin"), 0o640)

	ad := NewAdapter()
	inst := &config.Instance{
		ID:        "ts-1",
		Game:      "tshock",
		ServerDir: "server",
		SaveDir:   "saves",
		GameName:  "FriendsWorld",
		Ports:     config.PortsConfig{GameTCP: 7777, WebDashboardTCP: 7878},
	}

	_, args, _, err := ad.ResolveCommand(inst, instDir)
	if err != nil {
		t.Fatalf("ResolveCommand failed: %v", err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-autocreate 2") || !strings.Contains(joined, "FriendsWorld.wld") || !strings.Contains(joined, "-port 7777") {
		t.Fatalf("unexpected launch args: %s", joined)
	}

	// Existing world file must omit -autocreate.
	_ = os.WriteFile(filepath.Join(saveDir, "FriendsWorld.wld"), []byte("wld"), 0o640)
	_, args, _, err = ad.ResolveCommand(inst, instDir)
	if err != nil || strings.Contains(strings.Join(args, " "), "-autocreate") {
		t.Fatalf("existing world should not pass -autocreate: args=%v err=%v", args, err)
	}

	// Traversal world name must be rejected.
	badInst := *inst
	badInst.GameName = "../evil"
	if _, _, _, err := ad.ResolveCommand(&badInst, instDir); err == nil {
		t.Fatal("expected traversal world name to be rejected")
	}

	cmd, params, err := ad.BuildPlayerAction(adapter.PlayerActionRequest{Action: "give_item", Player: "Hero", Item: "4956", Count: "1"})
	if err != nil || cmd.Template != "give {{item}} {{player}} {{count}}" || params["item"] != "4956" {
		t.Fatalf("unexpected give_item mapping: cmd=%+v params=%+v err=%v", cmd, params, err)
	}
	if _, _, err := ad.BuildPlayerAction(adapter.PlayerActionRequest{Action: "whitelist", Player: "Hero"}); err == nil {
		t.Fatal("expected unsupported whitelist action error")
	}
}


func TestPickReleaseAssetSupportsBothX64AndAmd64(t *testing.T) {
	releases := []ghRelease{
		{
			TagName: "v5.2.4",
			Assets: []ghAsset{
				{Name: "TShock-5.2.4-for-Terraria-1.4.4.9-win-amd64-Release.zip"},
				{Name: "TShock-5.2.4-for-Terraria-1.4.4.9-linux-amd64-Release.zip"},
			},
		},
	}
	if a, tag, err := pickReleaseAsset(releases, "v5.2.4", "windows", "amd64"); err != nil || tag != "v5.2.4" || !strings.Contains(a.Name, "win-amd64") {
		t.Fatalf("expected v5.2.4 windows/amd64 match, got %+v tag=%q err=%v", a, tag, err)
	}
	if a, tag, err := pickReleaseAsset(releases, "v5.2.4", "linux", "amd64"); err != nil || tag != "v5.2.4" || !strings.Contains(a.Name, "linux-amd64") {
		t.Fatalf("expected v5.2.4 linux/amd64 match, got %+v tag=%q err=%v", a, tag, err)
	}
}
