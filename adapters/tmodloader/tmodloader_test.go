package tmodloader

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func buildTestTMod(name, ver, tmlVer string) []byte {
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

func makeZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for k, v := range entries {
		w, err := zw.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(v))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestConfigResolveAndPreStart(t *testing.T) {
	instDir := t.TempDir()
	saveRoot := filepath.Join(instDir, "saves")
	srvDir := filepath.Join(instDir, "server")
	_ = os.MkdirAll(filepath.Join(srvDir, "dotnet"), 0o750)
	if runtime.GOOS == "windows" {
		_ = os.WriteFile(filepath.Join(srvDir, "dotnet", "dotnet.exe"), []byte("MZ"), 0o750)
	} else {
		_ = os.WriteFile(filepath.Join(srvDir, "dotnet", "dotnet"), []byte("#!/bin/sh\n"), 0o750)
	}
	_ = os.WriteFile(filepath.Join(srvDir, "tModLoader.dll"), []byte("dll"), 0o640)

	inst := &config.Instance{
		ID:          "tml-1",
		DisplayName: "Calamity Co-op",
		Game:        "tmodloader",
		Version:     "latest",
		ServerDir:   "server",
		SaveDir:     "saves",
		GameName:    "CalamityWorld",
		Ports:       config.PortsConfig{GameTCP: 7779},
	}

	ad := NewAdapter()
	if st := ad.CheckInstalled(inst, instDir); !st.Installed {
		t.Fatalf("expected installed=true, got %+v", st)
	}
	bin, args, workDir, err := ad.ResolveCommand(inst, instDir)
	if err != nil {
		t.Fatal(err)
	}
	if workDir != srvDir || !strings.Contains(filepath.Base(bin), "dotnet") || !strings.Contains(strings.Join(args, " "), "-tmlsavedirectory") {
		t.Fatalf("unexpected ResolveCommand: bin=%s args=%v workDir=%s", bin, args, workDir)
	}

	// Seed enabled .tmod in <instDir>/mods/ and disabled in mods_disabled/.
	_ = os.MkdirAll(filepath.Join(instDir, "mods", "CalamityMod"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "mods", "CalamityMod", "CalamityMod.tmod"), buildTestTMod("CalamityMod", "2.0.4", "2024.10"), 0o640)

	evs, err := ad.PreStart(inst, adapter.InstanceDirs{InstDir: instDir, SaveRoot: saveRoot}, time.Now())
	if err != nil || len(evs) != 1 || evs[0].EventType != "mods_synced" {
		t.Fatalf("PreStart unexpected: evs=%+v err=%v", evs, err)
	}
	if _, err := os.Stat(filepath.Join(saveRoot, "Mods", "CalamityMod.tmod")); err != nil {
		t.Fatalf("CalamityMod.tmod not synced to saveRoot/Mods: %v", err)
	}
	cfgRaw, err := os.ReadFile(filepath.Join(srvDir, "serverconfig.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfgRaw), "port=7779") || !strings.Contains(string(cfgRaw), "worldname=CalamityWorld") {
		t.Fatalf("unexpected serverconfig.txt: %s", cfgRaw)
	}
}

func TestInstallReleaseFromMockGitHub(t *testing.T) {
	relZip := makeZip(t, map[string]string{
		"tModLoader.dll":           "dll",
		"start-tModLoaderServer.bat": "@echo off\n",
		"start-tModLoaderServer.sh":  "#!/usr/bin/env bash\n",
		"serverconfig.txt":         "# example\nport=7777\n",
	})
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"tag_name":   "v2024.10.3.1",
				"name":       "Stable v2024.10.3.1",
				"prerelease": false,
				"assets": []map[string]string{{
					"name":                 "tModLoader.zip",
					"browser_download_url": srv.URL + "/download/tModLoader.zip",
				}},
			}})
		case "/download/tModLoader.zip":
			_, _ = w.Write(relZip)
		}
	}))
	defer srv.Close()

	ad := NewAdapter()
	ad.ReleasesAPIURL = srv.URL + "/releases"
	ad.HTTPClient = srv.Client()

	vers, err := ad.ListVersions(context.Background())
	if err != nil || len(vers) != 2 || vers[1].ID != "v2024.10.3.1" {
		t.Fatalf("unexpected versions: %+v err=%v", vers, err)
	}

	instDir := t.TempDir()
	inst := &config.Instance{
		ID:        "tml-dl",
		Game:      "tmodloader",
		Version:   "latest",
		ServerDir: "server",
		SaveDir:   "saves",
		Ports:     config.PortsConfig{GameTCP: 7777},
	}
	if err := ad.InstallServer(context.Background(), inst, instDir, adapter.InstallOptions{Source: "auto", Version: "latest"}, func(int, string) {}); err != nil {
		t.Fatalf("InstallServer failed: %v", err)
	}
	if st := ad.CheckInstalled(inst, instDir); !st.Installed {
		t.Fatalf("expected installed after InstallServer, got %+v", st)
	}
}

func TestParsePlayingOutputStripsIPsAndActions(t *testing.T) {
	raw := "Alice (192.168.1.50:54321)\nBob (10.0.0.2:9000)\n2 players connected."
	list := ParsePlayingOutput(raw)
	if len(list) != 2 || list[0].Name != "Alice" || list[1].Name != "Bob" {
		t.Fatalf("unexpected player list: %+v", list)
	}
	for _, p := range list {
		if strings.Contains(p.ID+p.Name, "192.168") || strings.Contains(p.ID+p.Name, "10.0") {
			t.Fatalf("client IP leaked: %+v", p)
		}
	}
}
