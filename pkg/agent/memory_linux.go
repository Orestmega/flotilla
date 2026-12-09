//go:build linux

package agent

import "github.com/shirou/gopsutil/v4/process"

func sharedOf(ex *process.MemoryInfoExStat) uint64 { return ex.Shared }
