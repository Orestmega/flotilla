//go:build !linux && !windows

package agent

import "github.com/shirou/gopsutil/v4/process"

// sharedOf: macOS does not report shared pages per process; keep RSS.
func sharedOf(*process.MemoryInfoExStat) uint64 { return 0 }
