package mods

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

const (
	DefaultMaxUploadBytes      int64 = 64 << 20  // 64 MB
	DefaultMaxFiles                  = 5000
	DefaultMaxFileBytes        int64 = 128 << 20 // 128 MB
	DefaultMaxTotalBytes       int64 = 512 << 20 // 512 MB
	DefaultMaxCompressionRatio       = 100
)

type Limits struct {
	MaxUploadBytes      int64
	MaxFiles            int
	MaxFileBytes        int64
	MaxTotalBytes       int64
	MaxCompressionRatio int64
}

func DefaultLimits() Limits {
	return Limits{
		MaxUploadBytes:      DefaultMaxUploadBytes,
		MaxFiles:            DefaultMaxFiles,
		MaxFileBytes:        DefaultMaxFileBytes,
		MaxTotalBytes:       DefaultMaxTotalBytes,
		MaxCompressionRatio: DefaultMaxCompressionRatio,
	}
}

type ModStatus struct {
	Folder     string   `json:"folder"`
	Name       string   `json:"name"`
	Version    string   `json:"version"`
	Enabled    bool     `json:"enabled"`
	HasModInfo bool     `json:"has_mod_info"`
	HasDLL     bool     `json:"has_dll"`
	SourceFile string   `json:"source_file,omitempty"`
	SHA256     string   `json:"sha256,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
}

type Manifest struct {
	InstanceID    string      `json:"instance_id"`
	Game          string      `json:"game"`
	Version       string      `json:"version"`
	ExportedAtUTC string      `json:"exported_at_utc"`
	ManifestHash  string      `json:"manifest_hash"`
	Mods          []ModStatus `json:"mods"`
	Warnings      []string    `json:"warnings,omitempty"`
}

var validFolderName = regexp.MustCompile(`^[A-Za-z0-9._\-\p{Han}][A-Za-z0-9._ \-()\p{Han}]{0,99}$`)

func ValidateFolderName(name string) error {
	clean := strings.TrimSpace(name)
	if clean == "" || clean == "." || clean == ".." || strings.ContainsAny(clean, `/\:`) || !validFolderName.MatchString(clean) {
		return fmt.Errorf("invalid mod folder name %q", name)
	}
	return nil
}

func enabledDir(instDir string) string  { return filepath.Join(instDir, "mods") }
func disabledDir(instDir string) string { return filepath.Join(instDir, "mods_disabled") }

// InstallZip validates an uploaded mod archive against path traversal, symlinks, zip bombs,
// and extension whitelists before atomically installing it into <instDir>/mods/.
func InstallZip(instDir, zipName string, r io.Reader, allowedExts []string, lim Limits) (ModStatus, error) {
	if lim.MaxUploadBytes <= 0 {
		lim = DefaultLimits()
	}
	extSet := make(map[string]bool, len(allowedExts))
	for _, e := range allowedExts {
		extSet[strings.ToLower(strings.TrimSpace(e))] = true
	}

	tmpZip, err := os.CreateTemp("", "realmdeck-mod-*.zip")
	if err != nil {
		return ModStatus{}, fmt.Errorf("create temp upload: %w", err)
	}
	tmpZipPath := tmpZip.Name()
	defer func() {
		_ = tmpZip.Close()
		_ = os.Remove(tmpZipPath)
	}()

	hasher := sha256.New()
	limited := io.LimitReader(r, lim.MaxUploadBytes+1)
	written, err := io.Copy(io.MultiWriter(tmpZip, hasher), limited)
	if err != nil {
		return ModStatus{}, fmt.Errorf("save upload: %w", err)
	}
	if written > lim.MaxUploadBytes {
		return ModStatus{}, fmt.Errorf("upload exceeds max size (%d bytes)", lim.MaxUploadBytes)
	}
	if err := tmpZip.Close(); err != nil {
		return ModStatus{}, err
	}
	zipHash := hex.EncodeToString(hasher.Sum(nil))

	zr, err := zip.OpenReader(tmpZipPath)
	if err != nil {
		return ModStatus{}, fmt.Errorf("invalid zip archive: %w", err)
	}
	defer func() { _ = zr.Close() }()

	if len(zr.File) == 0 {
		return ModStatus{}, fmt.Errorf("empty zip archive")
	}
	if len(zr.File) > lim.MaxFiles {
		return ModStatus{}, fmt.Errorf("zip contains too many entries (%d > %d)", len(zr.File), lim.MaxFiles)
	}

	// Pre-validate every entry before touching the destination directory.
	var declaredTotal uint64
	topDirs := map[string]bool{}
	hasRootFiles := false
	for _, zf := range zr.File {
		if err := validateZipEntry(zf, extSet, lim); err != nil {
			return ModStatus{}, err
		}
		if !zf.FileInfo().IsDir() {
			declaredTotal += zf.UncompressedSize64
			if declaredTotal > uint64(lim.MaxTotalBytes) {
				return ModStatus{}, fmt.Errorf("zip exceeds max uncompressed size (%d bytes)", lim.MaxTotalBytes)
			}
		}
		parts := strings.Split(strings.TrimPrefix(strings.ReplaceAll(zf.Name, `\`, `/`), "./"), "/")
		if len(parts) > 1 && parts[0] != "" {
			topDirs[parts[0]] = true
		} else if !zf.FileInfo().IsDir() {
			hasRootFiles = true
		}
	}

	singleRoot := len(topDirs) == 1 && !hasRootFiles
	var folderName string
	if singleRoot {
		for k := range topDirs {
			folderName = k
		}
	} else {
		base := strings.TrimSuffix(filepath.Base(zipName), filepath.Ext(zipName))
		folderName = base
	}
	if err := ValidateFolderName(folderName); err != nil {
		return ModStatus{}, err
	}

	modsRoot := enabledDir(instDir)
	if err := os.MkdirAll(modsRoot, 0o750); err != nil {
		return ModStatus{}, err
	}
	destDir := filepath.Join(modsRoot, folderName)
	if _, err := os.Stat(destDir); err == nil {
		return ModStatus{}, fmt.Errorf("mod folder %q already exists in mods/", folderName)
	}
	if _, err := os.Stat(filepath.Join(disabledDir(instDir), folderName)); err == nil {
		return ModStatus{}, fmt.Errorf("mod folder %q already exists in mods_disabled/", folderName)
	}

	stageDir, err := os.MkdirTemp(modsRoot, ".install-*")
	if err != nil {
		return ModStatus{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	var actualTotal int64
	for _, zf := range zr.File {
		rel := strings.TrimPrefix(strings.ReplaceAll(zf.Name, `\`, `/`), "./")
		if singleRoot {
			parts := strings.SplitN(rel, "/", 2)
			if len(parts) < 2 || parts[1] == "" {
				continue
			}
			rel = parts[1]
		}
		target := filepath.Join(stageDir, filepath.FromSlash(rel))
		cleanStage := filepath.Clean(stageDir) + string(os.PathSeparator)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanStage) &&
			filepath.Clean(target) != filepath.Clean(stageDir) {
			return ModStatus{}, fmt.Errorf("zip entry escapes staging dir: %q", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o750); err != nil {
				return ModStatus{}, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return ModStatus{}, err
		}
		remain := lim.MaxTotalBytes - actualTotal
		perFile := lim.MaxFileBytes
		if remain < perFile {
			perFile = remain
		}
		n, err := extractLimited(zf, target, perFile)
		if err != nil {
			return ModStatus{}, err
		}
		actualTotal += n
	}

	if err := os.Rename(stageDir, destDir); err != nil {
		return ModStatus{}, fmt.Errorf("finalize mod install: %w", err)
	}
	cleanup = false

	st := inspectModDir(destDir, folderName, true)
	st.SourceFile = filepath.Base(zipName)
	st.SHA256 = zipHash
	return st, nil
}

func validateZipEntry(zf *zip.File, allowedExts map[string]bool, lim Limits) error {
	if zf.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("zip entry %q is a symlink (rejected)", zf.Name)
	}
	norm := strings.ReplaceAll(zf.Name, `\`, `/`)
	if norm == "" || strings.HasPrefix(norm, "/") || (len(norm) >= 2 && norm[1] == ':') {
		return fmt.Errorf("zip entry uses absolute path: %q", zf.Name)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return fmt.Errorf("zip entry contains path traversal: %q", zf.Name)
		}
	}
	if zf.FileInfo().IsDir() {
		return nil
	}
	if zf.UncompressedSize64 > uint64(lim.MaxFileBytes) {
		return fmt.Errorf("zip entry %q exceeds max file size", zf.Name)
	}
	// Detect zip bombs by compression ratio for non-trivial files.
	if lim.MaxCompressionRatio > 0 && zf.UncompressedSize64 > (1<<20) {
		comp := zf.CompressedSize64
		if comp == 0 || zf.UncompressedSize64/comp > uint64(lim.MaxCompressionRatio) {
			return fmt.Errorf("zip entry %q exceeds compression ratio limit", zf.Name)
		}
	}
	if len(allowedExts) > 0 {
		ext := strings.ToLower(filepath.Ext(norm))
		if !allowedExts[ext] {
			return fmt.Errorf("file extension %q in %q is not allowed", ext, zf.Name)
		}
	}
	return nil
}

func extractLimited(zf *zip.File, target string, maxBytes int64) (int64, error) {
	rc, err := zf.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = rc.Close() }()

	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, io.LimitReader(rc, maxBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		return n, copyErr
	}
	if n > maxBytes {
		_ = os.Remove(target)
		return n, fmt.Errorf("zip entry %q expanded beyond limit (%d bytes)", zf.Name, maxBytes)
	}
	return n, closeErr
}

// ParseModInfo reads both 7dtd V2 (<xml><Name value="..."/></xml>) and V1 (<ModInfo><Name value="..."/></ModInfo>) metadata.
func ParseModInfo(modDir string) (name, version string, hasModInfo bool) {
	name, version, hasModInfo, _ = parseModInfoMeta(modDir)
	return name, version, hasModInfo
}

func parseModInfoMeta(modDir string) (name, version string, hasModInfo, hasDisplayName bool) {
	entries, err := os.ReadDir(modDir)
	if err != nil {
		return "", "", false, false
	}
	var infoPath string
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(e.Name(), "ModInfo.xml") {
			infoPath = filepath.Join(modDir, e.Name())
			break
		}
	}
	if infoPath == "" {
		return "", "", false, false
	}
	data, err := os.ReadFile(infoPath)
	if err != nil {
		return "", "", false, false
	}
	type valAttr struct {
		Value string `xml:"value,attr"`
	}
	type modInfoDoc struct {
		Name        valAttr `xml:"Name"`
		DisplayName valAttr `xml:"DisplayName"`
		Version     valAttr `xml:"Version"`
	}
	var doc modInfoDoc
	if err := xml.Unmarshal(bytesTrimBOM(data), &doc); err != nil {
		return "", "", true, false
	}
	display := strings.TrimSpace(doc.DisplayName.Value)
	name = strings.TrimSpace(doc.Name.Value)
	if name == "" {
		name = display
	}
	return name, strings.TrimSpace(doc.Version.Value), true, display != ""
}

func bytesTrimBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}

func inspectModDir(modDir, folder string, enabled bool) ModStatus {
	name, ver, hasInfo, hasDisplayName := parseModInfoMeta(modDir)
	if name == "" {
		name = folder
	}
	hasDLL := false
	_ = filepath.WalkDir(modDir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".dll") {
			hasDLL = true
			return fs.SkipAll
		}
		return nil
	})
	var warnings []string
	if !hasInfo {
		// Never delete directories without ModInfo.xml (e.g. config override folders like ULAutostop).
		warnings = append(warnings, "missing ModInfo.xml (kept as config override)")
	} else if !hasDisplayName {
		// Real 7dtd 3.4 logs: "does not define a non-empty DisplayName, ignoring".
		warnings = append(warnings, "ModInfo.xml missing DisplayName (7dtd 2.x/3.x will ignore this mod)")
	}
	if hasDLL {
		warnings = append(warnings, "contains DLL: verify whitelist consistency and 'Initialized code in mod' log")
	}
	return ModStatus{
		Folder:     folder,
		Name:       name,
		Version:    ver,
		Enabled:    enabled,
		HasModInfo: hasInfo,
		HasDLL:     hasDLL,
		Warnings:   warnings,
	}
}

// Scan inspects both mods/ and mods_disabled/ without ever deleting unrecognized folders.
func Scan(instDir string, savedEntries []config.ModEntry) ([]ModStatus, []string, error) {
	savedByKey := make(map[string]config.ModEntry, len(savedEntries))
	for _, e := range savedEntries {
		savedByKey[strings.ToLower(e.Name)] = e
		if e.SourceFile != "" {
			savedByKey[strings.ToLower(strings.TrimSuffix(e.SourceFile, filepath.Ext(e.SourceFile)))] = e
		}
	}

	var list []ModStatus
	scanDir := func(dir string, enabled bool) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".install-") {
				continue
			}
			st := inspectModDir(filepath.Join(dir, e.Name()), e.Name(), enabled)
			if prev, ok := savedByKey[strings.ToLower(st.Name)]; ok {
				st.SourceFile = prev.SourceFile
				st.SHA256 = prev.SHA256
			} else if prev, ok := savedByKey[strings.ToLower(st.Folder)]; ok {
				st.SourceFile = prev.SourceFile
				st.SHA256 = prev.SHA256
			}
			list = append(list, st)
		}
		return nil
	}
	if err := scanDir(enabledDir(instDir), true); err != nil {
		return nil, nil, err
	}
	if err := scanDir(disabledDir(instDir), false); err != nil {
		return nil, nil, err
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Enabled != list[j].Enabled {
			return list[i].Enabled
		}
		return strings.ToLower(list[i].Folder) < strings.ToLower(list[j].Folder)
	})

	// Detect duplicate mod names among enabled mods (matches 7dtd "already loaded, ignoring").
	nameCount := map[string]int{}
	var warnings []string
	for _, m := range list {
		if m.Enabled {
			nameCount[strings.ToLower(m.Name)]++
		}
	}
	for i := range list {
		if list[i].Enabled && nameCount[strings.ToLower(list[i].Name)] > 1 {
			msg := fmt.Sprintf("duplicate mod name %q in enabled mods/", list[i].Name)
			list[i].Warnings = append(list[i].Warnings, msg)
			warnings = append(warnings, msg)
		}
	}
	if list == nil {
		list = []ModStatus{}
	}
	return list, uniqueStrings(warnings), nil
}

func Toggle(instDir, folder string, enable bool) error {
	if err := ValidateFolderName(folder); err != nil {
		return err
	}
	var src, dst string
	if enable {
		src = filepath.Join(disabledDir(instDir), folder)
		dst = filepath.Join(enabledDir(instDir), folder)
	} else {
		src = filepath.Join(enabledDir(instDir), folder)
		dst = filepath.Join(disabledDir(instDir), folder)
	}
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("mod %q not found in source dir: %w", folder, err)
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("mod %q already exists in target dir", folder)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

func Remove(instDir, folder string) error {
	if err := ValidateFolderName(folder); err != nil {
		return err
	}
	for _, root := range []string{enabledDir(instDir), disabledDir(instDir)} {
		p := filepath.Join(root, folder)
		if _, err := os.Stat(p); err == nil {
			return os.RemoveAll(p)
		}
	}
	return fmt.Errorf("mod %q not found", folder)
}

func ToConfigEntries(statuses []ModStatus) []config.ModEntry {
	out := make([]config.ModEntry, 0, len(statuses))
	for _, s := range statuses {
		out = append(out, config.ModEntry{
			Name:       s.Name,
			Version:    s.Version,
			Enabled:    s.Enabled,
			SourceFile: s.SourceFile,
			SHA256:     s.SHA256,
		})
	}
	return out
}

func BuildManifest(inst *config.Instance, instDir string, now time.Time) (Manifest, error) {
	all, warnings, err := Scan(instDir, inst.Mods)
	if err != nil {
		return Manifest{}, err
	}
	enabled := make([]ModStatus, 0, len(all))
	hasAnyDLL := false
	for _, m := range all {
		if m.Enabled {
			enabled = append(enabled, m)
			if m.HasDLL {
				hasAnyDLL = true
			}
		}
	}
	if hasAnyDLL {
		warnings = append(warnings, "whitelist note: mod whitelists only block Mod.InitModCode (DLL), not XML; keep client/server versions matched")
	}
	b, _ := json.Marshal(enabled)
	sum := sha256.Sum256(b)
	return Manifest{
		InstanceID:    inst.ID,
		Game:          inst.Game,
		Version:       inst.Version,
		ExportedAtUTC: config.FormatUTCTimestamp(now),
		ManifestHash:  hex.EncodeToString(sum[:]),
		Mods:          enabled,
		Warnings:      uniqueStrings(warnings),
	}, nil
}

// SyncToServerDir mirrors enabled folders from <instDir>/mods/ into serverModsDir
// and removes any folder present in <instDir>/mods_disabled/ without touching unmanaged folders.
func SyncToServerDir(instDir, serverModsDir string) (synced, removed int, err error) {
	if err := os.MkdirAll(serverModsDir, 0o750); err != nil {
		return 0, 0, fmt.Errorf("mkdir server mods dir: %w", err)
	}
	if enEntries, err := os.ReadDir(enabledDir(instDir)); err == nil {
		for _, e := range enEntries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".install-") {
				continue
			}
			if err := ValidateFolderName(e.Name()); err != nil {
				continue
			}
			src := filepath.Join(enabledDir(instDir), e.Name())
			dst := filepath.Join(serverModsDir, e.Name())
			if err := syncDirAtomic(src, dst); err != nil {
				return synced, removed, fmt.Errorf("sync mod %s: %w", e.Name(), err)
			}
			synced++
		}
	} else if !os.IsNotExist(err) {
		return synced, removed, err
	}

	if disEntries, err := os.ReadDir(disabledDir(instDir)); err == nil {
		for _, e := range disEntries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".install-") {
				continue
			}
			if err := ValidateFolderName(e.Name()); err != nil {
				continue
			}
			dst := filepath.Join(serverModsDir, e.Name())
			if _, statErr := os.Stat(dst); statErr == nil {
				if err := os.RemoveAll(dst); err != nil {
					return synced, removed, fmt.Errorf("remove disabled mod %s: %w", e.Name(), err)
				}
				removed++
			}
		}
	} else if !os.IsNotExist(err) {
		return synced, removed, err
	}
	return synced, removed, nil
}

func syncDirAtomic(src, dst string) error {
	stage, err := os.MkdirTemp(filepath.Dir(dst), ".sync-*")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()

	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return err
		}
		target := filepath.Join(stage, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := os.Rename(stage, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
