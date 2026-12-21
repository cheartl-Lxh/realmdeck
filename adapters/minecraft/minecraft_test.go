package minecraft

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/javaruntime"
)

func TestRequiredJavaMajor(t *testing.T) {
	if got := javaruntime.RequiredMajor("1.21.4"); got != 21 {
		t.Fatalf("expected 21 for 1.21.4, got %d", got)
	}
	if got := javaruntime.RequiredMajor("1.20.4"); got != 17 {
		t.Fatalf("expected 17 for 1.20.4, got %d", got)
	}
	if got := javaruntime.RequiredMajor("1.20.6"); got != 21 {
		t.Fatalf("expected 21 for 1.20.6, got %d", got)
	}
}

func TestPropertiesPreserveCommentsAndEULA(t *testing.T) {
	dir := t.TempDir()
	propPath := filepath.Join(dir, "server.properties")
	if err := os.WriteFile(propPath, []byte("# comment kept\nmotd=Old\nserver-port=25565\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	inst := &config.Instance{
		ID:          "mc-01",
		DisplayName: "Friends MC",
		Game:        "minecraft",
		GameName:    "myworld",
		ServerDir:   dir,
		Ports:       config.PortsConfig{GameTCP: 25566},
	}
	ad := NewAdapter()
	if err := ad.ApplySettings(inst, dir, dir, map[string]string{"eula_accepted": "false"}); err == nil {
		t.Fatalf("expected error when EULA not accepted")
	}
	if err := ad.ApplySettings(inst, dir, dir, map[string]string{
		"eula_accepted": "true",
		"ServerName":    "New MOTD",
		"MaxSlots":      "12",
		"difficulty":    "hard",
	}); err != nil {
		t.Fatalf("apply settings failed: %v", err)
	}
	if !ReadEULAAccepted(dir) {
		t.Fatalf("expected eula.txt true")
	}
	raw, _ := os.ReadFile(propPath)
	s := string(raw)
	if !strings.Contains(s, "# comment kept") || !strings.Contains(s, "motd=New MOTD") || !strings.Contains(s, "server-port=25566") || !strings.Contains(s, "max-players=12") {
		t.Fatalf("unexpected server.properties:\n%s", s)
	}
}

func TestParseListAndLogWatcher(t *testing.T) {
	players := ParseListOutput("[12:00:00 INFO]: There are 2 of a max of 20 players online: Steve, Alex")
	if len(players) != 2 || players[0].Name != "Steve" || players[1].Name != "Alex" {
		t.Fatalf("unexpected players: %+v", players)
	}
	srvDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(srvDir, "logs"), 0o750)
	_ = os.WriteFile(filepath.Join(srvDir, "logs", "latest.log"), []byte("[12:00:01 INFO]: Done (4.21s)! For help, type \"help\"\n"), 0o640)
	w := NewLogWatcher(srvDir)
	evs := w.Poll(time.Now())
	if len(evs) != 1 || evs[0].EventType != EventGameReady {
		t.Fatalf("expected game_ready event, got %+v", evs)
	}
}

func TestListFabricVersionsMock(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"version":"1.21.4","stable":true},{"version":"25w02a","stable":false},{"version":"1.20.4","stable":true}]`))
	}))
	defer ts.Close()
	ad := &Adapter{FabricMetaBase: ts.URL, HTTPClient: ts.Client()}
	vers, err := ad.ListVersions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(vers) != 3 || vers[1].ID != "1.21.4" || vers[2].ID != "1.20.4" {
		t.Fatalf("unexpected versions: %+v", vers)
	}
}

func makeTestJar(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for k, v := range entries {
		f, err := zw.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestClientModpackToServerConversion(t *testing.T) {
	packPath := filepath.Join(t.TempDir(), "client-pack.zip")
	f, err := os.Create(packPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	add := func(name string, data []byte) {
		w, e := zw.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		_, _ = w.Write(data)
	}
	add("overrides/mods/iris-1.7.jar", makeTestJar(t, map[string]string{
		"fabric.mod.json": `{"id":"iris","name":"Iris Shaders","version":"1.7.0","environment":"client"}`,
	}))
	add("overrides/mods/oculus-mc1.20.1.jar", makeTestJar(t, map[string]string{
		"META-INF/mods.toml": "modId=\"oculus\"\ndisplayName=\"Oculus\"\nversion=\"1.6.15\"\n",
	}))
	add("overrides/mods/create-0.5.jar", makeTestJar(t, map[string]string{
		"fabric.mod.json": `{"id":"create","name":"Create","version":"0.5.1","environment":"*"}`,
	}))
	add("overrides/config/create.toml", []byte("enabled=true\n"))
	add("overrides/shaderpacks/ultra.zip", []byte("should-skip"))
	add("overrides/options.txt", []byte("fov:90\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	srvDir := t.TempDir()
	rep, err := ImportModpackZip(packPath, srvDir, "client")
	if err != nil {
		t.Fatalf("import failed: %v", err)
	}
	if rep.TotalMods != 3 || rep.KeptMods != 1 || len(rep.RemovedClientOnly) != 2 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(srvDir, "mods", "create-0.5.jar")); err != nil {
		t.Fatalf("expected create kept in mods/: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvDir, "mods_client_removed", "iris-1.7.jar")); err != nil {
		t.Fatalf("expected iris moved to mods_client_removed/: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvDir, "shaderpacks")); !os.IsNotExist(err) {
		t.Fatalf("expected shaderpacks skipped in client mode")
	}
	if _, err := os.Stat(filepath.Join(srvDir, "options.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected options.txt skipped in client mode")
	}
	hints := AnalyzeCrashLines([]string{"java.lang.NoClassDefFoundError: net/minecraft/client/Minecraft"})
	if len(hints) == 0 {
		t.Fatalf("expected crash hint for client mod on server")
	}
}
