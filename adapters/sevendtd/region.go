package sevendtd

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

const (
	SectorSize     = 4096
	MinRegionSize  = 8192
	IndexTableOff  = 4096
	IndexSlotCount = 1024
	FirstDataSec   = 3
)

var (
	RegionMagic  = [4]byte{0x37, 0x72, 0x67, 0x01} // "7rg\x01"
	ChunkTagTTC  = [4]byte{0x74, 0x74, 0x63, 0x00} // "ttc\x00"
	allZero4092  = make([]byte, SectorSize-4)
)

type RegionReport struct {
	Path        string
	Name        string
	Size        int64
	SizeAligned bool
	MagicOK     bool
	ValidChunks int
	BadSlots    []int
}

func (r RegionReport) Healthy() bool {
	return r.Size >= MinRegionSize && r.SizeAligned && r.MagicOK && len(r.BadSlots) == 0
}

type RepairResult struct {
	Report     RegionReport
	Action     string // none | restored_early | l1_repaired | unrecoverable
	BackupPath string
	SourcePath string
}

// InspectRegion validates a 7 Days to Die .7rg file header and sector index table.
func InspectRegion(path string) (RegionReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RegionReport{}, fmt.Errorf("read region %s: %w", path, err)
	}
	return InspectRegionBytes(path, data), nil
}

func InspectRegionBytes(path string, data []byte) RegionReport {
	rep := RegionReport{
		Path:        path,
		Name:        filepath.Base(path),
		Size:        int64(len(data)),
		SizeAligned: len(data)%SectorSize == 0,
	}
	if len(data) < MinRegionSize {
		return rep
	}
	rep.MagicOK = bytes.Equal(data[0:4], RegionMagic[:])

	for i := 0; i < IndexSlotCount; i++ {
		v := binary.LittleEndian.Uint32(data[IndexTableOff+i*4 : IndexTableOff+(i+1)*4])
		if v == 0 {
			continue
		}
		secIdx := int(v & 0xFFFFFF)
		off := int64(secIdx) * SectorSize
		if secIdx < FirstDataSec || off+20 > int64(len(data)) {
			rep.BadSlots = append(rep.BadSlots, i)
			continue
		}
		if !bytes.Equal(data[off+16:off+20], ChunkTagTTC[:]) {
			rep.BadSlots = append(rep.BadSlots, i)
			continue
		}
		rep.ValidChunks++
	}
	return rep
}

// RepairRegion backs up a damaged .7rg, tries restoring a valid early-warning snapshot (>=90% size),
// and falls back to L1 header+bad-pointer repair. It never deletes a region file automatically.
func RepairRegion(regionPath, earlyDir, quarantineDir string, now time.Time) (RepairResult, error) {
	data, err := os.ReadFile(regionPath)
	if err != nil {
		return RepairResult{}, fmt.Errorf("read region %s: %w", regionPath, err)
	}
	rep := InspectRegionBytes(regionPath, data)
	if rep.Healthy() {
		return RepairResult{Report: rep, Action: "none"}, nil
	}
	if len(data) < MinRegionSize {
		return RepairResult{Report: rep, Action: "unrecoverable"}, nil
	}

	if err := os.MkdirAll(quarantineDir, 0o750); err != nil {
		return RepairResult{}, fmt.Errorf("mkdir quarantine %s: %w", quarantineDir, err)
	}
	ts := config.FormatUTCTimestamp(now)
	bakPath := filepath.Join(quarantineDir, fmt.Sprintf("%s.%s.broken.bak", rep.Name, ts))
	if err := os.WriteFile(bakPath, data, 0o640); err != nil {
		return RepairResult{}, fmt.Errorf("write broken backup %s: %w", bakPath, err)
	}

	if snapPath := findBestEarlySnapshot(earlyDir, rep.Name, int64(len(data))); snapPath != "" {
		snapData, err := os.ReadFile(snapPath)
		if err == nil {
			if err := writeFileAtomic(regionPath, snapData); err != nil {
				return RepairResult{}, err
			}
			return RepairResult{
				Report:     rep,
				Action:     "restored_early",
				BackupPath: bakPath,
				SourcePath: snapPath,
			}, nil
		}
	}

	// L1 conservative repair: restore sector 0 magic + zero rest of sector 0, clear bad index slots only.
	repaired := append([]byte(nil), data...)
	copy(repaired[0:4], RegionMagic[:])
	copy(repaired[4:SectorSize], allZero4092)
	for _, slot := range rep.BadSlots {
		binary.LittleEndian.PutUint32(repaired[IndexTableOff+slot*4:IndexTableOff+(slot+1)*4], 0)
	}
	if err := writeFileAtomic(regionPath, repaired); err != nil {
		return RepairResult{}, err
	}
	return RepairResult{
		Report:     rep,
		Action:     "l1_repaired",
		BackupPath: bakPath,
	}, nil
}

func findBestEarlySnapshot(earlyDir, regionName string, corruptSize int64) string {
	if earlyDir == "" {
		return ""
	}
	matches, err := filepath.Glob(filepath.Join(earlyDir, regionName+".*.early.bak"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	// Timestamped filenames sort chronologically; inspect newest first.
	sort.Sort(sort.Reverse(sort.StringSlice(matches)))
	minSize := corruptSize * 9 / 10
	for _, p := range matches {
		rep, err := InspectRegion(p)
		if err != nil {
			continue
		}
		if rep.Healthy() && rep.Size >= minSize {
			return p
		}
	}
	return ""
}

// QuarantineErrorBackups moves 7dtd error_backup_* files out of Region/ to prevent startup spam.
func QuarantineErrorBackups(regionDir, quarantineDir string) (int, error) {
	matches, err := filepath.Glob(filepath.Join(regionDir, "error_backup_*"))
	if err != nil {
		return 0, err
	}
	if len(matches) == 0 {
		return 0, nil
	}
	if err := os.MkdirAll(quarantineDir, 0o750); err != nil {
		return 0, fmt.Errorf("mkdir quarantine %s: %w", quarantineDir, err)
	}
	moved := 0
	for _, src := range matches {
		info, err := os.Stat(src)
		if err != nil || info.IsDir() {
			continue
		}
		dst := filepath.Join(quarantineDir, filepath.Base(src))
		if err := moveFile(src, dst); err != nil {
			return moved, fmt.Errorf("move %s to %s: %w", src, dst, err)
		}
		moved++
	}
	return moved, nil
}

func InspectRegionDir(regionDir string) ([]RegionReport, error) {
	entries, err := os.ReadDir(regionDir)
	if err != nil {
		return nil, fmt.Errorf("read region dir %s: %w", regionDir, err)
	}
	var out []RegionReport
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".7rg") {
			continue
		}
		rep, err := InspectRegion(filepath.Join(regionDir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, rep)
	}
	return out, nil
}

func writeFileAtomic(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".7rg-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-device fallback (e.g. C: saves -> D: quarantine).
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		_ = in.Close()
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = in.Close()
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	_ = in.Close()
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return os.Remove(src)
}
