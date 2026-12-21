package mods

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// TModMeta holds metadata decoded from a tModLoader .tmod binary header.
type TModMeta struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	TMLVersion string `json:"tml_version"`
}

// WorkshopMeta is persisted beside downloaded Steam Workshop mods.
type WorkshopMeta struct {
	PublishedFileID string `json:"published_file_id"`
	Title           string `json:"title,omitempty"`
}

func read7BitString(r io.Reader) (string, error) {
	var length int
	var shift uint
	var buf [1]byte
	for {
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return "", err
		}
		b := buf[0]
		length |= int(b&0x7F) << shift
		if b&0x80 == 0 {
			break
		}
		shift += 7
		if shift > 28 {
			return "", fmt.Errorf("invalid 7-bit string length")
		}
	}
	if length < 0 || length > 4096 {
		return "", fmt.Errorf("unexpected tmod header string length: %d", length)
	}
	raw := make([]byte, length)
	if _, err := io.ReadFull(r, raw); err != nil {
		return "", err
	}
	return string(raw), nil
}

// ParseTmodReader reads magic, tML version, internal mod name, and version from a .tmod stream.
func ParseTmodReader(r io.Reader) (TModMeta, error) {
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return TModMeta{}, fmt.Errorf("read tmod magic: %w", err)
	}
	if string(magic[:]) != "TMOD" {
		return TModMeta{}, fmt.Errorf("invalid .tmod file header")
	}
	tmlVer, err := read7BitString(r)
	if err != nil {
		return TModMeta{}, fmt.Errorf("read tmodloader version: %w", err)
	}
	// Skip SHA1 hash (20) + RSA signature (256) + signed data length (4).
	if _, err := io.CopyN(io.Discard, r, 20+256+4); err != nil {
		return TModMeta{}, fmt.Errorf("skip tmod signature block: %w", err)
	}
	name, err := read7BitString(r)
	if err != nil {
		return TModMeta{}, fmt.Errorf("read mod name: %w", err)
	}
	ver, err := read7BitString(r)
	if err != nil {
		return TModMeta{}, fmt.Errorf("read mod version: %w", err)
	}
	return TModMeta{
		Name:       strings.TrimSpace(name),
		Version:    strings.TrimSpace(ver),
		TMLVersion: strings.TrimSpace(tmlVer),
	}, nil
}

// ParseTmodFile opens and parses header metadata from a .tmod file on disk.
func ParseTmodFile(path string) (TModMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return TModMeta{}, err
	}
	defer func() { _ = f.Close() }()
	return ParseTmodReader(f)
}

// InstallTModUpload validates an uploaded .tmod file and installs it into <instDir>/mods/<Name>/.
func InstallTModUpload(instDir, filename string, r io.Reader, lim Limits) (ModStatus, error) {
	if lim.MaxUploadBytes <= 0 {
		lim = DefaultLimits()
	}
	tmp, err := os.CreateTemp("", "realmdeck-upload-*.tmod")
	if err != nil {
		return ModStatus{}, err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(r, lim.MaxFileBytes+1))
	if err != nil {
		return ModStatus{}, err
	}
	if n > lim.MaxFileBytes {
		return ModStatus{}, fmt.Errorf("uploaded .tmod exceeds max file size")
	}
	if err := tmp.Close(); err != nil {
		return ModStatus{}, err
	}
	st, err := installTModFromPath(instDir, tmpPath, filename, "", "", false)
	if err != nil {
		return ModStatus{}, err
	}
	st.SHA256 = hex.EncodeToString(hasher.Sum(nil))
	return st, nil
}

// InstallTModFromWorkshop installs or updates a Steam Workshop .tmod file into <instDir>/mods/<Name>/.
func InstallTModFromWorkshop(instDir, srcPath, workshopID, title string) (ModStatus, error) {
	return installTModFromPath(instDir, srcPath, filepath.Base(srcPath), workshopID, title, true)
}

