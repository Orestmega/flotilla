package scheduler

import (
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
)

func node(name string, cpu api.CPU, mem api.Memory, labels map[string]string) *api.Node {
	return &api.Node{
		Metadata: api.ObjectMeta{Name: name, Labels: labels},
		Status:   api.NodeStatus{State: api.NodeReady, Capacity: api.ResourceList{CPU: cpu, Memory: mem}},
	}
}

func pod(name, nodeName string, cpu api.CPU, mem api.Memory) *api.Pod {
	return &api.Pod{
		Metadata: api.ObjectMeta{Name: name, UID: name},
		Spec: api.PodSpec{
			NodeName:  nodeName,
			Resources: api.ResourceRequirements{Requests: api.ResourceList{CPU: cpu, Memory: mem}},
		},
	}
}

func TestPickPrefersLeastAllocated(t *testing.T) {
	nodes := []*api.Node{node("a", 2000, 4<<30, nil), node("b", 2000, 4<<30, nil)}
	pods := []*api.Pod{pod("existing", "a", 1500, 1<<30)}
	got, reason := Pick(pod("new", "", 250, 64<<20), nodes, pods)
	if got != "b" {
		t.Fatalf("picked %q (%s), want b", got, reason)
	}
}

func TestPickFiltersAndExplains(t *testing.T) {
	notReady := node("down", 4000, 8<<30, nil)
	notReady.Status.State = api.NodeNotReady
	cordoned := node("cordoned", 4000, 8<<30, nil)
	cordoned.Spec.Unschedulable = true
	nodes := []*api.Node{
		notReady, cordoned,
		node("small", 500, 8<<30, map[string]string{"zone": "a"}),
		node("other-zone", 4000, 8<<30, map[string]string{"zone": "b"}),
	}
	p := pod("new", "", 1000, 64<<20)
	p.Spec.NodeSelector = map[string]string{"zone": "a"}
	got, reason := Pick(p, nodes, nil)
	if got != "" {
		t.Fatalf("expected no node, got %q", got)
	}
	for _, want := range []string{"0/4 nodes are available", "1 insufficient cpu", "1 node(s) not ready", "1 node(s) unschedulable", "1 node(s) didn't match node selector"} {
		if !strings.Contains(reason, want) {
			t.Errorf("reason %q missing %q", reason, want)
		}
	}
}

func TestPickSpreadsReplicas(t *testing.T) {
	nodes := []*api.Node{node("a", 4000, 8<<30, nil), node("b", 4000, 8<<30, nil), node("c", 4000, 8<<30, nil)}
	owner := []api.OwnerReference{{Kind: api.KindReplicaSet, Name: "rs", UID: "rs-uid"}}
	var pods []*api.Pod
	placed := map[string]int{}
	for i := 0; i < 6; i++ {
		p := pod("p"+string(rune('0'+i)), "", 100, 0)
		p.Metadata.OwnerReferences = owner
		n, reason := Pick(p, nodes, pods)
		if n == "" {
			t.Fatal(reason)
		}
		p.Spec.NodeName = n
		pods = append(pods, p)
		placed[n]++
	}
	for _, n := range []string{"a", "b", "c"} {
		if placed[n] != 2 {
			t.Fatalf("uneven spread: %v", placed)
		}
	}
}

func TestPickHostPortConflict(t *testing.T) {
	nodes := []*api.Node{node("a", 4000, 8<<30, nil), node("b", 4000, 8<<30, nil)}
	existing := pod("existing", "a", 0, 0)
	existing.Spec.Ports = []api.PortSpec{{Name: "http", HostPort: 9000}}
	p := pod("new", "", 0, 0)
	p.Spec.Ports = []api.PortSpec{{Name: "http", HostPort: 9000}}
	// a would otherwise win the tie (sorted by name), so b proves the filter works
	if got, _ := Pick(p, nodes, []*api.Pod{existing}); got != "b" {
		t.Fatalf("picked %q, want b", got)
	}
}

func TestPickNoNodes(t *testing.T) {
	if got, reason := Pick(pod("p", "", 0, 0), nil, nil); got != "" || !strings.Contains(reason, "no nodes") {
		t.Fatalf("got %q %q", got, reason)
	}
}
