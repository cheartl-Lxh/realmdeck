package sevendtd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func TestSteamCMDArgsAndServerConfigUpdate(t *testing.T) {
	args := SteamCMDInstallArgs(`D:\servers\7dtd`, "public")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "+login anonymous") || !strings.Contains(joined, "+app_info_update 1 +app_update 294420 validate +quit") {
		t.Fatalf("unexpected args: %v", args)
	}

	xmlPath := filepath.Join(t.TempDir(), "serverconfig.xml")
	orig := `<ServerSettings>
  <!-- keep this comment -->
  <property name="ServerPort" value="26900"/>
  <property name="TelnetEnabled" value="false"/>
  <property name="TelnetPort" value="8081"/>
  <!-- <property name="UserDataFolder" value="saves"/> -->
  <property name="GameWorld" value="Navezgane"/>
  <property name="GameName" value="OldGame"/>
</ServerSettings>
`
	_ = os.WriteFile(xmlPath, []byte(orig), 0o640)

	inst := &config.Instance{
		ID:        "7dtd-2",
		Game:      "7dtd",
		GameWorld: "Redeker City",
		GameName:  "MyRWG08",
		Ports:     config.PortsConfig{GameTCP: 26905, TelnetTCP: 8082},
	}
	if err := ApplyServerConfig(xmlPath, inst, "/var/lib/realmdeck/instances/7dtd-2/saves"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(xmlPath)
	s := string(got)
	for _, want := range []string{
		"keep this comment",
		`name="ServerPort" value="26905"`,
		`name="TelnetEnabled" value="true"`,
		`name="TelnetPort" value="8082"`,
		`name="UserDataFolder" value="/var/lib/realmdeck/instances/7dtd-2/saves"`,
		`name="GameWorld" value="Redeker City"`,
		`name="GameName" value="MyRWG08"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in updated xml:\n%s", want, s)
		}
	}
	if strings.Contains(s, `<!-- <property name="UserDataFolder"`) {
		t.Errorf("UserDataFolder stayed commented out:\n%s", s)
	}
}

func TestSevenDTDLocalImportAndSettingsRoundTrip(t *testing.T) {
	ad := NewAdapter()
	instDir := t.TempDir()
	localSrc := t.TempDir()
	binName := "7DaysToDieServer.x86_64"
	if runtime.GOOS == "windows" {
		binName = "7DaysToDieServer.exe"
	}
	_ = os.WriteFile(filepath.Join(localSrc, binName), []byte("exe"), 0o750)
	_ = os.WriteFile(filepath.Join(localSrc, "serverconfig.xml"), []byte("<ServerSettings>\n</ServerSettings>\n"), 0o640)

	inst := &config.Instance{
		ID: "7dtd-wiz", Game: "7dtd", DisplayName: "Wiz", ServerDir: "server", SaveDir: "saves",
		Ports: config.PortsConfig{GameTCP: 26900, TelnetTCP: 8081},
		Guard: config.GuardCfg{MemoryThresholdMB: 6144},
	}
	if st := ad.CheckInstalled(inst, instDir); st.Installed {
		t.Fatal("expected not installed initially")
	}
	if err := ad.InstallServer(context.Background(), inst, instDir, adapter.InstallOptions{Source: "local", LocalDir: localSrc}, func(int, string) {}); err != nil {
		t.Fatalf("local import failed: %v", err)
	}
	if st := ad.CheckInstalled(inst, instDir); !st.Installed {
		t.Fatalf("expected installed after local import: %+v", st)
	}
	inst.GameWorld = "Navezgane"
	inst.GameName = "WizSave"
	if err := ad.ApplySettings(inst, instDir, filepath.Join(instDir, "saves"), map[string]string{
		"ServerName":           "My 7DTD",
		"ServerDescription":    "Friends server",
		"ServerVisibility":     "1",
		"ServerPassword":       "secret123",
		"ServerMaxPlayerCount": "12",
		"GameDifficulty":       "3",
		"WorldGenSize":         "8192",
		"WorldGenSeed":         "Seed42",
		"LootAbundance":        "150",
		"DropOnDeath":          "4",
		"PlayerKillingMode":    "0",
	}); err != nil {
		t.Fatalf("ApplySettings failed: %v", err)
	}
	read, err := ad.ReadSettings(inst, instDir)
	if err != nil {
		t.Fatal(err)
	}
	if read["ServerName"] != "My 7DTD" || read["ServerMaxPlayerCount"] != "12" || read["GameDifficulty"] != "3" ||
		read["WorldGenSize"] != "8192" || read["WorldGenSeed"] != "Seed42" || read["LootAbundance"] != "150" ||
		read["DropOnDeath"] != "4" || read["PlayerKillingMode"] != "0" || read["ServerVisibility"] != "1" {
		t.Fatalf("unexpected ReadSettings: %+v", read)
	}

	// ListWorlds scans Data/Worlds, mod Worlds, GeneratedWorlds, and always offers RWG.
	_ = os.MkdirAll(filepath.Join(instDir, "server", "Data", "Worlds", "Navezgane"), 0o750)
	_ = os.MkdirAll(filepath.Join(instDir, "mods", "MapPack", "Worlds", "Redeker City"), 0o750)
	_ = os.MkdirAll(filepath.Join(instDir, "saves", "GeneratedWorlds", "MyGenWorld"), 0o750)
	worlds := ad.ListWorlds(inst, instDir)
	joined := ""
	for _, w := range worlds {
		joined += w.Value + "|" + w.Label + ";"
	}
	for _, want := range []string{"Navezgane", "Redeker City", "MyGenWorld", "RWG"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("ListWorlds missing %q in %s", want, joined)
		}
	}
}

func TestSevenDTDListVersionsFromSteamCMDAPIAndFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"data": {
				"294420": {
					"depots": {
						"branches": {
							"public": {"buildid": "27247313", "timeupdated": "1796839274"},
							"v3.4.0": {"buildid": "26310339", "description": "Version 3.4.0 Stable", "timeupdated": "1793638791"},
							"v3.5.0": {"buildid": "27247313", "description": "Version 3.5.0 Stable", "timeupdated": "1796838417"},
							"latest_experimental": {"buildid": "27247313", "description": "Unstable build", "timeupdated": "1796839274"},
							"secret_qa": {"buildid": "123", "pwdrequired": "1"}
						}
					}
				}
			}
		}`))
	}))
	defer srv.Close()

	ad := &Adapter{AppInfoAPIURL: srv.URL, HTTPClient: srv.Client()}
	vers, err := ad.ListVersions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(vers) != 4 {
		t.Fatalf("expected 4 public/non-password branches, got %d: %+v", len(vers), vers)
	}
	if vers[0].ID != "public" || vers[1].ID != "v3.5.0" || vers[2].ID != "v3.4.0" || vers[3].ID != "latest_experimental" {
		t.Fatalf("unexpected branch ordering: %+v", vers)
	}
	if !strings.Contains(vers[2].Label, "26310339") {
		t.Fatalf("expected build id in label: %+v", vers[2])
	}

	// Fallback returns built-in spec versions on unreachable server.
	fb := &Adapter{AppInfoAPIURL: "http://127.0.0.1:1"}
	versFB, err := fb.ListVersions(context.Background())
	if err != nil || len(versFB) < 5 {
		t.Fatalf("expected rich fallback versions, got len=%d err=%v", len(versFB), err)
	}
}
