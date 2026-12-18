package space

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const DefaultMinFreeBytes int64 = 5 * 1024 * 1024 * 1024 // 5 GiB

type Breakdown struct {
	InstancesBytes int64 `json:"instances_bytes"`
	RuntimesBytes  int64 `json:"runtimes_bytes"`
	BackupsBytes   int64 `json:"backups_bytes"`
	LogsBytes      int64 `json:"logs_bytes"`
}

type Report struct {
	DataDir      string    `json:"data_dir"`
	TotalBytes   uint64    `json:"total_bytes"`
	FreeBytes    uint64    `json:"free_bytes"`
	MinFreeBytes uint64    `json:"min_free_bytes"`
	LowSpace     bool      `json:"low_space"`
	Breakdown    Breakdown `json:"breakdown"`
}

// Inspect computes free disk space and directory usage across RealmDeck data subdirectories.
func Inspect(dataDir string, minFreeBytes int64) (Report, error) {
	if minFreeBytes <= 0 {
		minFreeBytes = DefaultMinFreeBytes
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return Report{}, fmt.Errorf("ensure data dir %s: %w", dataDir, err)
	}
	total, free, err := diskUsage(dataDir)
	if err != nil {
		return Report{}, err
	}
	b := Breakdown{
		InstancesBytes: dirSize(filepath.Join(dataDir, "instances")),
		RuntimesBytes:  dirSize(filepath.Join(dataDir, "runtimes")),
		BackupsBytes:   dirSize(filepath.Join(dataDir, "backups")),
		LogsBytes:      dirSize(filepath.Join(dataDir, "logs")),
	}
	return Report{
		DataDir:      dataDir,
		TotalBytes:   total,
		FreeBytes:    free,
		MinFreeBytes: uint64(minFreeBytes),
		LowSpace:     free < uint64(minFreeBytes),
		Breakdown:    b,
	}, nil
}

// EnsureCanStart blocks instance startup when free disk space drops below threshold.
func EnsureCanStart(dataDir string, minFreeBytes int64) error {
	rep, err := Inspect(dataDir, minFreeBytes)
	if err != nil {
		return err
	}
	if rep.LowSpace {
		return fmt.Errorf("low disk space on %s: free=%dMB < threshold=%dMB (clean backups or logs before starting)",
			dataDir, rep.FreeBytes/(1024*1024), rep.MinFreeBytes/(1024*1024))
	}
	return nil
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
