//go:build windows

package server

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	modPsapi                 = syscall.NewLazyDLL("psapi.dll")
	procGetProcessMemoryInfo = modPsapi.NewProc("GetProcessMemoryInfo")
)

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

const (
	processQueryLimitedInformation = 0x1000
	processVMRead                  = 0x0010
)

func processRSSMB(pid int) (int, error) {
	if pid <= 0 {
		return 0, fmt.Errorf("invalid pid %d", pid)
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation|processVMRead, false, uint32(pid))
	if err != nil {
		// Fall back to query-limited-information only when VM_READ is restricted.
		h, err = syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
		if err != nil {
			return 0, fmt.Errorf("open process %d: %w", pid, err)
		}
	}
	defer func() { _ = syscall.CloseHandle(h) }()

	var mem processMemoryCounters
	mem.CB = uint32(unsafe.Sizeof(mem))
	r1, _, callErr := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mem)), uintptr(mem.CB))
	if r1 == 0 {
		return 0, fmt.Errorf("GetProcessMemoryInfo pid %d: %w", pid, callErr)
	}
	return int(mem.WorkingSetSize / (1024 * 1024)), nil
}
