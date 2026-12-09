//go:build windows

package agent

import (
	"context"
	"unsafe"

	"github.com/shirou/gopsutil/v4/process"
	"golang.org/x/sys/windows"
)

// processMemoryCountersEx2 is PROCESS_MEMORY_COUNTERS_EX2 (Windows 10 1809+).
type processMemoryCountersEx2 struct {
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
	PrivateUsage               uintptr
	PrivateWorkingSetSize      uintptr
	SharedCommitUsage          uint64
}

var procGetProcessMemoryInfo = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

// privateMemory is the memory only this process uses (its private working
// set), the number Task Manager shows. The plain working set also counts
// system libraries shared by every process, which made each instance look
// several times bigger than it is.
func privateMemory(ctx context.Context, p *process.Process) uint64 {
	if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.Pid)); err == nil {
		defer func() { _ = windows.CloseHandle(h) }()
		var c processMemoryCountersEx2
		c.CB = uint32(unsafe.Sizeof(c))
		if ok, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.CB)); ok != 0 && c.PrivateWorkingSetSize > 0 {
			return uint64(c.PrivateWorkingSetSize)
		}
	}
	if m, err := p.MemoryInfoWithContext(ctx); err == nil { // older Windows
		return m.RSS
	}
	return 0
}
