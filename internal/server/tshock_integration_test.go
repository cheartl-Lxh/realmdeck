package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheartl-Lxh/realmdeck/adapters/sevendtd"
	"github.com/cheartl-Lxh/realmdeck/adapters/tshock"
	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
)

func TestMockTShockHelper(t *testing.T) {
	if os.Getenv("RD_MOCK_TSHOCK") != "1" {
		return
	}
	restPort := os.Getenv("RD_MOCK_TS_REST_PORT")
	cfgPath := os.Getenv("RD_MOCK_TS_CFG")
	logPath := os.Getenv("RD_MOCK_TS_LOG")
	if logPath != "" {
		_ = os.MkdirAll(filepath.Dir(logPath), 0o750)
		_ = os.WriteFile(logPath, []byte("Plugin Demo v1.0 loaded.\nServer started\n"), 0o640)
	}
	done := make(chan struct{})
	checkToken := func(r *http.Request) bool {
		want := tshock.ReadRestToken(cfgPath)
		return want != "" && r.URL.Query().Get("token") == want
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/players/list", func(w http.ResponseWriter, r *http.Request) {
		if !checkToken(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"status":"200","players":[{"nickname":"Hero","username":"hero","group":"vip","active":true,"state":10}]}`))
	})
	mux.HandleFunc("/v2/server/broadcast", func(w http.ResponseWriter, r *http.Request) {
		if !checkToken(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "200", "response": "BROADCAST:" + r.URL.Query().Get("msg")})
	})
	mux.HandleFunc("/v3/server/rawcmd", func(w http.ResponseWriter, r *http.Request) {
		if !checkToken(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "200", "response": []string{"RAW:" + r.URL.Query().Get("cmd")}})
	})
	mux.HandleFunc("/v2/world/save", func(w http.ResponseWriter, r *http.Request) {
		if !checkToken(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"status":"200","response":"World saved."}`))
	})
	mux.HandleFunc("/v2/server/off", func(w http.ResponseWriter, r *http.Request) {
		if !checkToken(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"status":"200","response":"shutting down"}`))
		go func() { close(done) }()
	})
	ln, err := net.Listen("tcp", "127.0.0.1:"+restPort)
	if err != nil {
		os.Exit(2)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
	}
	_ = srv.Close()
	os.Exit(0)
}

func TestMultiGameServerWithTShockEndToEnd(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	restPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	srv := New(dataDir, "127.0.0.1:18080", "0.5.0-m2", st, sevendtd.NewAdapter(), tshock.NewAdapter())
	srv.Probe = func(int) bool { return true }
	srv.MinFreeBytes = 1024
	srv.LogPollInterval = 40 * time.Millisecond
	srv.GuardInterval = 500 * time.Millisecond
	srv.SnapshotCheckInterval = 500 * time.Millisecond
	srv.SaveWaitDuration = 20 * time.Millisecond
	srv.StopTimeout = 3 * time.Second
	srv.ResolveCommand = func(inst *config.Instance, instDir string) (string, []string, string, error) {
		t.Setenv("RD_MOCK_TSHOCK", "1")
		t.Setenv("RD_MOCK_TS_REST_PORT", jsonNumberString(inst.Ports.WebDashboardTCP))
		t.Setenv("RD_MOCK_TS_CFG", filepath.Join(instDir, "server", "tshock", "config.json"))
		t.Setenv("RD_MOCK_TS_LOG", filepath.Join(instDir, "logs", "mock.log"))
		return os.Args[0], []string{"-test.run=TestMockTShockHelper"}, instDir, nil
	}
	t.Cleanup(func() { srv.Shutdown(t.Context()) })

	_, do := loginTestServer(t, dataDir, srv)

	// 1. Both adapters registered and sorted deterministically.
	adsRes := do(http.MethodGet, "/api/adapters", nil, "")
	var ads []adapter.Spec
	if err := json.Unmarshal(adsRes.Body.Bytes(), &ads); err != nil {
		t.Fatal(err)
	}
	if len(ads) != 2 || ads[0].ID != "7dtd" || ads[1].ID != "tshock" {
		t.Fatalf("unexpected adapters: %+v", ads)
	}
	if !ads[0].Features.ItemQuality || ads[1].Features.ItemQuality || ads[1].Features.ModsLabel != "插件管理" {
		t.Fatalf("unexpected adapter features: 7dtd=%+v tshock=%+v", ads[0].Features, ads[1].Features)
	}

	// 2. Coexisting instances get distinct non-overlapping ports across games.
	create := func(body string) config.Instance {
		t.Helper()
		r := do(http.MethodPost, "/api/instances", bytes.NewBufferString(body), "application/json")
		if r.Code != http.StatusCreated {
			t.Fatalf("create failed: %d %s", r.Code, r.Body.String())
		}
		var inst config.Instance
		if err := json.Unmarshal(r.Body.Bytes(), &inst); err != nil {
			t.Fatal(err)
		}
		return inst
	}
	_ = create(`{"id":"s7-a","game":"7dtd","game_world":"Navezgane","game_name":"Alpha"}`)
	ts1 := create(`{"id":"ts-1","game":"tshock","game_name":"FriendsWorld"}`)
	ts2 := create(`{"id":"ts-2","game":"tshock","game_name":"BossWorld"}`)
	if ts1.Ports.GameTCP != 7777 || ts1.Ports.WebDashboardTCP != 7878 ||
		ts2.Ports.GameTCP != 7778 || ts2.Ports.WebDashboardTCP != 7879 {
		t.Fatalf("unexpected tshock ports: ts1=%+v ts2=%+v", ts1.Ports, ts2.Ports)
	}

	// Point ts-1 REST port to the reserved loopback port and seed world save + plugin zip.
	instDir := filepath.Join(dataDir, "instances", "ts-1")
	yamlPath := filepath.Join(instDir, config.InstanceFilename)
	ts1.Ports.WebDashboardTCP = restPort
	_, _ = config.SaveInstance(yamlPath, &ts1)
	_ = st.SyncInstanceIndex(&ts1)
	_ = os.MkdirAll(filepath.Join(instDir, "saves"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "saves", "FriendsWorld.wld"), []byte("wld-clean"), 0o640)

	// 3. Plugin upload validates extension whitelist (.dll allowed, .exe rejected).
	uploadZip := func(filename string, raw []byte) int {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", filename)
		_, _ = fw.Write(raw)
		_ = mw.Close()
		return do(http.MethodPost, "/api/instances/ts-1/mods/upload", &body, mw.FormDataContentType()).Code
	}
	if code := uploadZip("bad.zip", makeTestZipBytes(t, map[string]string{"evil.exe": "x"})); code != http.StatusBadRequest {
		t.Fatalf("expected .exe rejection 400, got %d", code)
	}
	if code := uploadZip("plugin.zip", makeTestZipBytes(t, map[string]string{"MyPlugin/MyPlugin.dll": "dll-bytes"})); code != http.StatusCreated {
		t.Fatalf("valid .dll plugin upload failed: %d", code)
	}

	// 4. Start ts-1 -> PreStart generates config.json + syncs MyPlugin.dll -> logwatch marks running.
	if r := do(http.MethodPost, "/api/instances/ts-1/start", nil, ""); r.Code != http.StatusOK {
		t.Fatalf("start ts-1 failed: %d %s", r.Code, r.Body.String())
	}
	if _, err := os.Stat(filepath.Join(instDir, "server", "ServerPlugins", "MyPlugin.dll")); err != nil {
		t.Fatalf("plugin was not synced to ServerPlugins/: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		status, _, _ := st.GetInstanceStatus("ts-1")
		if status == "running" {
			ready = true
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !ready {
		evs, _ := st.ListEvents("ts-1", 20)
		t.Fatalf("ts-1 did not reach running via logwatch; events=%+v", evs)
	}

	// 5. Commands: say strips outer quotes via broadcast; time runs via rawcmd with leading slash.
	sayRes := do(http.MethodPost, "/api/instances/ts-1/commands/exec",
		bytes.NewBufferString(`{"command_id":"say","params":{"message":"欢迎开服"},"confirm":true}`), "application/json")
	if sayRes.Code != http.StatusOK || !strings.Contains(sayRes.Body.String(), "BROADCAST:欢迎开服") {
		t.Fatalf("say broadcast failed: %d %s", sayRes.Code, sayRes.Body.String())
	}
	timeRes := do(http.MethodPost, "/api/instances/ts-1/commands/exec",
		bytes.NewBufferString(`{"command_id":"time","params":{"time":"day"},"confirm":true}`), "application/json")
	if timeRes.Code != http.StatusOK || !strings.Contains(timeRes.Body.String(), "RAW:/time day") {
		t.Fatalf("time rawcmd failed: %d %s", timeRes.Code, timeRes.Body.String())
	}

	// 6. Items catalog refresh + Chinese search.
	if r := do(http.MethodPost, "/api/instances/ts-1/items/refresh", nil, ""); r.Code != http.StatusOK {
		t.Fatalf("items refresh failed: %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodGet, "/api/instances/ts-1/items?q=天顶剑", nil, ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"item_id":"4956"`) {
		t.Fatalf("items search failed: %d %s", r.Code, r.Body.String())
	}

	// 7. Players list + actions + optional inventory 501.
	plRes := do(http.MethodGet, "/api/instances/ts-1/players", nil, "")
	if plRes.Code != http.StatusOK || !strings.Contains(plRes.Body.String(), `"group":"vip"`) || !strings.Contains(plRes.Body.String(), `"inventory_available":false`) {
		t.Fatalf("players list mismatch: %d %s", plRes.Code, plRes.Body.String())
	}
	muteRes := do(http.MethodPost, "/api/instances/ts-1/players/action",
		bytes.NewBufferString(`{"action":"mute","player":"Hero","reason":"spam","confirm":true}`), "application/json")
	var muteOut map[string]string
	_ = json.Unmarshal(muteRes.Body.Bytes(), &muteOut)
	if muteRes.Code != http.StatusOK || muteOut["output"] != `RAW:/mute Hero "spam"` {
		t.Fatalf("mute action failed: %d %s", muteRes.Code, muteRes.Body.String())
	}
	if r := do(http.MethodPost, "/api/instances/ts-1/players/action",
		bytes.NewBufferString(`{"action":"whitelist","player":"Hero","confirm":true}`), "application/json"); r.Code != http.StatusBadRequest {
		t.Fatalf("expected unsupported whitelist 400, got %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodGet, "/api/instances/ts-1/players/Hero/inventory", nil, ""); r.Code != http.StatusNotImplemented {
		t.Fatalf("expected inventory 501 for tshock, got %d %s", r.Code, r.Body.String())
	}

	// 8. Hot snapshot triggers /v2/world/save and records manual_hot.
	snapRes := do(http.MethodPost, "/api/instances/ts-1/snapshots", nil, "")
	if snapRes.Code != http.StatusCreated || !strings.Contains(snapRes.Body.String(), `"trigger_reason":"manual_hot"`) {
		t.Fatalf("hot snapshot failed: %d %s", snapRes.Code, snapRes.Body.String())
	}

	// 9. Graceful stop via /v2/server/off.
	stopRes := do(http.MethodPost, "/api/instances/ts-1/stop", nil, "")
	if stopRes.Code != http.StatusOK || !strings.Contains(stopRes.Body.String(), `"forced":false`) {
		t.Fatalf("expected graceful stop without force kill: %d %s", stopRes.Code, stopRes.Body.String())
	}
}

func jsonNumberString(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
