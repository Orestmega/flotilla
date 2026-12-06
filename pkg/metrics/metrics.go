// Package metrics keeps recent CPU and memory usage of pods and nodes in
// memory. Agents report samples every few seconds; the dashboard draws
// charts from them and the autoscaler makes decisions with them.
package metrics

import (
	"sort"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

const (
	// Interval is how often agents report.
	Interval = 5 * time.Second
	// retention is how much history is kept per series.
	retention = 30 * time.Minute
	// fresh is how old the latest sample may be to count as current.
	fresh = 3 * Interval
)

type series struct {
	points []api.MetricPoint
}

func (s *series) add(p api.MetricPoint) {
	s.points = append(s.points, p)
	cutoff := p.Time - int64(retention.Seconds())
	i := 0
	for i < len(s.points) && s.points[i].Time < cutoff {
		i++
	}
	if i > 0 {
		s.points = append(s.points[:0:0], s.points[i:]...)
	}
}

func (s *series) latest(now time.Time) (api.MetricPoint, bool) {
	if len(s.points) == 0 {
		return api.MetricPoint{}, false
	}
	p := s.points[len(s.points)-1]
	return p, now.Unix()-p.Time <= int64(fresh.Seconds())
}

// Store holds the metric series.
type Store struct {
	mu    sync.RWMutex
	pods  map[string]*series
	nodes map[string]*series
	now   func() time.Time
}

// NewStore creates an empty store.
func NewStore() *Store {
	return &Store{pods: map[string]*series{}, nodes: map[string]*series{}, now: time.Now}
}

// Record stores a report from an agent.
func (s *Store) Record(r api.MetricsReport) {
	now := s.now()
	t := now.Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	get := func(m map[string]*series, k string) *series {
		if m[k] == nil {
			m[k] = &series{}
		}
		return m[k]
	}
	if r.Node != "" {
		get(s.nodes, r.Node).add(api.MetricPoint{Time: t, CPU: r.NodeUsed.CPU, Memory: r.NodeUsed.Memory})
	}
	for name, u := range r.Pods {
		get(s.pods, name).add(api.MetricPoint{Time: t, CPU: u.CPU, Memory: u.Memory})
	}
	// forget series that stopped reporting long ago
	for _, m := range []map[string]*series{s.pods, s.nodes} {
		for k, sr := range m {
			if p, _ := sr.latest(now); now.Unix()-p.Time > int64(retention.Seconds()) {
				delete(m, k)
			}
		}
	}
}

// PodUsage returns the current usage of a pod.
func (s *Store) PodUsage(name string) (api.Usage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sr := s.pods[name]; sr != nil {
		if p, ok := sr.latest(s.now()); ok {
			return api.Usage{CPU: p.CPU, Memory: p.Memory}, true
		}
	}
	return api.Usage{}, false
}

// Latest returns the current usage of every pod and node with fresh data.
func (s *Store) Latest() (pods, nodes map[string]api.Usage) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now()
	pods, nodes = map[string]api.Usage{}, map[string]api.Usage{}
	for k, sr := range s.pods {
		if p, ok := sr.latest(now); ok {
			pods[k] = api.Usage{CPU: p.CPU, Memory: p.Memory}
		}
	}
	for k, sr := range s.nodes {
		if p, ok := sr.latest(now); ok {
			nodes[k] = api.Usage{CPU: p.CPU, Memory: p.Memory}
		}
	}
	return pods, nodes
}

// PodSeries returns the history of one pod.
func (s *Store) PodSeries(name string) []api.MetricPoint { return s.copy(s.pods, name) }

// NodeSeries returns the history of one node.
func (s *Store) NodeSeries(name string) []api.MetricPoint { return s.copy(s.nodes, name) }

func (s *Store) copy(m map[string]*series, name string) []api.MetricPoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sr := m[name]; sr != nil {
		return append([]api.MetricPoint(nil), sr.points...)
	}
	return []api.MetricPoint{}
}

// SumPods returns the summed history of several pods (e.g. all instances of
// an app), aligned to the reporting interval.
func (s *Store) SumPods(names []string) []api.MetricPoint {
	return s.sum(s.pods, names)
}

// SumNodes returns the summed history of several nodes (the whole cluster).
func (s *Store) SumNodes(names []string) []api.MetricPoint {
	return s.sum(s.nodes, names)
}

func (s *Store) sum(m map[string]*series, names []string) []api.MetricPoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	step := int64(Interval.Seconds())
	buckets := map[int64]*api.MetricPoint{}
	for _, n := range names {
		sr := m[n]
		if sr == nil {
			continue
		}
		for _, p := range sr.points {
			b := p.Time / step * step
			acc := buckets[b]
			if acc == nil {
				acc = &api.MetricPoint{Time: b}
				buckets[b] = acc
			}
			acc.CPU += p.CPU
			acc.Memory += p.Memory
		}
	}
	out := make([]api.MetricPoint, 0, len(buckets))
	for _, p := range buckets {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time < out[j].Time })
	return out
}
