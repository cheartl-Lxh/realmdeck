package server

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/cheartl-Lxh/realmdeck/adapters/sevendtd"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
)

func TestMock7DTDHelper(t *testing.T) {
	if os.Getenv("RD_MOCK_7DTD") != "1" {
		return
	}
	port := os.Getenv("RD_MOCK_TELNET_PORT")
	logPath := os.Getenv("RD_MOCK_LOG_PATH")
	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		os.Exit(2)
	}
	defer func() { _ = ln.Close() }()

	if logPath != "" {
		_ = os.WriteFile(logPath, []byte(
			"INF createWorld() done\n"+
				"INF StartGame done\n"+
				"WRN Sector offset < 3 R=0/0 C=0/0 Off=0 Len=1 DataLen=100\n"+
				"[FELLTHROUGHWORLD] Player is under the world from (10.0, -1.0, 20.0)\n",
		), 0o640)
	}
	done := make(chan struct{})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				_, _ = conn.Write([]byte("*** Mock 7DTD Telnet ***\r\n"))
				sc := bufio.NewScanner(conn)
				for sc.Scan() {
					cmd := strings.TrimSpace(sc.Text())
					switch {
					case cmd == "saveworld":
						_, _ = conn.Write([]byte("World saved\r\n"))
					case cmd == "lpi":
						_, _ = conn.Write([]byte("0. id=171, Tester, pos=(1.0, 62.0, 2.0), health=100, deaths=0, zombies=3, level=4, ping=15\r\nTotal of 1 in the game\r\n"))
					case cmd == "shutdown":
						_, _ = conn.Write([]byte("Shutting down\r\n"))
						close(done)
						return
					default:
						_, _ = fmt.Fprintf(conn, "EXEC:%s\r\n", cmd)
					}
				}
			}(c)
		}
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
	}
	os.Exit(0)
}

func makeTestZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for k, v := range files {
		w, err := zw.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(v))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func makeValidRegionFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16384)
	copy(buf[:4], []byte{0x37, 0x72, 0x67, 0x01})
	buf[4096] = 3
	buf[4099] = 1
	copy(buf[3*4096+16:], []byte{'t', 't', 'c', 0x00})
	if err := os.WriteFile(path, buf, 0o640); err != nil {
		t.Fatal(err)
	}
}

func loginTestServer(t *testing.T, dataDir string, srv *Server) (http.Handler, func(method, target string, body io.Reader, contentType string) *httptest.ResponseRecorder) {
	t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte("strong-pass-123"), bcrypt.MinCost)
	if err := srv.Store.UpsertUser("admin", string(hash), "admin"); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"strong-pass-123"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	return h, func(method, target string, body io.Reader, contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, body)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		r := httptest.NewRecorder()
		h.ServeHTTP(r, req)
		return r
	}
}