func installTModFromPath(instDir, srcPath, sourceName, workshopID, title string, allowUpdate bool) (ModStatus, error) {
	meta, err := ParseTmodFile(srcPath)
	if err != nil {
		return ModStatus{}, fmt.Errorf("invalid .tmod (%s): %w", filepath.Base(sourceName), err)
	}
	modName := meta.Name
	if modName == "" {
		modName = strings.TrimSuffix(filepath.Base(sourceName), filepath.Ext(sourceName))
	}
	folder := safeTModFolder(modName)
	if err := ValidateFolderName(folder); err != nil {
		return ModStatus{}, err
	}

	destRoot := enabledDir(instDir)
	inEnabled := filepath.Join(enabledDir(instDir), folder)
	inDisabled := filepath.Join(disabledDir(instDir), folder)
	if allowUpdate {
		if _, err := os.Stat(inDisabled); err == nil {
			destRoot = disabledDir(instDir)
		}
	} else {
		if _, err := os.Stat(inEnabled); err == nil {
			return ModStatus{}, fmt.Errorf("mod folder %q already exists in mods/", folder)
		}
		if _, err := os.Stat(inDisabled); err == nil {
			return ModStatus{}, fmt.Errorf("mod folder %q already exists in mods_disabled/", folder)
		}
	}

	if err := os.MkdirAll(destRoot, 0o750); err != nil {
		return ModStatus{}, err
	}
	stageDir, err := os.MkdirTemp(destRoot, ".install-*")
	if err != nil {
		return ModStatus{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	srcFile, err := os.Open(srcPath)
	if err != nil {
		return ModStatus{}, err
	}
	hasher := sha256.New()
	dstTMod := filepath.Join(stageDir, folder+".tmod")
	outFile, err := os.OpenFile(dstTMod, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		_ = srcFile.Close()
		return ModStatus{}, err
	}
	_, copyErr := io.Copy(io.MultiWriter(outFile, hasher), srcFile)
	closeOutErr := outFile.Close()
	_ = srcFile.Close()
	if copyErr != nil {
		return ModStatus{}, copyErr
	}
	if closeOutErr != nil {
		return ModStatus{}, closeOutErr
	}

	if strings.TrimSpace(workshopID) != "" {
		metaBytes, _ := json.MarshalIndent(WorkshopMeta{
			PublishedFileID: strings.TrimSpace(workshopID),
			Title:           strings.TrimSpace(title),
		}, "", "  ")
		_ = os.WriteFile(filepath.Join(stageDir, ".workshop.json"), append(metaBytes, '\n'), 0o640)
	}

	finalDir := filepath.Join(destRoot, folder)
	if allowUpdate {
		_ = os.RemoveAll(finalDir)
	}
	if err := os.Rename(stageDir, finalDir); err != nil {
		return ModStatus{}, err
	}
	cleanup = false

	enabled := destRoot == enabledDir(instDir)
	st := inspectModDir(finalDir, folder, enabled)
	st.SourceFile = filepath.Base(sourceName)
	st.SHA256 = hex.EncodeToString(hasher.Sum(nil))
	if strings.TrimSpace(title) != "" && st.Name == folder {
		st.Name = fmt.Sprintf("%s (%s)", strings.TrimSpace(title), folder)
	}
	return st, nil
}

func safeTModFolder(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), ". ")
	if s == "" {
		return "TMod"
	}
	return s
}

func findFirstTModAndWorkshop(modDir string) (tmodPath string, ws WorkshopMeta) {
	if raw, err := os.ReadFile(filepath.Join(modDir, ".workshop.json")); err == nil {
		_ = json.Unmarshal(raw, &ws)
	}
	entries, err := os.ReadDir(modDir)
	if err != nil {
		return "", ws
	}
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".tmod") {
			return filepath.Join(modDir, e.Name()), ws
		}
	}
	return "", ws
}

