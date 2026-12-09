//go:build !windows

package agent

import (
	"context"

	"github.com/shirou/gopsutil/v4/process"
)

// privateMemory is the resident memory of a process without the pages it
// shares with others (system libraries), like "top"'s RES minus SHR.
func privateMemory(ctx context.Context, p *process.Process) uint64 {
	m, err := p.MemoryInfoWithContext(ctx)
	if err != nil {
		return 0
	}
	if ex, err := p.MemoryInfoExWithContext(ctx); err == nil {
		if shared := sharedOf(ex); shared > 0 && shared < m.RSS {
			return m.RSS - shared
		}
	}
	return m.RSS
}