func TestRuntimeLoopRunnerLogwatchTelnetAndScheduledSnapshot(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// Reserve a free loopback port for mock Telnet.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	telnetPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	var clockMu sync.Mutex
	fakeNow := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	srv := New(dataDir, "127.0.0.1:18080", "0.4.0-m1b", st, sevendtd.NewAdapter())
	srv.Probe = func(int) bool { return true }
	srv.MinFreeBytes = 1024
	srv.LogPollInterval = 40 * time.Millisecond
	srv.GuardInterval = 150 * time.Millisecond
	srv.SnapshotCheckInterval = 50 * time.Millisecond
	srv.SaveWaitDuration = 30 * time.Millisecond
	srv.StopTimeout = 3 * time.Second
	srv.Clock = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return fakeNow
	}
	srv.MemUsageFn = func(int) (int, error) { return 7000, nil } // above default 6144MB threshold
	srv.ResolveCommand = func(inst *config.Instance, instDir string) (string, []string, string, error) {
		t.Setenv("RD_MOCK_7DTD", "1")
		t.Setenv("RD_MOCK_TELNET_PORT", fmt.Sprintf("%d", inst.Ports.TelnetTCP))
		t.Setenv("RD_MOCK_LOG_PATH", filepath.Join(instDir, "server", "output_log_dedi.txt"))
		return os.Args[0], []string{"-test.run=TestMock7DTDHelper"}, instDir, nil
	}
	t.Cleanup(func() { srv.Shutdown(t.Context()) })

	_, do := loginTestServer(t, dataDir, srv)
	if r := do(http.MethodPost, "/api/instances", bytes.NewBufferString(`{"id":"iso-1","game":"7dtd","game_world":"TestW","game_name":"TestG"}`), "application/json"); r.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", r.Code, r.Body.String())
	}

	// Point instance telnet port to the reserved loopback port.
	yamlPath := filepath.Join(dataDir, "instances", "iso-1", config.InstanceFilename)
	inst, _ := config.LoadInstance(yamlPath)
	inst.Ports.TelnetTCP = telnetPort
	_, _ = config.SaveInstance(yamlPath, inst)
	_ = st.SyncInstanceIndex(inst)

	instDir := filepath.Join(dataDir, "instances", "iso-1")
	_ = os.MkdirAll(filepath.Join(instDir, "server"), 0o750)
	regionPath := filepath.Join(instDir, "saves", "TestW", "TestG", "Region", "r.0.0.7rg")
	makeValidRegionFile(t, regionPath)
	_ = os.WriteFile(filepath.Join(instDir, "saves", "TestW", "TestG", "main.ttw"), []byte("ttw-ok"), 0o640)

	if r := do(http.MethodPost, "/api/instances/iso-1/start", nil, ""); r.Code != http.StatusOK {
		t.Fatalf("start failed: %d %s", r.Code, r.Body.String())
	}

	// Wait for logwatch readiness + early snapshot + guard online-block event.
	deadline := time.Now().Add(5 * time.Second)
	sawReady, sawEarly, sawBlock := false, false, false
	for time.Now().Before(deadline) {
		evs, _ := st.ListEvents("iso-1", 50)
		for _, e := range evs {
			switch e.EventType {
			case "game_ready":
				sawReady = true
			case "early_warning_snapshot":
				sawEarly = true
			case "block_players_online":
				sawBlock = true
			}
		}
		if sawReady && sawEarly && sawBlock {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sawReady || !sawEarly || !sawBlock {
		evs, _ := st.ListEvents("iso-1", 50)
		t.Fatalf("runtime events incomplete: ready=%v early=%v block=%v events=%+v", sawReady, sawEarly, sawBlock, evs)
	}
	// FELLTHROUGHWORLD must NEVER delete the region file.
	if _, err := os.Stat(regionPath); err != nil {
		t.Fatalf("region file must not be deleted on FELLTHROUGHWORLD: %v", err)
	}

	// Advance fake clock by 6 hours -> scheduled_6h snapshot must fire.
	clockMu.Lock()
	fakeNow = fakeNow.Add(6 * time.Hour)
	clockMu.Unlock()

	deadline = time.Now().Add(5 * time.Second)
	sawSched := false
	for time.Now().Before(deadline) {
		evs, _ := st.ListEvents("iso-1", 50)
		for _, e := range evs {
			if e.EventType == "scheduled_snapshot" {
				sawSched = true
			}
		}
		if sawSched {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sawSched {
		evs, _ := st.ListEvents("iso-1", 50)
		t.Fatalf("expected scheduled_6h snapshot event after advancing clock by 6h; events=%+v", evs)
	}

	// Graceful stop via short-lived Telnet saveworld + shutdown.
	stopRec := do(http.MethodPost, "/api/instances/iso-1/stop", nil, "")
	if stopRec.Code != http.StatusOK || !strings.Contains(stopRec.Body.String(), `"forced":false`) {
		t.Fatalf("expected graceful stop without force kill: %d %s", stopRec.Code, stopRec.Body.String())
	}
}

func TestM1bCommandsModsItemsAndPlayersAPIs(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// Mock Telnet server for command execution & lpi player listing.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	telnetPort := ln.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				_, _ = conn.Write([]byte("OK\r\n"))
				sc := bufio.NewScanner(conn)
				if sc.Scan() {
					cmd := strings.TrimSpace(sc.Text())
					if cmd == "lpi" {
						_, _ = conn.Write([]byte("0. id=171, Alice, pos=(1,62,2), health=100, level=5, ping=12\r\nTotal of 1 in the game\r\n"))
					} else {
						_, _ = fmt.Fprintf(conn, "RAN:%s\r\n", cmd)
					}
				}
			}(c)
		}
	}()

	// Mock ServerKit HTTP endpoint.
	skSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"belt":[{"item_id":"modBlade","count":1}],"bag":[],"equipment":[]}`))
	}))
	defer skSrv.Close()

	srv := New(dataDir, "127.0.0.1:18080", "0.4.0-m1b", st, sevendtd.NewAdapter())
	srv.Probe = func(int) bool { return true }
	_, do := loginTestServer(t, dataDir, srv)

	if r := do(http.MethodPost, "/api/instances", bytes.NewBufferString(`{"id":"m1b-1","game":"7dtd"}`), "application/json"); r.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", r.Code, r.Body.String())
	}
	instDir := filepath.Join(dataDir, "instances", "m1b-1")
	yamlPath := filepath.Join(instDir, config.InstanceFilename)
	inst, _ := config.LoadInstance(yamlPath)
	inst.Ports.TelnetTCP = telnetPort
	inst.ServerKitURL = skSrv.URL
	_, _ = config.SaveInstance(yamlPath, inst)

	// 1. Commands (TC-06)
	if r := do(http.MethodPost, "/api/instances/m1b-1/commands/exec", bytes.NewBufferString(`{"command_id":"say","params":{"message":"hi"},"confirm":false}`), "application/json"); r.Code != http.StatusBadRequest {
		t.Fatalf("expected confirm gate 400, got %d", r.Code)
	}
	if r := do(http.MethodPost, "/api/instances/m1b-1/commands/exec", bytes.NewBufferString(`{"command_id":"say","params":{"message":"你好"},"confirm":true}`), "application/json"); r.Code != http.StatusOK {
		t.Fatalf("exec command failed: %d %s", r.Code, r.Body.String())
	}

	// 2. Mods upload security (TC-09) + toggle + manifest
	uploadZip := func(filename string, raw []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", filename)
		_, _ = fw.Write(raw)
		_ = mw.Close()
		return do(http.MethodPost, "/api/instances/m1b-1/mods/upload", &body, mw.FormDataContentType())
	}
	badZip := makeTestZipBytes(t, map[string]string{"../evil.xml": "<xml/>"})
	if r := uploadZip("evil.zip", badZip); r.Code != http.StatusBadRequest {
		t.Fatalf("expected traversal rejection 400, got %d %s", r.Code, r.Body.String())
	}
	goodZip := makeTestZipBytes(t, map[string]string{
		"DemoMod/ModInfo.xml": `<xml><Name value="DemoMod"/><Version value="1.0"/></xml>`,
		"DemoMod/Config/items.xml": `<configs><append xpath="/items"><item name="modBlade"><property name="CustomIcon" value="blade"/></item></append></configs>`,
		"DemoMod/Config/Localization.txt": "Key,english,schinese\nmodBlade,Mod Blade,模组光剑\n",
		"DemoMod/ItemIcons/blade.png": "png-bytes",
	})
	if r := uploadZip("demo.zip", goodZip); r.Code != http.StatusCreated {
		t.Fatalf("valid mod upload failed: %d %s", r.Code, r.Body.String())
	}
	// Seed ServerKit + Harmony so TC-07 inventory endpoint is active.
	_ = os.MkdirAll(filepath.Join(instDir, "mods", "ServerKit"), 0o750)
	_ = os.MkdirAll(filepath.Join(instDir, "mods", "0_TFP_Harmony"), 0o750)

	if r := do(http.MethodGet, "/api/instances/m1b-1/mods/manifest", nil, ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "DemoMod") {
		t.Fatalf("manifest failed: %d %s", r.Code, r.Body.String())
	}

	// 3. Items catalog refresh + Chinese search + loose PNG icon (TC-05)
	_ = os.MkdirAll(filepath.Join(instDir, "server", "Data", "Config"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "server", "Data", "Config", "items.xml"), []byte(`<items><item name="wood"/></items>`), 0o640)
	if r := do(http.MethodPost, "/api/instances/m1b-1/items/refresh", nil, ""); r.Code != http.StatusOK {
		t.Fatalf("items refresh failed: %d %s", r.Code, r.Body.String())
	}
	searchRes := do(http.MethodGet, "/api/instances/m1b-1/items?q=光剑", nil, "")
	if searchRes.Code != http.StatusOK || !strings.Contains(searchRes.Body.String(), "modBlade") {
		t.Fatalf("items Chinese search failed: %d %s", searchRes.Code, searchRes.Body.String())
	}
	metaRes := do(http.MethodGet, "/api/instances/m1b-1/items?meta=1&source=DemoMod", nil, "")
	if metaRes.Code != http.StatusOK || !strings.Contains(metaRes.Body.String(), `"sources"`) || !strings.Contains(metaRes.Body.String(), "modBlade") {
		t.Fatalf("items meta/source search failed: %d %s", metaRes.Code, metaRes.Body.String())
	}
	iconRes := do(http.MethodGet, "/api/instances/m1b-1/items/icon/blade.png", nil, "")
	if iconRes.Code != http.StatusOK || iconRes.Body.String() != "png-bytes" {
		t.Fatalf("icon fetch failed: %d %q", iconRes.Code, iconRes.Body.String())
	}

	// 4. Toggle mod disables it to mods_disabled/
	if r := do(http.MethodPost, "/api/instances/m1b-1/mods/DemoMod/toggle", bytes.NewBufferString(`{"enabled":false}`), "application/json"); r.Code != http.StatusOK {
		t.Fatalf("toggle disable failed: %d %s", r.Code, r.Body.String())
	}
	if _, err := os.Stat(filepath.Join(instDir, "mods_disabled", "DemoMod")); err != nil {
		t.Fatalf("expected DemoMod in mods_disabled/: %v", err)
	}

	// 5. Players list, action, and ServerKit inventory (TC-07)
	pRes := do(http.MethodGet, "/api/instances/m1b-1/players", nil, "")
	var payload map[string]any
	_ = json.Unmarshal(pRes.Body.Bytes(), &payload)
	if pRes.Code != http.StatusOK || !strings.Contains(pRes.Body.String(), "Alice") || !strings.Contains(pRes.Body.String(), `"inventory_available":true`) {
		t.Fatalf("players list mismatch: %d %s", pRes.Code, pRes.Body.String())
	}
	if r := do(http.MethodPost, "/api/instances/m1b-1/players/action", bytes.NewBufferString(`{"action":"kick","player":"171","reason":"test","confirm":true}`), "application/json"); r.Code != http.StatusOK {
		t.Fatalf("kick failed: %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodPost, "/api/instances/m1b-1/players/action", bytes.NewBufferString(`{"action":"give_item","player":"171","item":"modBlade","count":"2","quality":"6","confirm":true}`), "application/json"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"give 171 modBlade 2 6"`) {
		t.Fatalf("give_item with quality failed: %d %s", r.Code, r.Body.String())
	}
	invRes := do(http.MethodGet, "/api/instances/m1b-1/players/171/inventory", nil, "")
	if invRes.Code != http.StatusOK || !strings.Contains(invRes.Body.String(), "modBlade") {
		t.Fatalf("inventory failed: %d %s", invRes.Code, invRes.Body.String())
	}
	skSetupRes := do(http.MethodPost, "/api/instances/m1b-1/players/serverkit", bytes.NewBufferString(`{"install":false,"serverkit_url":"`+skSrv.URL+`"}`), "application/json")
	if skSetupRes.Code != http.StatusOK || !strings.Contains(skSetupRes.Body.String(), `"inventory_available":true`) {
		t.Fatalf("serverkit setup endpoint failed: %d %s", skSetupRes.Code, skSetupRes.Body.String())
	}
}
