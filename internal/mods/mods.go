package mods

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

const (
	DefaultMaxUploadBytes      int64 = 16 << 30 // 16 GiB
	DefaultMaxFiles                  = 100000
	DefaultMaxFileBytes        int64 = 2 << 30  // 2 GiB
	DefaultMaxTotalBytes       int64 = 32 << 30 // 32 GiB
	DefaultMaxCompressionRatio       = 500
)

type Limits struct {
	MaxUploadBytes      int64
	MaxFiles            int
	MaxFileBytes        int64
	MaxTotalBytes       int64
	MaxCompressionRatio int64
	SkipDisallowed      bool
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
	HasTMod    bool     `json:"has_tmod,omitempty"`
	HasJar     bool     `json:"has_jar,omitempty"`
	WorkshopID string   `json:"workshop_id,omitempty"`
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

var errDisallowedExt = errors.New("disallowed file extension")

func ValidateFolderName(name string) error {
	clean := strings.TrimSpace(name)
	if clean == "" || clean == "." || clean == ".." ||
		strings.HasPrefix(clean, ".install-") || strings.HasPrefix(clean, ".sync-") ||
		strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") ||
		utf8.RuneCountInString(clean) > 120 {
		return fmt.Errorf("invalid mod folder name %q", name)
	}
	for _, r := range clean {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return fmt.Errorf("invalid mod folder name %q", name)
		}
	}
	return nil
}

func enabledDir(instDir string) string  { return filepath.Join(instDir, "mods") }
func disabledDir(instDir string) string { return filepath.Join(instDir, "mods_disabled") }

// InstallZip validates and installs a single mod folder from zipName into <instDir>/mods/.
func InstallZip(instDir, zipName string, r io.Reader, allowedExts []string, lim Limits) (ModStatus, error) {
	list, err := InstallZipBatch(instDir, zipName, r, allowedExts, lim)
	if err != nil {
		return ModStatus{}, err
	}
	return list[0], nil
}

