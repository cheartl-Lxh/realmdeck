//go:build windows

package space

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func diskUsage(path string) (total uint64, free uint64, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var freeAvail uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &total, &free); err != nil {
		return 0, 0, fmt.Errorf("GetDiskFreeSpaceEx %s: %w", path, err)
	}
	return total, freeAvail, nil
}
