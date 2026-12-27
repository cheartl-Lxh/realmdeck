package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheartl-Lxh/realmdeck/adapters/tmodloader"
	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
)

func buildMockTModPayload(name, ver, tmlVer string) []byte {
	var buf bytes.Buffer
	write7Bit := func(s string) {
		var lbuf [binary.MaxVarintLen32]byte
		n := binary.PutUvarint(lbuf[:], uint64(len(s)))
		buf.Write(lbuf[:n])
		buf.WriteString(s)
	}
	buf.WriteString("TMOD")
	write7Bit(tmlVer)
	buf.Write(make([]byte, 20+256+4))
	write7Bit(name)
	write7Bit(ver)
	return buf.Bytes()
}

func TestMockTModLoaderHelper(t *testing.T) {
	if os.Getenv("RD_MOCK_TML") != "1" {
		return
	}
	fmt.Println("Listening on port 7777")
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		cmd := strings.TrimSpace(sc.Text())
		switch cmd {
		case "playing":
			fmt.Println("Alice (192.168.1.25:51234)")
			fmt.Println("1 player connected.")
		case "save":
			fmt.Println("World saved.")
		case "exit":
			fmt.Println("World saved.")
			os.Exit(0)
		default:
			fmt.Println("CMD:" + cmd)
		}
	}
	os.Exit(0)
}

