package mods

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildTestTModBytes(name, version, tmlVer string) []byte {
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
	write7Bit(version)
	return buf.Bytes()
}

func TestParseAndSyncTModLifecycle(t *testing.T) {
	instDir := t.TempDir()
	raw := buildTestTModBytes("MagicStorage", "0.7.0.3", "2024.10.1.0")
	meta, err := ParseTmodReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ParseTmodReader failed: %v", err)
	}
	if meta.Name != "MagicStorage" || meta.Version != "0.7.0.3" || meta.TMLVersion != "2024.10.1.0" {
		t.Fatalf("unexpected tmod meta: %+v", meta)
	}

	tmpTMod := filepath.Join(t.TempDir(), "MagicStorage.tmod")
	if err := os.WriteFile(tmpTMod, raw, 0o640); err != nil {
		t.Fatal(err)
	}
	st, err := InstallTModFromWorkshop(instDir, tmpTMod, "2563309347", "Magic Storage")
	if err != nil {
		t.Fatalf("InstallTModFromWorkshop failed: %v", err)
	}
	if !st.HasTMod || st.WorkshopID != "2563309347" || st.Version != "0.7.0.3" {
		t.Fatalf("unexpected mod status: %+v", st)
	}
	if len(st.Warnings) != 0 {
		t.Fatalf("expected no 7dtd warnings on .tmod, got %+v", st.Warnings)
	}

	// Second upload of raw .tmod.
	calBytes := buildTestTModBytes("CalamityMod", "2.0.4.6", "2024.10.1.0")
	calSt, err := InstallTModUpload(instDir, "CalamityMod.tmod", bytes.NewReader(calBytes), DefaultLimits())
	if err != nil || calSt.Folder != "CalamityMod" {
		t.Fatalf("InstallTModUpload failed: st=%+v err=%v", calSt, err)
	}

	// Disable MagicStorage before sync; keep unmanaged ThirdParty.tmod untouched.
	if err := Toggle(instDir, "MagicStorage", false); err != nil {
		t.Fatal(err)
	}
	srvMods := filepath.Join(instDir, "saves", "Mods")
	_ = os.MkdirAll(srvMods, 0o750)
	_ = os.WriteFile(filepath.Join(srvMods, "MagicStorage.tmod"), []byte("old"), 0o640)
	_ = os.WriteFile(filepath.Join(srvMods, "Unmanaged.tmod"), buildTestTModBytes("Unmanaged", "1.0", "2024.10"), 0o640)
	_ = os.WriteFile(filepath.Join(srvMods, "enabled.json"), []byte(`["Unmanaged","MagicStorage"]`), 0o640)

	synced, removed, err := SyncTModsToServerDir(instDir, srvMods)
	if err != nil || synced != 1 || removed != 1 {
		t.Fatalf("SyncTModsToServerDir unexpected: synced=%d removed=%d err=%v", synced, removed, err)
	}
	if _, err := os.Stat(filepath.Join(srvMods, "CalamityMod.tmod")); err != nil {
		t.Fatalf("CalamityMod.tmod missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvMods, "MagicStorage.tmod")); !os.IsNotExist(err) {
		t.Fatalf("disabled MagicStorage.tmod should be removed")
	}
	enabledRaw, err := os.ReadFile(filepath.Join(srvMods, "enabled.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(enabledRaw), `"CalamityMod"`) || !strings.Contains(string(enabledRaw), `"Unmanaged"`) || strings.Contains(string(enabledRaw), `"MagicStorage"`) {
		t.Fatalf("unexpected enabled.json: %s", enabledRaw)
	}
}
