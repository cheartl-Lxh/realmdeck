package sevendtd

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func makeSyntheticRegion(numDataSectors int) []byte {
	total := (FirstDataSec + numDataSectors) * SectorSize
	buf := make([]byte, total)
	copy(buf[0:4], RegionMagic[:])
	for i := 0; i < numDataSectors; i++ {
		secIdx := uint32(FirstDataSec + i)
		entry := secIdx | (1 << 24)
		binary.LittleEndian.PutUint32(buf[IndexTableOff+i*4:IndexTableOff+(i+1)*4], entry)
		off := int(secIdx) * SectorSize
		copy(buf[off+16:off+20], ChunkTagTTC[:])
	}
	return buf
}

func TestInspectAndL1Repair(t *testing.T) {
	dir := t.TempDir()
	quarantine := filepath.Join(dir, "quarantine")
	regPath := filepath.Join(dir, "r.-3.-3.7rg")

	good := makeSyntheticRegion(4)
	if !InspectRegionBytes(regPath, good).Healthy() {
		t.Fatal("expected synthetic region to be healthy")
	}

	// Simulate real Hermes failure: garbage in sector 0 + one bad pointer (slot 2 -> sector 1).
	corrupt := append([]byte(nil), good...)
	copy(corrupt[0:4], []byte{0xB4, 0x0E, 0x00, 0x00})
	corrupt[16] = 0x74
	binary.LittleEndian.PutUint32(corrupt[IndexTableOff+2*4:IndexTableOff+3*4], 1|(1<<24))
	if err := os.WriteFile(regPath, corrupt, 0o640); err != nil {
		t.Fatal(err)
	}

	rep, err := InspectRegion(regPath)
	if err != nil {
		t.Fatal(err)
	}
	if rep.MagicOK || len(rep.BadSlots) != 1 || rep.BadSlots[0] != 2 || rep.ValidChunks != 3 {
		t.Fatalf("unexpected corrupt report: %+v", rep)
	}

	res, err := RepairRegion(regPath, filepath.Join(dir, "early"), quarantine, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "l1_repaired" {
		t.Fatalf("action=%q, want l1_repaired", res.Action)
	}
	if _, err := os.Stat(res.BackupPath); err != nil {
		t.Fatalf("broken backup missing: %v", err)
	}

	after, err := InspectRegion(regPath)
	if err != nil {
		t.Fatal(err)
	}
	if !after.Healthy() || after.ValidChunks != 3 {
		t.Fatalf("expected healthy after L1 repair, got %+v", after)
	}
	raw, _ := os.ReadFile(regPath)
	if !bytes.Equal(raw[4:SectorSize], make([]byte, SectorSize-4)) {
		t.Fatal("sector 0 trailing bytes were not zeroed")
	}
}

func TestRepairPrefersValidEarlySnapshot(t *testing.T) {
	dir := t.TempDir()
	earlyDir := filepath.Join(dir, "early")
	quarantine := filepath.Join(dir, "quarantine")
	_ = os.MkdirAll(earlyDir, 0o750)

	regPath := filepath.Join(dir, "r.-6.-6.7rg")
	good := makeSyntheticRegion(4)
	corrupt := append([]byte(nil), good...)
	copy(corrupt[0:4], []byte{0x66, 0x03, 0x00, 0x00})
	_ = os.WriteFile(regPath, corrupt, 0o640)

	// Older undersized snapshot (<90%) must be rejected.
	tooSmall := makeSyntheticRegion(1)
	_ = os.WriteFile(filepath.Join(earlyDir, "r.-6.-6.7rg.20261218-130000Z.early.bak"), tooSmall, 0o640)
	// Valid full snapshot must be chosen.
	validSnap := filepath.Join(earlyDir, "r.-6.-6.7rg.20261218-120000Z.early.bak")
	_ = os.WriteFile(validSnap, good, 0o640)

	res, err := RepairRegion(regPath, earlyDir, quarantine, time.Date(2026, 12, 18, 13, 5, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "restored_early" || res.SourcePath != validSnap {
		t.Fatalf("unexpected result: %+v", res)
	}
	after, _ := os.ReadFile(regPath)
	if !bytes.Equal(after, good) {
		t.Fatal("restored file differs from good early snapshot")
	}
}

func TestQuarantineErrorBackups(t *testing.T) {
	dir := t.TempDir()
	regDir := filepath.Join(dir, "Region")
	quarantine := filepath.Join(dir, "salvage")
	_ = os.MkdirAll(regDir, 0o750)
	_ = os.WriteFile(filepath.Join(regDir, "error_backup_-161_-174.comp.bak"), []byte("bak"), 0o640)
	_ = os.WriteFile(filepath.Join(regDir, "r.0.0.7rg"), makeSyntheticRegion(1), 0o640)

	moved, err := QuarantineErrorBackups(regDir, quarantine)
	if err != nil || moved != 1 {
		t.Fatalf("moved=%d err=%v, want 1", moved, err)
	}
	if _, err := os.Stat(filepath.Join(quarantine, "error_backup_-161_-174.comp.bak")); err != nil {
		t.Fatalf("quarantined file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(regDir, "r.0.0.7rg")); err != nil {
		t.Fatalf("normal .7rg should remain: %v", err)
	}
}