func TestTModLoaderWorkshopAndLifecycleEndToEnd(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	steamMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.URL.Path {
		case "/ISteamRemoteStorage/GetCollectionDetails/v1/":
			id := r.FormValue("publishedfileids[0]")
			if id == "999888777" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"response": map[string]any{
						"collectiondetails": []map[string]any{{
							"publishedfileid": "999888777",
							"result":          1,
							"children": []map[string]any{
								{"publishedfileid": "2824688072", "filetype": 0},
								{"publishedfileid": "2563309347", "filetype": 0},
							},
						}},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": map[string]any{
					"collectiondetails": []map[string]any{{"publishedfileid": id, "result": 9}},
				},
			})
		case "/ISteamRemoteStorage/GetPublishedFileDetails/v1/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": map[string]any{
					"publishedfiledetails": []map[string]any{
						{"publishedfileid": "999888777", "result": 1, "consumer_app_id": 1281930, "title": "Starter Collection"},
						{"publishedfileid": "2824688072", "result": 1, "consumer_app_id": 1281930, "title": "Calamity Mod", "file_size": "123456"},
						{"publishedfileid": "2563309347", "result": 1, "consumer_app_id": 1281930, "title": "Magic Storage", "file_size": "65432"},
					},
				},
			})
		}
	}))
	defer steamMock.Close()

	tml := tmodloader.NewAdapter()
	tml.SteamAPIBase = steamMock.URL
	tml.HTTPClient = steamMock.Client()
	tml.DownloadItemsFn = func(_ context.Context, dDir, appID string, ids []string, progress func(int, string)) (map[string]string, error) {
		out := make(map[string]string, len(ids))
		for _, id := range ids {
			itemDir := filepath.Join(dDir, "runtimes", "workshop-cache", "steamapps", "workshop", "content", appID, id, "2024.10")
			if err := os.MkdirAll(itemDir, 0o750); err != nil {
				return nil, err
			}
			modName := "WorkshopMod" + id
			if id == "2824688072" {
				modName = "CalamityMod"
			} else if id == "2563309347" {
				modName = "MagicStorage"
			}
			if err := os.WriteFile(filepath.Join(itemDir, modName+".tmod"), buildMockTModPayload(modName, "1.0.0", "2024.10"), 0o640); err != nil {
				return nil, err
			}
			out[id] = filepath.Dir(itemDir)
		}
		progress(85, "mock workshop download complete")
		return out, nil
	}

	srv := New(dataDir, "127.0.0.1:18080", "0.5.0-m2", st, tml)
	srv.Probe = func(int) bool { return true }
	srv.MinFreeBytes = 1024
	srv.LogPollInterval = 40 * time.Millisecond
	srv.GuardInterval = 500 * time.Millisecond
	srv.SnapshotCheckInterval = 500 * time.Millisecond
	srv.SaveWaitDuration = 20 * time.Millisecond
	srv.StopTimeout = 3 * time.Second
	srv.ResolveCommand = func(inst *config.Instance, instDir string) (string, []string, string, error) {
		t.Setenv("RD_MOCK_TML", "1")
		return os.Args[0], []string{"-test.run=TestMockTModLoaderHelper"}, instDir, nil
	}
	t.Cleanup(func() { srv.Shutdown(t.Context()) })

	_, do := loginTestServer(t, dataDir, srv)

	// 1. Create tmodloader instance & verify features advertise Workshop.
	adsRes := do(http.MethodGet, "/api/adapters", nil, "")
	if adsRes.Code != http.StatusOK || !strings.Contains(adsRes.Body.String(), `"mods_workshop":true`) {
		t.Fatalf("expected mods_workshop=true in adapters: %d %s", adsRes.Code, adsRes.Body.String())
	}
	cr := do(http.MethodPost, "/api/instances", bytes.NewBufferString(`{"id":"tml-1","game":"tmodloader","game_name":"CalWorld"}`), "application/json")
	if cr.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", cr.Code, cr.Body.String())
	}

	// 2. Upload standalone .tmod directly.
	var upBody bytes.Buffer
	mw := multipart.NewWriter(&upBody)
	fw, _ := mw.CreateFormFile("file", "RecipeBrowser.tmod")
	_, _ = fw.Write(buildMockTModPayload("RecipeBrowser", "0.10.5", "2024.10"))
	_ = mw.Close()
	if upRes := do(http.MethodPost, "/api/instances/tml-1/mods/upload", &upBody, mw.FormDataContentType()); upRes.Code != http.StatusCreated {
		t.Fatalf("direct .tmod upload failed: %d %s", upRes.Code, upRes.Body.String())
	}

	// 3. Resolve Workshop collection & run async Workshop download job.
	resCol := do(http.MethodPost, "/api/instances/tml-1/mods/workshop/resolve",
		bytes.NewBufferString(`{"query":"https://steamcommunity.com/sharedfiles/filedetails/?id=999888777"}`), "application/json")
	if resCol.Code != http.StatusOK || !strings.Contains(resCol.Body.String(), `"kind":"collection"`) || !strings.Contains(resCol.Body.String(), `"Magic Storage"`) {
		t.Fatalf("workshop resolve failed: %d %s", resCol.Code, resCol.Body.String())
	}
	var resolved adapter.WorkshopResolveResult
	if err := json.Unmarshal(resCol.Body.Bytes(), &resolved); err != nil {
		t.Fatal(err)
	}
	instPayload, _ := json.Marshal(map[string]any{"title": resolved.Title, "items": resolved.Items})
	wsStart := do(http.MethodPost, "/api/instances/tml-1/mods/workshop/install", bytes.NewReader(instPayload), "application/json")
	if wsStart.Code != http.StatusAccepted {
		t.Fatalf("workshop install start failed: %d %s", wsStart.Code, wsStart.Body.String())
	}
	wsDeadline := time.Now().Add(5 * time.Second)
	wsDone := false
	for time.Now().Before(wsDeadline) {
		stRes := do(http.MethodGet, "/api/instances/tml-1/mods/workshop/status", nil, "")
		if stRes.Code == http.StatusOK && strings.Contains(stRes.Body.String(), `"status":"succeeded"`) && strings.Contains(stRes.Body.String(), `"installing":false`) {
			wsDone = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !wsDone {
		t.Fatalf("workshop install job did not finish cleanly")
	}
	modsRes := do(http.MethodGet, "/api/instances/tml-1/mods", nil, "")
	if modsRes.Code != http.StatusOK || !strings.Contains(modsRes.Body.String(), `"workshop_id":"2824688072"`) || !strings.Contains(modsRes.Body.String(), `"MagicStorage"`) {
		t.Fatalf("expected CalamityMod + MagicStorage in /mods: %d %s", modsRes.Code, modsRes.Body.String())
	}

	// 4. Start tml-1 -> syncs CalamityMod.tmod + MagicStorage.tmod + RecipeBrowser.tmod + enabled.json -> running!
	instDir := filepath.Join(dataDir, "instances", "tml-1")
	_ = os.MkdirAll(filepath.Join(instDir, "saves"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "saves", "CalWorld.wld"), []byte("wld"), 0o640)
	if r := do(http.MethodPost, "/api/instances/tml-1/start", nil, ""); r.Code != http.StatusOK {
		t.Fatalf("start tml-1 failed: %d %s", r.Code, r.Body.String())
	}
	if _, err := os.Stat(filepath.Join(instDir, "saves", "Mods", "RecipeBrowser.tmod")); err != nil {
		t.Fatalf("RecipeBrowser.tmod was not synced: %v", err)
	}
	enBytes, err := os.ReadFile(filepath.Join(instDir, "saves", "Mods", "enabled.json"))
	if err != nil || !strings.Contains(string(enBytes), `"RecipeBrowser"`) {
		t.Fatalf("enabled.json missing RecipeBrowser: %q err=%v", enBytes, err)
	}

	deadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		status, _, _ := st.GetInstanceStatus("tml-1")
		if status == "running" {
			ready = true
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("tml-1 did not become running")
	}

	// 5. Console command + online player query strips IP.
	sayRes := do(http.MethodPost, "/api/instances/tml-1/commands/exec",
		bytes.NewBufferString(`{"command_id":"say","params":{"message":"欢迎"},"confirm":true}`), "application/json")
	if sayRes.Code != http.StatusOK || !strings.Contains(sayRes.Body.String(), "CMD:say 欢迎") {
		t.Fatalf("stdin command failed: %d %s", sayRes.Code, sayRes.Body.String())
	}
	// Raw quick console command requires confirm=true and single-line text.
	if r := do(http.MethodPost, "/api/instances/tml-1/commands/exec",
		bytes.NewBufferString(`{"raw":"status"}`), "application/json"); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without confirm=true on raw command: %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodPost, "/api/instances/tml-1/commands/exec",
		bytes.NewBufferString(`{"raw":"a\nb","confirm":true}`), "application/json"); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on multiline raw command: %d %s", r.Code, r.Body.String())
	}
	rawRes := do(http.MethodPost, "/api/instances/tml-1/commands/exec",
		bytes.NewBufferString(`{"raw":"status","confirm":true}`), "application/json")
	if rawRes.Code != http.StatusOK || !strings.Contains(rawRes.Body.String(), "CMD:status") {
		t.Fatalf("raw stdin command failed: %d %s", rawRes.Code, rawRes.Body.String())
	}
	plRes := do(http.MethodGet, "/api/instances/tml-1/players", nil, "")
	if plRes.Code != http.StatusOK || !strings.Contains(plRes.Body.String(), `"name":"Alice"`) || strings.Contains(plRes.Body.String(), "192.168") {
		t.Fatalf("players response mismatch or IP leak: %d %s", plRes.Code, plRes.Body.String())
	}

	// 6. Snapshot & graceful exit.
	snapRes := do(http.MethodPost, "/api/instances/tml-1/snapshots", nil, "")
	if snapRes.Code != http.StatusCreated {
		t.Fatalf("snapshot failed: %d %s", snapRes.Code, snapRes.Body.String())
	}
	stopRes := do(http.MethodPost, "/api/instances/tml-1/stop", nil, "")
	if stopRes.Code != http.StatusOK || !strings.Contains(stopRes.Body.String(), `"forced":false`) {
		t.Fatalf("expected clean exit via stdin: %d %s", stopRes.Code, stopRes.Body.String())
	}
}
