package metrics

import (
	"reflect"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

// report is what a node says about itself at a moment (seconds).
type report struct {
	at   int64
	node string
	cpu  api.CPU
}

func storeOf(reports ...report) *Store {
	s := NewStore()
	for _, r := range reports {
		s.now = func() time.Time { return time.Unix(r.at, 0) }
		s.Record(api.MetricsReport{Node: r.node, NodeUsed: api.Usage{CPU: r.cpu, Memory: api.Memory(r.cpu)}})
	}
	return s
}

func sums(points []api.MetricPoint) map[int64]int64 {
	out := map[int64]int64{}
	for _, p := range points {
		out[p.Time] = int64(p.CPU)
	}
	return out
}

func TestSum(t *testing.T) {
	tests := []struct {
		name    string
		reports []report
		want    map[int64]int64
	}{
		{"nodes are added up", []report{{100, "a", 1}, {102, "b", 10}, {105, "a", 2}, {107, "b", 20}}, map[int64]int64{100: 11, 105: 22}},
		{"an early report does not count twice", []report{{100, "a", 1}, {102, "b", 10}, {104, "a", 2}, {107, "b", 20}, {110, "a", 3}, {112, "b", 30}}, map[int64]int64{100: 12, 105: 22, 110: 33}},
		{"a late report leaves no dip", []report{{104, "a", 1}, {102, "b", 10}, {107, "b", 20}, {110, "a", 3}, {112, "b", 30}}, map[int64]int64{100: 11, 105: 21, 110: 33}},
		{"the others count while their next report is on its way", []report{{100, "a", 1}, {104, "b", 10}, {105, "a", 2}}, map[int64]int64{100: 11, 105: 12}},
		{"but only for a moment", []report{{100, "a", 1}, {104, "b", 10}, {105, "a", 2}, {110, "a", 3}}, map[int64]int64{100: 11, 105: 12, 110: 3}},
		{"a node that was away is not made up", []report{{100, "a", 1}, {100, "b", 10}, {105, "b", 10}, {110, "b", 10}, {115, "b", 10}, {120, "a", 1}, {120, "b", 10}}, map[int64]int64{100: 11, 105: 10, 110: 10, 115: 10, 120: 11}},
		{"nothing known", nil, map[int64]int64{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sums(storeOf(tt.reports...).SumNodes([]string{"a", "b", "gone"})); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUsageExpires(t *testing.T) {
	s := NewStore()
	at := func(sec int64) { s.now = func() time.Time { return time.Unix(sec, 0) } }
	at(1000)
	s.Record(api.MetricsReport{Node: "pc", Pods: map[string]api.Usage{"web": {CPU: 250, Memory: 5}}})
	if u, ok := s.PodUsage("web"); !ok || u.CPU != 250 {
		t.Fatalf("fresh usage = %v, %v", u, ok)
	}
	at(1000 + int64(fresh.Seconds()) + 1)
	if _, ok := s.PodUsage("web"); ok {
		t.Error("an old sample still counts as current")
	}
	if pods, nodes := s.Latest(); len(pods)+len(nodes) != 0 {
		t.Errorf("Latest() = %v, %v; want nothing", pods, nodes)
	}
	if got := s.PodSeries("web"); len(got) != 1 {
		t.Errorf("the history lost the sample: %v", got)
	}
	at(1000 + int64(retention.Seconds()) + 1)
	s.Record(api.MetricsReport{Node: "pc"})
	if got := s.PodSeries("web"); len(got) != 0 {
		t.Errorf("history older than %s is kept: %v", retention, got)
	}
}
