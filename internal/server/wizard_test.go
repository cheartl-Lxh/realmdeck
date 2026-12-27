package server

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cheartl-Lxh/realmdeck/adapters/minecraft"
	"github.com/cheartl-Lxh/realmdeck/adapters/sevendtd"
	"github.com/cheartl-Lxh/realmdeck/adapters/tshock"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
)

func makeTShockReleaseZip(t *testing.T, nestedTar bool) []byte {
	t.Helper()
	binName := "TShock.Server"
	if runtime.GOOS == "windows" {
		binName = "TShock.Server.exe"
	}
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	if nestedTar {
		var tarBuf bytes.Buffer
		tw := tar.NewWriter(&tarBuf)
		content := []byte("mock-tshock")
		_ = tw.WriteHeader(&tar.Header{Name: binName, Mode: 0o750, Size: int64(len(content)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(content)
		_ = tw.Close()
		w, _ := zw.Create("TShock-linux.tar")
		_, _ = w.Write(tarBuf.Bytes())
	} else {
		w, _ := zw.Create(binName)
		_, _ = w.Write([]byte("mock-tshock"))
	}
	_ = zw.Close()
	return zipBuf.Bytes()
}

func TestWizardInstallAndSettingsEndToEnd(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	zipBytes := makeTShockReleaseZip(t, true)
	osToken, archToken := runtime.GOOS, runtime.GOARCH
	if osToken == "windows" {
		osToken = "win"
	}
	if archToken == "amd64" {
		archToken = "x64"
	}
	assetName := "TShock-6.2.1-for-Terraria-1.4.5.8-" + osToken + "-" + archToken + "-Release.zip"

	var ghSrv *httptest.Server
	ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download" {
			_, _ = w.Write(zipBytes)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"tag_name": "v6.2.1",
			"name":     "v6.2.1",
			"assets": []map[string]any{{
				"name":                 assetName,
				"browser_download_url": ghSrv.URL + "/download",
			}},
		}})
	}))
	defer ghSrv.Close()

	tsAdapter := &tshock.Adapter{ReleasesAPIURL: ghSrv.URL + "/releases", HTTPClient: ghSrv.Client()}
	srv := New(dataDir, "127.0.0.1:18080", "0.5.0-m2", st, sevendtd.NewAdapter(), tsAdapter)
	srv.Probe = func(int) bool { return true }
	srv.MinFreeBytes = 1024
	_, do := loginTestServer(t, dataDir, srv)

	// 1. Create instance -> not installed initially.
	if r := do(http.MethodPost, "/api/instances", bytes.NewBufferString(`{"id":"wiz-ts","game":"tshock"}`), "application/json"); r.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodGet, "/api/adapters/tshock/versions", nil, ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "v6.2.1") {
		t.Fatalf("versions mismatch: %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodGet, "/api/instances/wiz-ts/install", nil, ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"installed":false`) {
		t.Fatalf("expected installed=false initially: %d %s", r.Code, r.Body.String())
	}

	// 2. Start auto install -> background job unpacks nested tar & prepares config.json.
	if r := do(http.MethodPost, "/api/instances/wiz-ts/install",
		bytes.NewBufferString(`{"source":"auto","version":"v6.2.1","steam_pass":"should-never-log"}`), "application/json"); r.Code != http.StatusAccepted {
		t.Fatalf("start install failed: %d %s", r.Code, r.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		r := do(http.MethodGet, "/api/instances/wiz-ts/install", nil, "")
		if strings.Contains(r.Body.String(), `"installed":true`) && strings.Contains(r.Body.String(), `"status":"succeeded"`) {
			ready = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("install job did not succeed: %s", do(http.MethodGet, "/api/instances/wiz-ts/install", nil, "").Body.String())
	}

	// Credentials must never appear in audit or event logs.
	audits, _ := st.ListAudit(20)
	for _, a := range audits {
		if strings.Contains(a.ParamsSummary, "should-never-log") {
			t.Fatalf("credential leaked into audit log: %+v", a)
		}
	}

	// 3. Initial world & server settings save without 409; secret stays redacted on GET.
	if r := do(http.MethodPut, "/api/instances/wiz-ts/settings",
		bytes.NewBufferString(`{"values":{"game_name":"WizWorld","ServerName":"Friends TS","ServerPassword":"pw123","MaxSlots":"10","memory_threshold_mb":"2048"}}`),
		"application/json"); r.Code != http.StatusOK {
		t.Fatalf("initial settings save failed: %d %s", r.Code, r.Body.String())
	}
	getSet := do(http.MethodGet, "/api/instances/wiz-ts/settings", nil, "")
	if getSet.Code != http.StatusOK || strings.Contains(getSet.Body.String(), "pw123") || !strings.Contains(getSet.Body.String(), "Friends TS") {
		t.Fatalf("settings GET mismatch or secret leaked: %d %s", getSet.Code, getSet.Body.String())
	}

	// Changing game_name afterwards without confirm_world_change must return 409.
	if r := do(http.MethodPut, "/api/instances/wiz-ts/settings",
		bytes.NewBufferString(`{"values":{"game_name":"OtherWorld"}}`), "application/json"); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 on unconfirmed world change, got %d %s", r.Code, r.Body.String())
	}
	inst, _ := config.LoadInstance(filepath.Join(dataDir, "instances", "wiz-ts", config.InstanceFilename))
	if inst.Version != "v6.2.1" || inst.GameName != "WizWorld" || inst.Guard.MemoryThresholdMB != 2048 {
		t.Fatalf("persisted instance mismatch: %+v", inst)
	}
}

func TestWizardLinkExistingDirAndCustomSavePath(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	srv := New(dataDir, "127.0.0.1:18080", "0.5.0-m2", st, sevendtd.NewAdapter(), tshock.NewAdapter())
	srv.Probe = func(int) bool { return true }
	srv.MinFreeBytes = 1024
	_, do := loginTestServer(t, dataDir, srv)

	if r := do(http.MethodPost, "/api/instances", bytes.NewBufferString(`{"id":"link-7d","game":"7dtd"}`), "application/json"); r.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", r.Code, r.Body.String())
	}

	// Prepare an external local 7dtd directory and link it without copying.
	extServer := t.TempDir()
	binName := "7DaysToDieServer.x86_64"
	if runtime.GOOS == "windows" {
		binName = "7DaysToDieServer.exe"
	}
	_ = os.WriteFile(filepath.Join(extServer, binName), []byte("external-exe"), 0o750)
	_ = os.WriteFile(filepath.Join(extServer, "serverconfig.xml"), []byte("<ServerSettings>\n</ServerSettings>\n"), 0o640)
	_ = os.MkdirAll(filepath.Join(extServer, "Data", "Worlds", "Pregen08k1"), 0o750)

	body, _ := json.Marshal(map[string]string{
		"source":    "link",
		"local_dir": extServer,
	})
	if r := do(http.MethodPost, "/api/instances/link-7d/install", bytes.NewReader(body), "application/json"); r.Code != http.StatusAccepted {
		t.Fatalf("link install failed: %d %s", r.Code, r.Body.String())
	}

	deadline := time.Now().Add(5 * time.Second)
	linked := false
	for time.Now().Before(deadline) {
		r := do(http.MethodGet, "/api/instances/link-7d/install", nil, "")
		if strings.Contains(r.Body.String(), `"installed":true`) && strings.Contains(r.Body.String(), `"status":"succeeded"`) {
			linked = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !linked {
		t.Fatalf("link install did not finish: %s", do(http.MethodGet, "/api/instances/link-7d/install", nil, "").Body.String())
	}

	// Customize save_dir to an external directory and verify snapshot uses it.
	extSave := t.TempDir()
	_ = os.WriteFile(filepath.Join(extSave, "main.ttw"), []byte("ext-save"), 0o640)
	setBody, _ := json.Marshal(map[string]any{
		"values": map[string]string{
			"game_world": "Navezgane",
			"game_name":  "LinkedWorld",
			"save_dir":   extSave,
			"ServerName": "Linked 7DTD",
		},
	})
	if r := do(http.MethodPut, "/api/instances/link-7d/settings", bytes.NewReader(setBody), "application/json"); r.Code != http.StatusOK {
		t.Fatalf("update settings with custom save_dir failed: %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodPost, "/api/instances/link-7d/snapshots", nil, ""); r.Code != http.StatusCreated {
		t.Fatalf("snapshot on custom save_dir failed: %d %s", r.Code, r.Body.String())
	}
	inst, _ := config.LoadInstance(filepath.Join(dataDir, "instances", "link-7d", config.InstanceFilename))
	if inst.ServerDir != filepath.Clean(extServer) || inst.SaveDir != filepath.Clean(extSave) {
		t.Fatalf("custom dirs not persisted: %+v", inst)
	}
	// Ensure external serverconfig.xml was updated directly (zero copy).
	xmlRaw, _ := os.ReadFile(filepath.Join(extServer, "serverconfig.xml"))
	if !strings.Contains(string(xmlRaw), `Linked 7DTD`) {
		t.Fatalf("expected external serverconfig.xml updated, got:\n%s", string(xmlRaw))
	}
	getSet := do(http.MethodGet, "/api/instances/link-7d/settings", nil, "")
	if getSet.Code != http.StatusOK || !strings.Contains(getSet.Body.String(), "Pregen08k1") || !strings.Contains(getSet.Body.String(), "RWG") {
		t.Fatalf("expected scanned worlds in settings response: %d %s", getSet.Code, getSet.Body.String())
	}
}

func TestDeleteInstanceAndDefaultVersion(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	srv := New(dataDir, "127.0.0.1:18080", "0.5.0-m2", st, sevendtd.NewAdapter(), tshock.NewAdapter())
	srv.Probe = func(int) bool { return true }
	srv.MinFreeBytes = 1024
	_, do := loginTestServer(t, dataDir, srv)

	// Default version for TShock must be "latest" (from Setup.Versions[0]), not "public".
	r := do(http.MethodPost, "/api/instances", bytes.NewBufferString(`{"id":"del-ts","game":"tshock"}`), "application/json")
	if r.Code != http.StatusCreated || !strings.Contains(r.Body.String(), `"version":"latest"`) {
		t.Fatalf("expected tshock default version=latest, got %d %s", r.Code, r.Body.String())
	}

	// Missing ?confirm=true must return 400.
	if r := do(http.MethodDelete, "/api/instances/del-ts", nil, ""); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without confirm=true, got %d %s", r.Code, r.Body.String())
	}

	// Running instance must return 409.
	if err := st.SetInstanceRuntime("del-ts", "running", 12345); err != nil {
		t.Fatal(err)
	}
	if r := do(http.MethodDelete, "/api/instances/del-ts?confirm=true", nil, ""); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 on running instance delete, got %d %s", r.Code, r.Body.String())
	}

	// Stopped incomplete instance deletes cleanly and never touches an external linked directory.
	extDir := t.TempDir()
	marker := filepath.Join(extDir, "keep.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.SetInstanceRuntime("del-ts", "stopped", 0); err != nil {
		t.Fatal(err)
	}
	if r := do(http.MethodDelete, "/api/instances/del-ts?confirm=true", nil, ""); r.Code != http.StatusOK {
		t.Fatalf("delete failed: %d %s", r.Code, r.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dataDir, "instances", "del-ts")); !os.IsNotExist(err) {
		t.Fatalf("expected instance dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected external dir untouched, err=%v", err)
	}
	if list, _ := st.ListInstances(); len(list) != 0 {
		t.Fatalf("expected instance removed from DB, got %+v", list)
	}
}

func TestMinecraftModpackLocalPathAndStreamingUpload(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	srv := New(dataDir, "127.0.0.1:18080", "0.6.0-m3", st, minecraft.NewAdapter())
	srv.Probe = func(int) bool { return true }
	srv.MinFreeBytes = 1024
	_, do := loginTestServer(t, dataDir, srv)

	// 1. Adapter advertises supports_modpack_import=true.
	if ads := do(http.MethodGet, "/api/adapters", nil, ""); ads.Code != http.StatusOK || !strings.Contains(ads.Body.String(), `"supports_modpack_import":true`) {
		t.Fatalf("expected supports_modpack_import=true in adapters: %d %s", ads.Code, ads.Body.String())
	}

	// 2. Create minecraft instance with default version=latest.
	if cr := do(http.MethodPost, "/api/instances", bytes.NewBufferString(`{"id":"mc-pack","game":"minecraft"}`), "application/json"); cr.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", cr.Code, cr.Body.String())
	}

	// Build a minimal server pack zip mimicking Fabric cobblemon pack.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	addEntry := func(name, content string) {
		w, e := zw.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		_, _ = w.Write([]byte(content))
	}
	addEntry("fabric-server-mc.1.21.1-loader.0.19.1-launcher.1.1.2.jar", "fake-jar")
	addEntry("user_jvm_args.txt", "-Xms2G\n-Xmx6G\n")
	addEntry("eula.txt", "eula=true\n")
	_ = zw.Close()

	packPath := filepath.Join(t.TempDir(), "server-pack.zip")
	if err := os.WriteFile(packPath, zipBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	customDir := filepath.Join(t.TempDir(), "auto-created-mc")

	// 3. Import via local_path JSON mode (zero browser upload).
	body, _ := json.Marshal(map[string]string{
		"local_path": packPath,
		"mode":       "server",
		"server_dir": customDir,
	})
	imp := do(http.MethodPost, "/api/instances/mc-pack/minecraft/modpack", bytes.NewReader(body), "application/json")
	if imp.Code != http.StatusOK {
		t.Fatalf("local_path import failed: %d %s", imp.Code, imp.Body.String())
	}
	if !strings.Contains(imp.Body.String(), `"mc_version_detected":"1.21.1"`) || !strings.Contains(imp.Body.String(), `"recommended_memory_mb":6144`) {
		t.Fatalf("unexpected import report: %s", imp.Body.String())
	}

	// Verify instance.yaml synced version=1.21.1, memory=6144, server_dir=customDir, and installed=true.
	instRes := do(http.MethodGet, "/api/instances/mc-pack/install", nil, "")
	if instRes.Code != http.StatusOK || !strings.Contains(instRes.Body.String(), `"installed":true`) {
		t.Fatalf("expected installed=true after modpack import: %d %s", instRes.Code, instRes.Body.String())
	}
	infoRes := do(http.MethodGet, "/api/instances/mc-pack", nil, "")
	if !strings.Contains(infoRes.Body.String(), `"version":"1.21.1"`) || !strings.Contains(infoRes.Body.String(), `"MemoryThresholdMB":8192`) {
		t.Fatalf("expected synced version & memory headroom (8192 for 6144 heap) in instance info: %s", infoRes.Body.String())
	}

	// 4. Import via streaming multipart upload.
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("mode", "server")
	fw, _ := mw.CreateFormFile("file", "server-pack.zip")
	_, _ = fw.Write(zipBuf.Bytes())
	_ = mw.Close()
	upRes := do(http.MethodPost, "/api/instances/mc-pack/minecraft/modpack", &mpBuf, mw.FormDataContentType())
	if upRes.Code != http.StatusOK {
		t.Fatalf("streaming upload import failed: %d %s", upRes.Code, upRes.Body.String())
	}
}