// InstallZipBatch validates an uploaded mod or multi-mod pack archive (including Mods/<ModA>/...)
// against path traversal, symlinks, zip bombs, and extension whitelists before installing into <instDir>/mods/.
func InstallZipBatch(instDir, zipName string, r io.Reader, allowedExts []string, lim Limits) ([]ModStatus, error) {
	if lim.MaxUploadBytes <= 0 {
		lim = DefaultLimits()
	}
	extSet := make(map[string]bool, len(allowedExts))
	for _, e := range allowedExts {
		extSet[strings.ToLower(strings.TrimSpace(e))] = true
	}

	tmpZip, err := os.CreateTemp("", "realmdeck-mod-*.zip")
	if err != nil {
		return nil, fmt.Errorf("create temp upload: %w", err)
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
		return nil, fmt.Errorf("save upload: %w", err)
	}
	if written > lim.MaxUploadBytes {
		return nil, fmt.Errorf("upload exceeds max size (%d bytes)", lim.MaxUploadBytes)
	}
	if err := tmpZip.Close(); err != nil {
		return nil, err
	}
	zipHash := hex.EncodeToString(hasher.Sum(nil))

	zr, closeZip, err := openZipPossiblyZeroDisk64(tmpZipPath)
	if err != nil {
		return nil, fmt.Errorf("invalid zip archive: %w", err)
	}
	defer func() { _ = closeZip() }()

	if len(zr.File) == 0 {
		return nil, fmt.Errorf("empty zip archive")
	}
	if len(zr.File) > lim.MaxFiles {
		return nil, fmt.Errorf("zip contains too many entries (%d > %d)", len(zr.File), lim.MaxFiles)
	}

	// Pre-validate every entry before touching the destination directory.
	var declaredTotal uint64
	topDirs := map[string]bool{}
	secondDirsUnderMods := map[string]bool{}
	hasModsRootFiles := false
	hasRootFiles := false
	acceptedFiles := 0
	skippedFiles := 0
	var skippedSamples []string
	skipIdx := make([]bool, len(zr.File))
	decodedNames := make([]string, len(zr.File))
	for i, zf := range zr.File {
		rawName := decodeZipName(zf)
		decodedNames[i] = rawName
		if err := validateZipEntry(zf, rawName, extSet, lim); err != nil {
			if errors.Is(err, errDisallowedExt) && lim.SkipDisallowed {
				skipIdx[i] = true
				skippedFiles++
				if len(skippedSamples) < 5 {
					skippedSamples = append(skippedSamples, filepath.Base(rawName))
				}
				continue
			}
			return nil, err
		}
		if !zf.FileInfo().IsDir() {
			acceptedFiles++
			declaredTotal += zf.UncompressedSize64
			if declaredTotal > uint64(lim.MaxTotalBytes) {
				return nil, fmt.Errorf("zip exceeds max uncompressed size (%d bytes)", lim.MaxTotalBytes)
			}
			norm := strings.TrimPrefix(strings.ReplaceAll(rawName, `\`, `/`), "./")
			parts := strings.Split(norm, "/")
			if len(parts) > 1 && parts[0] != "" {
				topDirs[parts[0]] = true
				if strings.EqualFold(parts[0], "Mods") {
					if len(parts) > 2 && parts[1] != "" {
						secondDirsUnderMods[parts[1]] = true
					} else if len(parts) == 2 && parts[1] != "" {
						hasModsRootFiles = true
					}
				}
			} else if parts[0] != "" {
				hasRootFiles = true
			}
		}
	}
	if acceptedFiles == 0 {
		return nil, fmt.Errorf("no allowed mod files found in zip archive")
	}

	stripSegs := 0
	var folders []string
	var singleFallbackFolder string
	modsWrapper := len(topDirs) == 1 && !hasRootFiles && !hasModsRootFiles && len(secondDirsUnderMods) >= 1
	for k := range topDirs {
		if modsWrapper && !strings.EqualFold(k, "Mods") {
			modsWrapper = false
		}
	}
	switch {
	case modsWrapper:
		stripSegs = 2
		for f := range secondDirsUnderMods {
			folders = append(folders, f)
		}
	case len(topDirs) > 1 && !hasRootFiles:
		stripSegs = 1
		for f := range topDirs {
			folders = append(folders, f)
		}
	case len(topDirs) == 1 && !hasRootFiles:
		stripSegs = 1
		for f := range topDirs {
			folders = append(folders, f)
		}
	default:
		stripSegs = 0
		singleFallbackFolder = strings.TrimSuffix(filepath.Base(zipName), filepath.Ext(zipName))
		folders = []string{singleFallbackFolder}
	}
	sort.Strings(folders)

	modsRoot := enabledDir(instDir)
	if err := os.MkdirAll(modsRoot, 0o750); err != nil {
		return nil, err
	}
	allowedFolderSet := make(map[string]bool, len(folders))
	for _, folderName := range folders {
		allowedFolderSet[folderName] = true
		if err := ValidateFolderName(folderName); err != nil {
			return nil, err
		}
		if _, err := os.Stat(filepath.Join(modsRoot, folderName)); err == nil {
			return nil, fmt.Errorf("mod folder %q already exists in mods/", folderName)
		}
		if _, err := os.Stat(filepath.Join(disabledDir(instDir), folderName)); err == nil {
			return nil, fmt.Errorf("mod folder %q already exists in mods_disabled/", folderName)
		}
	}

	stageRoot, err := os.MkdirTemp(modsRoot, ".install-*")
	if err != nil {
		return nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageRoot)
		}
	}()

	var actualTotal int64
	for i, zf := range zr.File {
		if skipIdx[i] {
			continue
		}
		rawName := decodedNames[i]
		norm := strings.TrimPrefix(strings.ReplaceAll(rawName, `\`, `/`), "./")
		var folderName, rel string
		if stripSegs == 0 {
			folderName = singleFallbackFolder
			rel = norm
		} else {
			parts := strings.SplitN(norm, "/", stripSegs+1)
			if len(parts) < stripSegs {
				continue
			}
			folderName = parts[stripSegs-1]
			if len(parts) > stripSegs {
				rel = parts[stripSegs]
			}
		}
		if folderName == "" || !allowedFolderSet[folderName] {
			continue
		}
		folderStage := filepath.Join(stageRoot, folderName)
		if rel == "" {
			if err := os.MkdirAll(folderStage, 0o750); err != nil {
				return nil, err
			}
			continue
		}
		target := filepath.Join(folderStage, filepath.FromSlash(rel))
		cleanStage := filepath.Clean(folderStage) + string(os.PathSeparator)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanStage) &&
			filepath.Clean(target) != filepath.Clean(folderStage) {
			return nil, fmt.Errorf("zip entry escapes staging dir: %q", rawName)
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o750); err != nil {
				return nil, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return nil, err
		}
		remain := lim.MaxTotalBytes - actualTotal
		perFile := lim.MaxFileBytes
		if remain < perFile {
			perFile = remain
		}
		n, err := extractLimited(zf, target, perFile)
		if err != nil {
			return nil, err
		}
		actualTotal += n
	}

	out := make([]ModStatus, 0, len(folders))
	for _, folderName := range folders {
		src := filepath.Join(stageRoot, folderName)
		if _, err := os.Stat(src); os.IsNotExist(err) {
			continue
		}
		destDir := filepath.Join(modsRoot, folderName)
		if err := os.Rename(src, destDir); err != nil {
			return nil, fmt.Errorf("finalize mod install %s: %w", folderName, err)
		}
		st := inspectModDir(destDir, folderName, true)
		st.SourceFile = filepath.Base(zipName)
		st.SHA256 = zipHash
		out = append(out, st)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no mod folders extracted from zip archive")
	}
	if skippedFiles > 0 {
		out[0].Warnings = append(out[0].Warnings, fmt.Sprintf("skipped %d non-whitelisted files (e.g. %s)", skippedFiles, strings.Join(skippedSamples, ", ")))
	}
	cleanup = false
	_ = os.RemoveAll(stageRoot)
	return out, nil
}

func decodeZipName(zf *zip.File) string {
	if zf.NonUTF8 && !utf8.ValidString(zf.Name) {
		if decoded, err := simplifiedchinese.GBK.NewDecoder().String(zf.Name); err == nil && utf8.ValidString(decoded) {
			return decoded
		}
	}
	return zf.Name
}

// openZipPossiblyZeroDisk64 falls back to patching Zip64 locator totalDisks=0 -> 1
// in memory for archives created by tools (e.g. Bandizip/7-Zip) that omit disk=1.
func openZipPossiblyZeroDisk64(path string) (*zip.Reader, func() error, error) {
	rc, err := zip.OpenReader(path)
	if err == nil {
		return &rc.Reader, rc.Close, nil
	}
	if !errors.Is(err, zip.ErrFormat) {
		return nil, nil, err
	}
	f, fErr := os.Open(path)
	if fErr != nil {
		return nil, nil, err
	}
	st, sErr := f.Stat()
	if sErr != nil {
		_ = f.Close()
		return nil, nil, err
	}
	size := st.Size()
	locOff, ok := findZeroDiskZip64Locator(f, size)
	if !ok {
		_ = f.Close()
		return nil, nil, err
	}
	zr, zErr := zip.NewReader(&patchedZip64ReaderAt{r: f, patchOff: locOff + 16}, size)
	if zErr != nil {
		_ = f.Close()
		return nil, nil, zErr
	}
	return zr, f.Close, nil
}

func findZeroDiskZip64Locator(r io.ReaderAt, size int64) (int64, bool) {
	if size < 42 {
		return 0, false
	}
	tailLen := int64(65536 + 22)
	if tailLen > size {
		tailLen = size
	}
	buf := make([]byte, tailLen)
	if _, err := r.ReadAt(buf, size-tailLen); err != nil && err != io.EOF {
		return 0, false
	}
	eocdSig := []byte{'P', 'K', 0x05, 0x06}
	idx := bytes.LastIndex(buf, eocdSig)
	if idx < 0 || idx+22 > len(buf) {
		return 0, false
	}
	eocdOff := size - tailLen + int64(idx)
	locOff := eocdOff - 20
	if locOff < 0 {
		return 0, false
	}
	var loc [20]byte
	if _, err := r.ReadAt(loc[:], locOff); err != nil {
		return 0, false
	}
	if loc[0] != 'P' || loc[1] != 'K' || loc[2] != 0x06 || loc[3] != 0x07 {
		return 0, false
	}
	if binary.LittleEndian.Uint32(loc[4:8]) != 0 || binary.LittleEndian.Uint32(loc[16:20]) != 0 {
		return 0, false
	}
	return locOff, true
}

type patchedZip64ReaderAt struct {
	r        io.ReaderAt
	patchOff int64
}

func (p *patchedZip64ReaderAt) ReadAt(dst []byte, off int64) (int, error) {
	n, err := p.r.ReadAt(dst, off)
	if n > 0 {
		end := off + int64(n)
		patchEnd := p.patchOff + 4
		if off < patchEnd && end > p.patchOff {
			var one [4]byte
			binary.LittleEndian.PutUint32(one[:], 1)
			for k := 0; k < 4; k++ {
				pos := p.patchOff + int64(k)
				if pos >= off && pos < end {
					dst[pos-off] = one[k]
				}
			}
		}
	}
	return n, err
}

func validateZipEntry(zf *zip.File, rawName string, allowedExts map[string]bool, lim Limits) error {
	if zf.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("zip entry %q is a symlink (rejected)", rawName)
	}
	norm := strings.ReplaceAll(rawName, `\`, `/`)
	if norm == "" || strings.HasPrefix(norm, "/") || (len(norm) >= 2 && norm[1] == ':') {
		return fmt.Errorf("zip entry uses absolute path: %q", rawName)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return fmt.Errorf("zip entry contains path traversal: %q", rawName)
		}
	}
	if zf.FileInfo().IsDir() {
		return nil
	}
	if zf.UncompressedSize64 > uint64(lim.MaxFileBytes) {
		return fmt.Errorf("zip entry %q exceeds max file size", rawName)
	}
	// Detect zip bombs by compression ratio for non-trivial files.
	if lim.MaxCompressionRatio > 0 && zf.UncompressedSize64 > (1<<20) {
		comp := zf.CompressedSize64
		if comp == 0 || zf.UncompressedSize64/comp > uint64(lim.MaxCompressionRatio) {
			return fmt.Errorf("zip entry %q exceeds compression ratio limit", rawName)
		}
	}
	if len(allowedExts) > 0 {
		ext := strings.ToLower(filepath.Ext(norm))
		if !allowedExts[ext] {
			return fmt.Errorf("%w: file extension %q in %q is not allowed", errDisallowedExt, ext, rawName)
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
	tmodPath, ws := findFirstTModAndWorkshop(modDir)
	hasTMod := tmodPath != ""
	if hasTMod {
		if meta, err := ParseTmodFile(tmodPath); err == nil {
			if meta.Name != "" && name == "" {
				name = meta.Name
			}
			if meta.Version != "" && ver == "" {
				ver = meta.Version
			}
		}
		if ws.Title != "" && name != "" && !strings.EqualFold(ws.Title, name) {
			name = fmt.Sprintf("%s (%s)", ws.Title, name)
		} else if ws.Title != "" && name == "" {
			name = ws.Title
		}
	}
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
	if !hasInfo && !hasTMod {
		// Never delete directories without ModInfo.xml (e.g. config override folders like ULAutostop).
		warnings = append(warnings, "missing ModInfo.xml (kept as config override)")
	} else if hasInfo && !hasDisplayName {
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
		HasTMod:    hasTMod,
		WorkshopID: ws.PublishedFileID,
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

// ScanJarDir lists flat .jar and .jar.disabled mod files in a server mods/ directory (e.g. Minecraft).
func ScanJarDir(modsDir string) ([]ModStatus, error) {
	entries, err := os.ReadDir(modsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []ModStatus{}, nil
		}
		return nil, err
	}
	list := make([]ModStatus, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		raw := e.Name()
		lower := strings.ToLower(raw)
		var enabled bool
		var base string
		switch {
		case strings.HasSuffix(lower, ".jar"):
			enabled = true
			base = raw
		case strings.HasSuffix(lower, ".jar.disabled"):
			enabled = false
			base = raw[:len(raw)-len(".disabled")]
		default:
			continue
		}
		list = append(list, ModStatus{
			Folder:  base,
			Name:    strings.TrimSuffix(base, filepath.Ext(base)),
			Enabled: enabled,
			HasJar:  true,
		})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Enabled != list[j].Enabled {
			return list[i].Enabled
		}
		return strings.ToLower(list[i].Folder) < strings.ToLower(list[j].Folder)
	})
	return list, nil
}

func validateJarFilename(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("invalid jar mod name %q", name)
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".jar.disabled") {
		name = name[:len(name)-len(".disabled")]
	}
	if !strings.HasSuffix(strings.ToLower(name), ".jar") {
		return "", fmt.Errorf("not a .jar mod file: %q", name)
	}
	return name, nil
}

// ToggleJar enables or disables a flat .jar mod file by renaming between .jar and .jar.disabled.
func ToggleJar(modsDir, name string, enabled bool) error {
	base, err := validateJarFilename(name)
	if err != nil {
		return err
	}
	onPath := filepath.Join(modsDir, base)
	offPath := onPath + ".disabled"
	if enabled {
		if _, err := os.Stat(onPath); err == nil {
			return nil
		}
		return os.Rename(offPath, onPath)
	}
	if _, err := os.Stat(offPath); err == nil {
		return nil
	}
	return os.Rename(onPath, offPath)
}

// RemoveJar deletes a flat .jar or .jar.disabled mod file inside modsDir.
func RemoveJar(modsDir, name string) error {
	base, err := validateJarFilename(name)
	if err != nil {
		return err
	}
	onPath := filepath.Join(modsDir, base)
	offPath := onPath + ".disabled"
	removed := false
	for _, p := range []string{onPath, offPath} {
		if err := os.Remove(p); err == nil {
			removed = true
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if !removed {
		return fmt.Errorf("mod jar %q not found", base)
	}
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
