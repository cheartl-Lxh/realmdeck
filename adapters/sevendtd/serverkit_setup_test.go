package sevendtd

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func buildServerKitTestZip(t *testing.T, includeHarmony bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"SdtdServerKit/ModInfo.xml":           `<ModInfo><Name value="SdtdServerKit"/><Version value="10.53"/></ModInfo>`,
		"SdtdServerKit/SdtdServerKit.dll":     "dll-bytes",
		"SdtdServerKit/Config/appsettings.json": `{"WebUrl":"http://*:8888","UserName":"admin","Password":"123456"}`,
	}
	if includeHarmony {
		files["0_TFP_Harmony/ModInfo.xml"] = `<ModInfo><Name value="TFP_Harmony"/><Version value="1.0"/></ModInfo>`
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSetupInventoryPluginInstallsAndSyncsPort(t *testing.T) {
	zipBytes := buildServerKitTestZip(t, true)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode([]serverKitRelease{
				{
					TagName: "v10.53",
					Assets: []struct {
						Name               string `json:"name"`
						BrowserDownloadURL string `json:"browser_download_url"`
					}{
						{Name: "7DaysToDie-ServerKit.v10.53_patch_for_game_v2.1.zip", BrowserDownloadURL: srv.URL + "/patch.zip"},
						{Name: "7DaysToDie-ServerKit.v10.53.zip", BrowserDownloadURL: srv.URL + "/full.zip"},
					},
				},
			})
		case "/full.zip":
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	instDir := t.TempDir()
	// Pre-create server/Mods/0_TFP_Harmony so SetupInventoryPlugin skips duplicating Harmony.
	if err := os.MkdirAll(filepath.Join(instDir, "server", "Mods", "0_TFP_Harmony"), 0o750); err != nil {
		t.Fatal(err)
	}
	inst := &config.Instance{ID: "sk-1", Game: "7dtd", ServerDir: "server"}
	ad := &Adapter{ServerKitReleasesURL: srv.URL + "/releases", HTTPClient: srv.Client()}

	st, err := ad.SetupInventoryPlugin(context.Background(), inst, instDir, adapter.InventorySetupRequest{
		Install:       true,
		ServerKitURL:  "http://127.0.0.1:8895",
		ServerKitUser: "ops",
		ServerKitPass: "pass99",
	})
	if err != nil {
		t.Fatalf("SetupInventoryPlugin failed: %v", err)
	}
	if !st.ServerKitInstalled || !st.HarmonyInstalled || !st.InventoryAvailable || st.ServerKitURL != "http://127.0.0.1:8895" {
		t.Fatalf("unexpected inventory status: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(instDir, "mods", "0_TFP_Harmony")); !os.IsNotExist(err) {
		t.Fatalf("expected 0_TFP_Harmony not to be duplicated when server/Mods already provides it")
	}
	rawCfg, err := os.ReadFile(filepath.Join(instDir, "mods", "SdtdServerKit", "Config", "appsettings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawCfg), "http://*:8895") || !strings.Contains(string(rawCfg), `"ops"`) {
		t.Fatalf("expected appsettings WebUrl & UserName updated, got: %s", string(rawCfg))
	}
}
