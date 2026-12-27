package minecraft

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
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
	if len(evs) != 1 || evs[0].EventType != EventGameReady || !evs[0].GameReady {
		t.Fatalf("expected game_ready event with GameReady=true, got %+v", evs)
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

func TestMrpackRemoteDownloadAndValidation(t *testing.T) {
	serverJar := makeTestJar(t, map[string]string{
		"fabric.mod.json": `{"id":"fabric-api","name":"Fabric API","version":"0.100.0","environment":"*"}`,
	})
	badJar := makeTestJar(t, map[string]string{
		"fabric.mod.json": `{"id":"badmod","name":"Bad Hash Mod","version":"1.0.0","environment":"*"}`,
	})
	sum := sha512.Sum512(serverJar)
	goodHash := hex.EncodeToString(sum[:])

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fabric-api.jar":
			_, _ = w.Write(serverJar)
		case "/bad.jar":
			_, _ = w.Write(badJar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	idx := mrpackIndex{
		Name:         "Test MRPack",
		Dependencies: map[string]string{"minecraft": "1.21.1", "fabric-loader": "0.16.0"},
		Files: []mrpackFile{
			{
				Path:      "mods/fabric-api.jar",
				Hashes:    map[string]string{"sha512": goodHash},
				Downloads: []string{ts.URL + "/fabric-api.jar"},
				Env:       mrpackEnv{Client: "required", Server: "required"},
			},
			{
				Path:      "mods/client-shader.jar",
				Downloads: []string{ts.URL + "/should-not-download.jar"},
				Env:       mrpackEnv{Client: "required", Server: "unsupported"},
			},
			{
				Path:      "../evil.jar",
				Downloads: []string{ts.URL + "/fabric-api.jar"},
				Env:       mrpackEnv{Client: "required", Server: "required"},
			},
			{
				Path:      "mods/bad-hash.jar",
				Hashes:    map[string]string{"sha512": strings.Repeat("0", 128)},
				Downloads: []string{ts.URL + "/bad.jar"},
				Env:       mrpackEnv{Client: "required", Server: "required"},
			},
		},
	}
	idxRaw, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}

	packPath := filepath.Join(t.TempDir(), "test.mrpack")
	f, err := os.Create(packPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("modrinth.index.json")
	_, _ = w.Write(idxRaw)
	w2, _ := zw.Create("overrides/config/example.cfg")
	_, _ = w2.Write([]byte("ok=true\n"))
	_ = zw.Close()
	_ = f.Close()

	srvDir := t.TempDir()
	rep, err := ImportModpackZipWithContext(context.Background(), packPath, srvDir, "client", ts.Client())
	if err != nil {
		t.Fatalf("mrpack import failed: %v", err)
	}
	if rep.Format != "mrpack" || rep.MCVersionDetected != "1.21.1" || rep.LoaderDetected != "fabric" {
		t.Fatalf("unexpected mrpack metadata: %+v", rep)
	}
	if rep.RemoteDownloaded != 1 || rep.RemoteFailed != 2 || len(rep.RemovedClientOnly) != 1 {
		t.Fatalf("unexpected remote stats: %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(srvDir, "mods", "fabric-api.jar")); err != nil {
		t.Fatalf("expected fabric-api.jar downloaded: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvDir, "mods", "bad-hash.jar")); !os.IsNotExist(err) {
		t.Fatalf("bad-hash.jar must not be written")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(srvDir), "evil.jar")); !os.IsNotExist(err) {
		t.Fatalf("path traversal file must not be written")
	}
}

func TestServerModpackAutoDetectionAndSameVolumeMove(t *testing.T) {
	packPath := filepath.Join(t.TempDir(), "cobblemon-server.zip")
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
	add("fabric-server-mc.1.21.1-loader.0.19.1-launcher.1.1.2.jar", []byte("PK-fake-jar"))
	add("user_jvm_args.txt", []byte("# commented\n# -Xmx12G\n-Xms2G\n-Xmx6G\n"))
	add("eula.txt", []byte("eula=true\n"))
	add("mods/iris-1.7.jar", makeTestJar(t, map[string]string{
		"fabric.mod.json": `{"id":"iris","name":"Iris","version":"1.7.0","environment":"client"}`,
	}))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	srvDir := filepath.Join(t.TempDir(), "nested", "mc-srv")
	rep, err := ImportModpackZip(packPath, srvDir, "server")
	if err != nil {
		t.Fatalf("server modpack import failed: %v", err)
	}
	if rep.MCVersionDetected != "1.21.1" || rep.LoaderDetected != "fabric" || rep.RecommendedMemoryMB != 6144 {
		t.Fatalf("unexpected detection metadata: %+v", rep)
	}
	if rep.KeptMods != 1 || len(rep.RemovedClientOnly) != 0 {
		t.Fatalf("server mode must keep all mods intact: %+v", rep)
	}
	if !ReadEULAAccepted(srvDir) {
		t.Fatalf("expected eula.txt preserved as true")
	}
	inst := &config.Instance{ID: "mc-test", ServerDir: srvDir}
	if st := NewAdapter().CheckInstalled(inst, srvDir); !st.Installed {
		t.Fatalf("expected CheckInstalled=true after server pack import, got %+v", st)
	}
}