// SyncTModsToServerDir flattens enabled .tmod files into serverModsDir/<Name>.tmod,
// removes disabled managed .tmod files, and generates enabled.json and install.txt.
func SyncTModsToServerDir(instDir, serverModsDir string) (synced, removed int, err error) {
	if err := os.MkdirAll(serverModsDir, 0o750); err != nil {
		return 0, 0, fmt.Errorf("mkdir server Mods dir: %w", err)
	}
	enabledFiles, workshopIDs, err := collectTMods(enabledDir(instDir))
	if err != nil {
		return 0, 0, err
	}
	disabledFiles, _, err := collectTMods(disabledDir(instDir))
	if err != nil {
		return 0, 0, err
	}

	managedEnabled := map[string]bool{}
	var enabledNames []string
	for name, src := range enabledFiles {
		managedEnabled[name] = true
		enabledNames = append(enabledNames, name)
		dst := filepath.Join(serverModsDir, name+".tmod")
		if err := copyFileAtomic(src, dst); err != nil {
			return synced, removed, fmt.Errorf("sync tmod %s: %w", name, err)
		}
		synced++
	}
	for name := range disabledFiles {
		if managedEnabled[name] {
			continue
		}
		dst := filepath.Join(serverModsDir, name+".tmod")
		if _, statErr := os.Stat(dst); statErr == nil {
			if err := os.Remove(dst); err != nil {
				return synced, removed, fmt.Errorf("remove disabled tmod %s: %w", name, err)
			}
			removed++
		}
	}

	// Preserve already-enabled unmanaged .tmod names still present in serverModsDir.
	managedDisabled := map[string]bool{}
	for name := range disabledFiles {
		managedDisabled[name] = true
	}
	if raw, err := os.ReadFile(filepath.Join(serverModsDir, "enabled.json")); err == nil {
		var prev []string
		if json.Unmarshal(raw, &prev) == nil {
			for _, name := range prev {
				name = strings.TrimSpace(name)
				if name == "" || managedEnabled[name] || managedDisabled[name] {
					continue
				}
				if _, err := os.Stat(filepath.Join(serverModsDir, name+".tmod")); err == nil {
					enabledNames = append(enabledNames, name)
				}
			}
		}
	}
	enabledNames = uniqueStrings(enabledNames)
	sort.Strings(enabledNames)

	enabledJSON, err := json.MarshalIndent(enabledNames, "", "  ")
	if err != nil {
		return synced, removed, err
	}
	if err := writeBytesAtomic(filepath.Join(serverModsDir, "enabled.json"), append(enabledJSON, '\n'), 0o640); err != nil {
		return synced, removed, err
	}

	if len(workshopIDs) > 0 {
		sort.Strings(workshopIDs)
		installTxt := strings.Join(uniqueStrings(workshopIDs), "\n") + "\n"
		if err := writeBytesAtomic(filepath.Join(serverModsDir, "install.txt"), []byte(installTxt), 0o640); err != nil {
			return synced, removed, err
		}
	}
	return synced, removed, nil
}

func collectTMods(root string) (files map[string]string, workshopIDs []string, err error) {
	files = map[string]string{}
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return files, nil, nil
		}
		return nil, nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".install-") {
			continue
		}
		modDir := filepath.Join(root, e.Name())
		if raw, rErr := os.ReadFile(filepath.Join(modDir, ".workshop.json")); rErr == nil {
			var ws WorkshopMeta
			if json.Unmarshal(raw, &ws) == nil && strings.TrimSpace(ws.PublishedFileID) != "" {
				workshopIDs = append(workshopIDs, strings.TrimSpace(ws.PublishedFileID))
			}
		}
		wErr := filepath.WalkDir(modDir, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return walkErr
			}
			if !strings.EqualFold(filepath.Ext(d.Name()), ".tmod") {
				return nil
			}
			name := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
			if meta, mErr := ParseTmodFile(p); mErr == nil && meta.Name != "" {
				name = meta.Name
			}
			files[name] = p
			return nil
		})
		if wErr != nil {
			return nil, nil, wErr
		}
	}
	return files, workshopIDs, nil
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".sync-file-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func writeBytesAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sync-meta-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
