package agent

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"

	"github.com/Orestmega/flotilla/pkg/api"
)

const metricsInterval = 5 * time.Second

// cpuSample remembers the CPU time of a process tree at a point in time.
type cpuSample struct {
	seconds float64
	at      time.Time
}

type sampler struct {
	last map[int32]cpuSample // by root pid
}

// treeUsage sums CPU seconds and private memory of a process and its children.
func treeUsage(ctx context.Context, pid int32) (cpuSeconds float64, rss uint64, err error) {
	p, err := process.NewProcessWithContext(ctx, pid)
	if err != nil {
		return 0, 0, err
	}
	seen := map[int32]bool{}
	var walk func(p *process.Process, depth int)
	walk = func(p *process.Process, depth int) {
		if seen[p.Pid] || depth > 8 {
			return
		}
		seen[p.Pid] = true
		if t, err := p.TimesWithContext(ctx); err == nil {
			cpuSeconds += t.User + t.System
		}
		rss += privateMemory(ctx, p)
		if children, err := p.ChildrenWithContext(ctx); err == nil {
			for _, c := range children {
				if !olderThan(ctx, c, p) {
					walk(c, depth+1)
				}
			}
		}
	}
	walk(p, 0)
	return cpuSeconds, rss, nil
}

// olderThan tells that a process cannot be a child of the other one, because
// it was there first. Windows never forgets the number of a parent, but gives
// it to a new process when the parent has ended. An app with such a number
// would seem to have started the programs of a stranger, and could be stopped
// for the memory that they use.
func olderThan(ctx context.Context, child, parent *process.Process) bool {
	c, err := child.CreateTimeWithContext(ctx)
	if err != nil {
		return false
	}
	p, err := parent.CreateTimeWithContext(ctx)
	return err == nil && c < p
}

// metricsLoop samples resource usage, enforces the limits of memory and logs,
// and reports the usage to the control plane.
func (a *Agent) metricsLoop(ctx context.Context) {
	s := &sampler{last: map[int32]cpuSample{}}
	_, _ = cpu.PercentWithContext(ctx, 0, false) // prime the node CPU counter
	ticker := time.NewTicker(metricsInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		a.trimLogs()
		report := a.sample(ctx, s)
		if err := a.client.Do(ctx, http.MethodPost, "/api/v1/metrics", report, nil); err != nil && ctx.Err() == nil {
			a.log.Debug("report metrics failed", "err", err)
		}
	}
}

func (a *Agent) sample(ctx context.Context, s *sampler) api.MetricsReport {
	report := api.MetricsReport{Node: a.cfg.NodeName, Pods: map[string]api.Usage{}}
	if pct, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(pct) > 0 {
		report.NodeUsed.CPU = api.CPU(pct[0] / 100 * float64(runtime.NumCPU()) * 1000)
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		report.NodeUsed.Memory = api.Memory(vm.Used)
	}

	a.mu.Lock()
	workers := make([]*podWorker, 0, len(a.workers))
	for _, w := range a.workers {
		if !w.stopping {
			workers = append(workers, w)
		}
	}
	a.mu.Unlock()

	now := time.Now()
	alive := map[int32]bool{}
	for _, w := range workers {
		pid := int32(w.podStatus().PID)
		if pid <= 0 {
			continue
		}
		alive[pid] = true
		secs, rss, err := treeUsage(ctx, pid)
		if err != nil {
			continue
		}
		var millicores api.CPU
		if prev, ok := s.last[pid]; ok {
			if wall := now.Sub(prev.at).Seconds(); wall > 0 && secs >= prev.seconds {
				millicores = api.CPU((secs - prev.seconds) / wall * 1000)
			}
		}
		s.last[pid] = cpuSample{seconds: secs, at: now}
		report.Pods[w.pod.Metadata.Name] = api.Usage{CPU: millicores, Memory: api.Memory(rss)}

		if limit := w.pod.Spec.Resources.Limits.Memory; limit > 0 && api.Memory(rss) > limit {
			w.signalOOM(fmt.Sprintf("memory usage %s exceeded the limit %s", api.Memory(rss).HumanString(), limit.HumanString()))
		}
	}
	for pid := range s.last {
		if !alive[pid] {
			delete(s.last, pid)
		}
	}
	return report
}
