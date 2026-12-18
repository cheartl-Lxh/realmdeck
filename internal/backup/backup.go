package backup

import (
	"archive/zip"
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
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

const (
	ArchiveFilename  = "archive.zip"
	ManifestFilename = "manifest.json"
)

type Manifest struct {
	SchemaVersion   int      `json:"schema_version"`
	InstanceID      string   `json:"instance_id"`
	GameVersion     string   `json:"game_version"`
	CreatedAtUTC    string   `json:"created_at_utc"`
	TriggerReason   string   `json:"trigger_reason"`
	ModManifestHash string   `json:"mod_manifest_hash"`
	Worlds          []string `json:"worlds"`
}

type SnapshotResult struct {
	Dir      string
	Archive  string
	Manifest Manifest
	Size     int64
}

// ModManifestHash computes a deterministic SHA256 digest over instance mods for rollback diff checks.
func ModManifestHash(mods []config.ModEntry) string {
	b, _ := json.Marshal(mods)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SameVolume reports whether saveDir and backupDir appear to share the same drive/root.
// It is a fast heuristic to remind admins to keep off-disk copies.
func SameVolume(saveDir, backupDir string) bool {
	a, err1 := filepath.Abs(saveDir)
	b, err2 := filepath.Abs(backupDir)
	if err1 != nil || err2 != nil {
		return false
	}
	va, vb := strings.ToUpper(filepath.VolumeName(a)), strings.ToUpper(filepath.VolumeName(b))
	if va != "" || vb != "" {
		return va == vb
	}
	return true
}

// CreateSnapshot zips the entire saveRoot (covering all worlds) plus instance.yaml and writes manifest.json.
func CreateSnapshot(inst *config.Instance, saveRoot, instanceBackupRoot, triggerReason string, now time.Time) (SnapshotResult, error) {
	if err := inst.Validate(); err != nil {
		return SnapshotResult{}, err
	}
	if _, err := os.Stat(saveRoot); err != nil {
		return SnapshotResult{}, fmt.Errorf("stat save root %s: %w", saveRoot, err)
	}

	ts := config.FormatUTCTimestamp(now)
	dirName := ts
	if strings.HasPrefix(triggerReason, "prerollback") {
		dirName = "prerollback_" + ts
	}
	snapDir := filepath.Join(instanceBackupRoot, dirName)
	if err := os.MkdirAll(snapDir, 0o750); err != nil {
		return SnapshotResult{}, fmt.Errorf("mkdir snapshot %s: %w", snapDir, err)
	}

	archivePath := filepath.Join(snapDir, ArchiveFilename)
	worlds, size, err := writeZip(archivePath, saveRoot)
	if err != nil {
		_ = os.RemoveAll(snapDir)
		return SnapshotResult{}, err
	}

	manifest := Manifest{
		SchemaVersion:   1,
		InstanceID:      inst.ID,
		GameVersion:     inst.Version,
		CreatedAtUTC:    ts,
		TriggerReason:   triggerReason,
		ModManifestHash: ModManifestHash(inst.Mods),
		Worlds:          worlds,
	}
	mb, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return SnapshotResult{}, err
	}
	if err := os.WriteFile(filepath.Join(snapDir, ManifestFilename), mb, 0o640); err != nil {
		return SnapshotResult{}, fmt.Errorf("write manifest: %w", err)
	}
	return SnapshotResult{
		Dir:      snapDir,
		Archive:  archivePath,
		Manifest: manifest,
		Size:     size,
	}, nil
}

// Restore always creates a prerollback_* snapshot of current saveRoot before extracting archivePath.
func Restore(inst *config.Instance, archivePath, saveRoot, instanceBackupRoot string, now time.Time) (SnapshotResult, error) {
	preBak, err := CreateSnapshot(inst, saveRoot, instanceBackupRoot, "prerollback", now)
	if err != nil {
		return SnapshotResult{}, fmt.Errorf("create prerollback backup: %w", err)
	}

	stageDir, err := os.MkdirTemp(filepath.Dir(saveRoot), ".restore-*")
	if err != nil {
		return preBak, fmt.Errorf("create restore staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	if err := extractZipSafe(archivePath, stageDir); err != nil {
		return preBak, fmt.Errorf("extract snapshot %s: %w", archivePath, err)
	}

	oldDir := saveRoot + ".old-" + config.FormatUTCTimestamp(now)
	if err := os.Rename(saveRoot, oldDir); err != nil {
		return preBak, fmt.Errorf("move current save aside: %w", err)
	}
	if err := os.Rename(stageDir, saveRoot); err != nil {
		// Roll back directory swap on failure.
		_ = os.Rename(oldDir, saveRoot)
		return preBak, fmt.Errorf("swap restored save into place: %w", err)
	}
	_ = os.RemoveAll(oldDir)
	return preBak, nil
}

// Prune removes oldest regular snapshot directories beyond keepCount (preserving prerollback_* dirs).
func Prune(instanceBackupRoot string, keepCount int) (int, error) {
	if keepCount <= 0 {
		return 0, nil
	}
	entries, err := os.ReadDir(instanceBackupRoot)
	if err != nil {
		return 0, err
	}
	var regular []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), "prerollback_") {
			continue
		}
		regular = append(regular, e.Name())
	}
	if len(regular) <= keepCount {
		return 0, nil
	}
	sort.Strings(regular)
	removeCount := len(regular) - keepCount
	for i := 0; i < removeCount; i++ {
		if err := os.RemoveAll(filepath.Join(instanceBackupRoot, regular[i])); err != nil {
			return i, err
		}
	}
	return removeCount, nil
}

func writeZip(dst, saveRoot string) ([]string, int64, error) {
	f, err := os.Create(dst)
	if err != nil {
		return nil, 0, fmt.Errorf("create zip %s: %w", dst, err)
	}
	zw := zip.NewWriter(f)
	worldSet := map[string]bool{}

	walkErr := filepath.WalkDir(saveRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(saveRoot, p)
		if err != nil || rel == "." {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		parts := strings.Split(slashRel, "/")
		if len(parts) > 0 && d.IsDir() && len(parts) == 1 {
			worldSet[parts[0]] = true
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = slashRel
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(w, src)
		_ = src.Close()
		return copyErr
	})
	closeZipErr := zw.Close()
	closeFileErr := f.Close()
	if walkErr != nil {
		return nil, 0, walkErr
	}
	if closeZipErr != nil {
		return nil, 0, closeZipErr
	}
	if closeFileErr != nil {
		return nil, 0, closeFileErr
	}
	fi, err := os.Stat(dst)
	if err != nil {
		return nil, 0, err
	}
	worlds := make([]string, 0, len(worldSet))
	for w := range worldSet {
		worlds = append(worlds, w)
	}
	sort.Strings(worlds)
	return worlds, fi.Size(), nil
}

func extractZipSafe(src, dst string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer func() { _ = zr.Close() }()

	cleanDst := filepath.Clean(dst) + string(os.PathSeparator)
	for _, zf := range zr.File {
		target := filepath.Join(dst, filepath.FromSlash(zf.Name))
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDst) &&
			filepath.Clean(target) != filepath.Clean(dst) {
			return fmt.Errorf("zip entry escapes target dir: %q", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		_ = rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
