package mods

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func buildZip(t *testing.T, entries map[string]string, symlinks ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	for _, sl := range symlinks {
		hdr := &zip.FileHeader{Name: sl, Method: zip.Store}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("/etc/passwd"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInstallZipSecurityAndLifecycle(t *testing.T) {
	instDir := t.TempDir()
	allowed := []string{".dll", ".xml", ".txt", ".png", ".json"}
	lim := DefaultLimits()

	// Reject path traversal.
	evilTraversal := buildZip(t, map[string]string{"../escape.xml": "<xml/>"})
	if _, err := InstallZip(instDir, "evil.zip", bytes.NewReader(evilTraversal), allowed, lim); err == nil {
		t.Fatal("expected path traversal rejection")
	}
	// Reject absolute path.
	evilAbs := buildZip(t, map[string]string{"/abs.xml": "<xml/>"})
	if _, err := InstallZip(instDir, "abs.zip", bytes.NewReader(evilAbs), allowed, lim); err == nil {
		t.Fatal("expected absolute path rejection")
	}
	// Reject disallowed extension.
	evilExt := buildZip(t, map[string]string{"BadMod/run.exe": "MZ"})
	if _, err := InstallZip(instDir, "badext.zip", bytes.NewReader(evilExt), allowed, lim); err == nil {
		t.Fatal("expected extension whitelist rejection")
	}
	// Reject symlink.
	evilSym := buildZip(t, map[string]string{"SymMod/ModInfo.xml": "<xml/>"}, "SymMod/link.xml")
	if _, err := InstallZip(instDir, "sym.zip", bytes.NewReader(evilSym), allowed, lim); err == nil {
		t.Fatal("expected symlink rejection")
	}
	// Reject zip bomb (high compression ratio).
	bomb := buildZip(t, map[string]string{"Bomb/big.txt": strings.Repeat("A", 2<<20)})
	if _, err := InstallZip(instDir, "bomb.zip", bytes.NewReader(bomb), allowed, lim); err == nil {
		t.Fatal("expected zip bomb ratio rejection")
	}
	// Reject total uncompressed limit.
	smallLim := lim
	smallLim.MaxTotalBytes = 100
	smallLim.MaxCompressionRatio = 0
	tiny := buildZip(t, map[string]string{"Big/a.txt": strings.Repeat("B", 200)})
	if _, err := InstallZip(instDir, "big.zip", bytes.NewReader(tiny), allowed, smallLim); err == nil {
		t.Fatal("expected max uncompressed size rejection")
	}

	// Valid mod install (with DLL to trigger whitelist advisory).
	good := buildZip(t, map[string]string{
		"AlphaMod/ModInfo.xml": `<?xml version="1.0" encoding="UTF-8"?><xml><Name value="AlphaMod"/><Version value="1.2.0"/></xml>`,
		"AlphaMod/Alpha.dll":   "fake-dll",
	})
	st, err := InstallZip(instDir, "alpha.zip", bytes.NewReader(good), allowed, lim)
	if err != nil {
		t.Fatalf("valid install failed: %v", err)
	}
	if st.Name != "AlphaMod" || st.Version != "1.2.0" || !st.HasDLL || !st.HasModInfo || st.SHA256 == "" {
		t.Fatalf("unexpected mod status: %+v", st)
	}
	hasDNWarn := false
	for _, w := range st.Warnings {
		if strings.Contains(w, "DisplayName") {
			hasDNWarn = true
		}
	}
	if !hasDNWarn {
		t.Fatalf("expected missing DisplayName warning for 7dtd 3.x: %+v", st.Warnings)
	}

	// Folder without ModInfo.xml (e.g. ULAutostop config override) must be kept and warned, never deleted.
	overrideDir := filepath.Join(instDir, "mods", "ULAutostop")
	if err := os.MkdirAll(overrideDir, 0o750); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(overrideDir, "settings.xml"), []byte("<cfg/>"), 0o640)

	// Duplicate mod name in another folder must emit warning.
	dup := buildZip(t, map[string]string{
		"AlphaMod_Copy/ModInfo.xml": `<xml><Name value="AlphaMod"/><Version value="1.2.0"/></xml>`,
	})
	if _, err := InstallZip(instDir, "dup.zip", bytes.NewReader(dup), allowed, lim); err != nil {
		t.Fatalf("dup install failed: %v", err)
	}

	list, warnings, err := Scan(instDir, nil)
	if err != nil || len(list) != 3 {
		t.Fatalf("expected 3 mods (including ULAutostop), got %d err=%v", len(list), err)
	}
	if len(warnings) == 0 {
		t.Fatal("expected duplicate mod warning")
	}

	// Toggle disable moves folder into mods_disabled/.
	if err := Toggle(instDir, "AlphaMod_Copy", false); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(instDir, "mods_disabled", "AlphaMod_Copy")); err != nil {
		t.Fatalf("expected mod in mods_disabled/: %v", err)
	}

	// Export manifest includes enabled mods only and warns on DLL whitelist.
	inst := &config.Instance{ID: "7dtd-a", Game: "7dtd", Version: "public", ServerDir: "server", SaveDir: "saves"}
	mf, err := BuildManifest(inst, instDir, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("BuildManifest failed: %v", err)
	}
	if len(mf.Mods) != 2 || mf.ManifestHash == "" {
		t.Fatalf("unexpected manifest: %+v", mf)
	}
	hasWL := false
	for _, w := range mf.Warnings {
		if strings.Contains(w, "whitelist") {
			hasWL = true
		}
	}
	if !hasWL {
		t.Fatalf("expected whitelist note in manifest warnings: %+v", mf.Warnings)
	}

	// Re-enable and remove.
	if err := Toggle(instDir, "AlphaMod_Copy", true); err != nil {
		t.Fatal(err)
	}
	if err := Remove(instDir, "AlphaMod_Copy"); err != nil {
		t.Fatal(err)
	}
}

func TestSyncToServerDirPreservesUnmanagedAndRemovesDisabled(t *testing.T) {
	instDir := t.TempDir()
	srvMods := filepath.Join(instDir, "server", "Mods")
	// Enabled mod + folder without ModInfo.xml (ULAutostop) + disabled mod + unmanaged third-party mod.
	_ = os.MkdirAll(filepath.Join(instDir, "mods", "EnabledMod"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "mods", "EnabledMod", "ModInfo.xml"), []byte("<xml/>"), 0o640)
	_ = os.MkdirAll(filepath.Join(instDir, "mods", "ULAutostop"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "mods", "ULAutostop", "cfg.xml"), []byte("<cfg/>"), 0o640)
	_ = os.MkdirAll(filepath.Join(instDir, "mods_disabled", "OldMod"), 0o750)
	_ = os.MkdirAll(filepath.Join(srvMods, "OldMod"), 0o750)
	_ = os.MkdirAll(filepath.Join(srvMods, "UnmanagedThirdParty"), 0o750)

	synced, removed, err := SyncToServerDir(instDir, srvMods)
	if err != nil || synced != 2 || removed != 1 {
		t.Fatalf("unexpected sync result: synced=%d removed=%d err=%v", synced, removed, err)
	}
	if _, err := os.Stat(filepath.Join(srvMods, "EnabledMod", "ModInfo.xml")); err != nil {
		t.Fatalf("enabled mod missing in server/Mods: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvMods, "ULAutostop", "cfg.xml")); err != nil {
		t.Fatalf("ULAutostop override missing in server/Mods: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvMods, "OldMod")); !os.IsNotExist(err) {
		t.Fatalf("disabled mod should be removed from server/Mods")
	}
	if _, err := os.Stat(filepath.Join(srvMods, "UnmanagedThirdParty")); err != nil {
		t.Fatalf("unmanaged mod must not be removed: %v", err)
	}
}

func TestInstallZipBatchUnwrapsModpackFolders(t *testing.T) {
	instDir := t.TempDir()
	allowed := []string{".xml", ".dll", ".bytes"}
	pack := buildZip(t, map[string]string{
		"Mods/CoreMod/ModInfo.xml":   `<xml><Name value="CoreMod"/><DisplayName value="CoreMod"/></xml>`,
		"Mods/ExtraMod/ModInfo.xml":  `<xml><Name value="ExtraMod"/><DisplayName value="ExtraMod"/></xml>`,
		"Mods/ExtraMod/asset.bytes":  "data",
	})
	installed, err := InstallZipBatch(instDir, "mod.zip", bytes.NewReader(pack), allowed, DefaultLimits())
	if err != nil {
		t.Fatalf("InstallZipBatch Mods/ wrapper failed: %v", err)
	}
	if len(installed) != 2 || installed[0].Folder != "CoreMod" || installed[1].Folder != "ExtraMod" {
		t.Fatalf("unexpected installed batch: %+v", installed)
	}
	if _, err := os.Stat(filepath.Join(instDir, "mods", "ExtraMod", "asset.bytes")); err != nil {
		t.Fatalf("missing extracted modpack file: %v", err)
	}

	multi := buildZip(t, map[string]string{
		"PackA/ModInfo.xml": `<xml><Name value="PackA"/><DisplayName value="PackA"/></xml>`,
		"PackB/ModInfo.xml": `<xml><Name value="PackB"/><DisplayName value="PackB"/></xml>`,
	})
	installed2, err := InstallZipBatch(instDir, "multi.zip", bytes.NewReader(multi), allowed, DefaultLimits())
	if err != nil || len(installed2) != 2 {
		t.Fatalf("InstallZipBatch multi-top failed: len=%d err=%v", len(installed2), err)
	}
}

func TestInstallZipBatchGBKAndSkipDisallowed(t *testing.T) {
	instDir := t.TempDir()
	allowed := []string{".xml", ".tts"}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	gbkFolder, err := simplifiedchinese.GBK.NewEncoder().String("【宝箱追踪】/ModInfo.xml")
	if err != nil {
		t.Fatal(err)
	}
	hdr := &zip.FileHeader{Name: gbkFolder, Method: zip.Deflate, NonUTF8: true}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(`<xml><Name value="ChestTracker"/><DisplayName value="宝箱追踪"/></xml>`))

	for name, body := range map[string]string{
		".Whitelist/ModInfo.xml":   `<xml><Name value="WL"/><DisplayName value="WL"/></xml>`,
		".Whitelist/poi.tts":       "tts",
		".Whitelist/editbin.exe":   "MZ",
		"OnlyTools/Dev/helper.exe": "MZ",
	} {
		ew, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = ew.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()

	// Strict mode still rejects disallowed extensions.
	if _, err := InstallZipBatch(instDir, "pack.zip", bytes.NewReader(raw), allowed, DefaultLimits()); err == nil {
		t.Fatal("expected strict mode to reject .exe")
	}

	lim := DefaultLimits()
	lim.SkipDisallowed = true
	installed, err := InstallZipBatch(instDir, "pack.zip", bytes.NewReader(raw), allowed, lim)
	if err != nil {
		t.Fatalf("SkipDisallowed install failed: %v", err)
	}
	if len(installed) != 2 {
		t.Fatalf("expected 2 valid folders (.Whitelist and 【宝箱追踪】), got %d: %+v", len(installed), installed)
	}
	if _, err := os.Stat(filepath.Join(instDir, "mods", "【宝箱追踪】", "ModInfo.xml")); err != nil {
		t.Fatalf("GBK folder not extracted as UTF-8: %v", err)
	}
	if _, err := os.Stat(filepath.Join(instDir, "mods", ".Whitelist", "editbin.exe")); !os.IsNotExist(err) {
		t.Fatal("disallowed .exe must never be extracted even when SkipDisallowed=true")
	}
	if _, err := os.Stat(filepath.Join(instDir, "mods", "OnlyTools")); !os.IsNotExist(err) {
		t.Fatal("folder containing only disallowed files should not be created")
	}

	// Simulate Zip64 archive with non-standard totalDisks=0 in Zip64 locator.
	z64Path := filepath.Join(t.TempDir(), "z64.zip")
	var zbuf bytes.Buffer
	zw2 := zip.NewWriter(&zbuf)
	fw, _ := zw2.Create("Z64Mod/ModInfo.xml")
	_, _ = fw.Write([]byte(`<xml><Name value="Z64Mod"/><DisplayName value="Z64Mod"/></xml>`))
	_ = zw2.Close()
	raw2 := zbuf.Bytes()
	// Append a synthetic Zip64 EOCD + Locator (totalDisks=0) + EOCD with 0xffffffff offset.
	eocdIdx := bytes.LastIndex(raw2, []byte{'P', 'K', 0x05, 0x06})
	cdSize := binary.LittleEndian.Uint32(raw2[eocdIdx+12 : eocdIdx+16])
	cdOff := binary.LittleEndian.Uint32(raw2[eocdIdx+16 : eocdIdx+20])
	cdRecs := binary.LittleEndian.Uint16(raw2[eocdIdx+10 : eocdIdx+12])
	var outBuf bytes.Buffer
	outBuf.Write(raw2[:eocdIdx])
	z64EocdOff := uint64(outBuf.Len())
	var z64eocd [56]byte
	copy(z64eocd[0:4], []byte{'P', 'K', 0x06, 0x06})
	binary.LittleEndian.PutUint64(z64eocd[4:12], 44)
	binary.LittleEndian.PutUint16(z64eocd[12:14], 45)
	binary.LittleEndian.PutUint16(z64eocd[14:16], 45)
	binary.LittleEndian.PutUint64(z64eocd[24:32], uint64(cdRecs))
	binary.LittleEndian.PutUint64(z64eocd[32:40], uint64(cdRecs))
	binary.LittleEndian.PutUint64(z64eocd[40:48], uint64(cdSize))
	binary.LittleEndian.PutUint64(z64eocd[48:56], uint64(cdOff))
	outBuf.Write(z64eocd[:])
	var z64loc [20]byte
	copy(z64loc[0:4], []byte{'P', 'K', 0x06, 0x07})
	binary.LittleEndian.PutUint64(z64loc[8:16], z64EocdOff)
	// Leave z64loc[16:20] = 0 (non-standard totalDisks=0)
	outBuf.Write(z64loc[:])
	eocdCopy := append([]byte(nil), raw2[eocdIdx:]...)
	binary.LittleEndian.PutUint32(eocdCopy[16:20], 0xffffffff)
	outBuf.Write(eocdCopy)
	_ = os.WriteFile(z64Path, outBuf.Bytes(), 0o640)
	installedZ64, err := InstallZipBatch(instDir, "z64.zip", bytes.NewReader(outBuf.Bytes()), allowed, DefaultLimits())
	if err != nil || len(installedZ64) != 1 || installedZ64[0].Folder != "Z64Mod" {
		t.Fatalf("Zip64 totalDisks=0 fallback failed: len=%d err=%v", len(installedZ64), err)
	}
}

func TestScanToggleAndRemoveJarMods(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "alpha.jar"), []byte("a"), 0o640)
	_ = os.WriteFile(filepath.Join(dir, "beta.jar.disabled"), []byte("b"), 0o640)
	_ = os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("x"), 0o640)

	list, err := ScanJarDir(dir)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 jar mods, got len=%d err=%v", len(list), err)
	}
	if !list[0].Enabled || list[0].Folder != "alpha.jar" || !list[0].HasJar || list[1].Enabled || list[1].Folder != "beta.jar" {
		t.Fatalf("unexpected jar scan list: %+v", list)
	}
	if err := ToggleJar(dir, "alpha.jar", false); err != nil {
		t.Fatalf("disable alpha failed: %v", err)
	}
	if err := ToggleJar(dir, "beta.jar", true); err != nil {
		t.Fatalf("enable beta failed: %v", err)
	}
	if err := ToggleJar(dir, "../escape.jar", false); err == nil {
		t.Fatalf("expected traversal rejection")
	}
	if err := RemoveJar(dir, "alpha.jar"); err != nil {
		t.Fatalf("remove alpha failed: %v", err)
	}
	after, err := ScanJarDir(dir)
	if err != nil || len(after) != 1 || after[0].Folder != "beta.jar" || !after[0].Enabled {
		t.Fatalf("unexpected list after toggle+remove: %+v err=%v", after, err)
	}
}
