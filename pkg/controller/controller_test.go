package controller_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/scheduler"
	"github.com/Orestmega/flotilla/pkg/store"
)

// harness drives all control-plane loops synchronously and simulates
// agents ("kubelets") that start pods and finish graceful deletions.
type harness struct {
	t     *testing.T
	s     *store.BoltStore
	rec   *events.Recorder
	now   time.Time
	rs    *controller.ReplicaSetController
	dep   *controller.DeploymentController
	gc    *controller.GarbageCollector
	nodes *controller.NodeLifecycleController
	sched *scheduler.Scheduler
	// readyDelay is the number of steps a running pod needs to become ready.
	readyDelay int
	age        map[string]int
	deadNodes  map[string]bool
}

func newHarness(t *testing.T, nodeNames ...string) *harness {
	t.Helper()
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rec := events.NewRecorder(100)
	h := &harness{t: t, s: s, rec: rec, now: time.Now(), age: map[string]int{}, deadNodes: map[string]bool{}}
	clock := func() time.Time { return h.now }
	h.rs = &controller.ReplicaSetController{Store: s, Recorder: rec, Log: log}
	h.dep = &controller.DeploymentController{Store: s, Recorder: rec, Log: log}
	h.gc = &controller.GarbageCollector{Store: s, Recorder: rec, Log: log, StuckTimeout: time.Minute, Now: clock}
	h.nodes = &controller.NodeLifecycleController{Store: s, Recorder: rec, Log: log,
		GracePeriod: 10 * time.Second, EvictionTimeout: 20 * time.Second, Now: clock}
	h.sched = &scheduler.Scheduler{Store: s, Recorder: rec, Log: log}
	for _, n := range nodeNames {
		node := &api.Node{
			Metadata: api.ObjectMeta{Name: n},
			Status: api.NodeStatus{State: api.NodeReady, HostIP: "127.0.0.1", LastHeartbeat: h.now,
				Capacity: api.ResourceList{CPU: 8000, Memory: 16 << 30}},
		}
		if err := s.Create(node); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// step runs one pass of every loop plus the simulated agents.
func (h *harness) step() {
	ctx := context.Background()
	h.dep.ReconcileAll(ctx)
	h.rs.ReconcileAll(ctx)
	h.sched.ScheduleAll(ctx)
	h.kubelets()
	h.nodes.ReconcileAll(ctx)
	h.gc.ReconcileAll(ctx)
}

// kubelets simulates the agents of all live nodes.
func (h *harness) kubelets() {
	pods, err := store.List[api.Pod](h.s)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, p := range pods {
		if p.Spec.NodeName == "" || h.deadNodes[p.Spec.NodeName] {
			continue
		}
		name := p.Metadata.Name
		if p.IsTerminating() {
			_ = store.IgnoreNotFound(h.s.Delete(api.KindPod, name))
			continue
		}
		h.age[name]++
		ready := h.age[name] > h.readyDelay
		if p.Status.Phase == api.PodRunning && p.Status.Ready == ready {
			continue
		}
		_, _ = store.Mutate[api.Pod](h.s, name, func(p *api.Pod) error {
			p.Status.Phase, p.Status.Ready, p.Status.HostIP = api.PodRunning, ready, "127.0.0.1"
			return nil
		})
	}
	// heartbeats
	nodes, _ := store.List[api.Node](h.s)
	for _, n := range nodes {
		if h.deadNodes[n.Metadata.Name] {
			continue
		}
		_, _ = store.Mutate[api.Node](h.s, n.Metadata.Name, func(n *api.Node) error {
			n.Status.LastHeartbeat = h.now
			n.Status.State = api.NodeReady
			return nil
		})
	}
}

// converge steps until the deployment is fully rolled out, calling check
// after every step.
func (h *harness) converge(name string, check func()) *api.Deployment {
	h.t.Helper()
	for i := 0; i < 200; i++ {
		h.step()
		if check != nil {
			check()
		}
		d, err := store.Get[api.Deployment](h.s, name)
		if err != nil {
			h.t.Fatal(err)
		}
		if d.RolloutComplete() && h.terminatingPods() == 0 {
			return d
		}
	}
	d, _ := store.Get[api.Deployment](h.s, name)
	h.t.Fatalf("deployment %s did not converge: %+v", name, d.Status)
	return nil
}

func (h *harness) terminatingPods() int {
	pods, _ := store.List[api.Pod](h.s)
	n := 0
	for _, p := range pods {
		if p.IsTerminating() {
			n++
		}
	}
	return n
}

func (h *harness) createDeployment(name string, replicas int, mutate func(*api.Deployment)) {
	h.t.Helper()
	d := &api.Deployment{
		Metadata: api.ObjectMeta{Name: name},
		Spec: api.DeploymentSpec{
			Replicas: &replicas,
			Template: api.PodTemplate{Spec: api.PodSpec{
				Command: []string{"app"},
				Env:     []api.EnvVar{{Name: "VERSION", Value: "v1"}},
				Ports:   []api.PortSpec{{Name: "http"}},
			}},
		},
	}
	if mutate != nil {
		mutate(d)
	}
	api.SetDefaults(d)
	if err := api.Validate(d); err != nil {
		h.t.Fatal(err)
	}
	if err := h.s.Create(d); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) updateDeployment(name string, fn func(*api.Deployment)) {
	h.t.Helper()
	_, err := store.Mutate[api.Deployment](h.s, name, func(d *api.Deployment) error {
		fn(d)
		d.Metadata.Generation++
		return nil
	})
	if err != nil {
		h.t.Fatal(err)
	}
}

type podCounts struct {
	active, ready int
	byHash        map[string]int
}

func (h *harness) countPods() podCounts {
	pods, _ := store.List[api.Pod](h.s)
	c := podCounts{byHash: map[string]int{}}
	for _, p := range pods {
		if !p.IsActive() {
			continue
		}
		c.active++
		if p.IsReady() {
			c.ready++
		}
		c.byHash[p.Metadata.Labels[api.LabelPodTemplateHash]]++
	}
	return c
}

func (h *harness) replicaSets(deployment string) []*api.ReplicaSet {
	rss, _ := store.List[api.ReplicaSet](h.s)
	var out []*api.ReplicaSet
	for _, rs := range rss {
		if ref := rs.Metadata.Owner(api.KindDeployment); ref != nil && ref.Name == deployment {
			out = append(out, rs)
		}
	}
	return out
}

// ---------------------------------------------------------------- tests

func TestDeploymentCreatesReplicas(t *testing.T) {
	h := newHarness(t, "n1", "n2")
	h.createDeployment("web", 3, nil)
	d := h.converge("web", nil)
	if d.Status.ReadyReplicas != 3 || d.Status.Revision != 1 || d.Status.Phase != "Complete" {
		t.Fatalf("unexpected status %+v", d.Status)
	}
	if c := h.countPods(); c.active != 3 || c.ready != 3 {
		t.Fatalf("pods: %+v", c)
	}
	if n := len(h.replicaSets("web")); n != 1 {
		t.Fatalf("expected 1 replica set, got %d", n)
	}
}

func TestRollingUpdateRespectsSurgeAndAvailability(t *testing.T) {
	h := newHarness(t, "n1", "n2", "n3")
	h.readyDelay = 2 // new pods take a while to become ready
	const replicas = 4
	h.createDeployment("web", replicas, func(d *api.Deployment) {
		d.Spec.Strategy.RollingUpdate = &api.RollingUpdate{MaxSurge: "1", MaxUnavailable: "1"}
	})
	h.converge("web", nil)

	h.updateDeployment("web", func(d *api.Deployment) { d.Spec.Template.Spec.Env[0].Value = "v2" })
	d := h.converge("web", func() {
		c := h.countPods()
		if c.ready < replicas-1 {
			t.Fatalf("availability violated: %d ready pods, want >= %d", c.ready, replicas-1)
		}
		total := 0
		for _, rs := range h.replicaSets("web") {
			total += rs.Spec.Replicas
		}
		if total > replicas+1 {
			t.Fatalf("surge violated: %d replicas requested, want <= %d", total, replicas+1)
		}
	})
	if d.Status.Revision != 2 {
		t.Fatalf("revision = %d, want 2", d.Status.Revision)
	}
	c := h.countPods()
	if len(c.byHash) != 1 || c.active != replicas {
		t.Fatalf("old pods still running: %+v", c)
	}
	for _, rs := range h.replicaSets("web") {
		if api.Revision(rs) == 1 && rs.Spec.Replicas != 0 {
			t.Fatalf("old replica set not scaled down: %d", rs.Spec.Replicas)
		}
	}
}

// Every crash used to end with "rollout complete" once the app was back, in
// the list of events and as a notification.
func TestRolloutIsAnnouncedOncePerRevision(t *testing.T) {
	h := newHarness(t, "n1")
	var said []string
	h.rec.OnEvent(func(e api.Event) {
		if e.Reason == "RolloutComplete" {
			said = append(said, e.Message)
		}
	})
	want := func(when string, messages ...string) {
		t.Helper()
		if !slices.Equal(said, messages) {
			t.Fatalf("%s: announced %q, want %q", when, said, messages)
		}
	}
	replicas := func(n int) {
		h.updateDeployment("web", func(d *api.Deployment) { d.Spec.Replicas = &n })
		h.converge("web", nil)
	}
	v1, v2 := "Revision 1 is available (2/2 ready)", "Revision 2 is available (1/1 ready)"

	h.createDeployment("web", 2, nil)
	h.converge("web", nil)
	want("created", v1)

	h.readyDelay = 1000 // no pod is ready any more, as if the app had crashed
	for range 3 {       // the news goes from pod to replica set to deployment
		h.step()
	}
	if d, _ := store.Get[api.Deployment](h.s, "web"); d.Status.ReadyReplicas != 0 {
		t.Fatalf("the crash went unnoticed: %+v", d.Status)
	}
	h.readyDelay = 0
	h.converge("web", nil)
	want("after a crash", v1)

	replicas(3)
	replicas(0)
	want("scaled", v1)

	h.updateDeployment("web", func(d *api.Deployment) { d.Spec.Template.Spec.Env[0].Value = "v2" })
	h.converge("web", nil)
	want("changed while it is stopped", v1)
	replicas(1)
	want("started with the change", v1, v2)
}

func TestRollbackReusesOldReplicaSet(t *testing.T) {
	h := newHarness(t, "n1")
	h.createDeployment("web", 2, nil)
	h.converge("web", nil)
	v1, _ := store.Get[api.Deployment](h.s, "web")

	h.updateDeployment("web", func(d *api.Deployment) { d.Spec.Template.Spec.Env[0].Value = "v2" })
	h.converge("web", nil)

	// what the API server's rollback endpoint does: restore the old template
	h.updateDeployment("web", func(d *api.Deployment) { d.Spec.Template = v1.Spec.Template })
	d := h.converge("web", nil)

	if d.Status.Revision != 3 {
		t.Fatalf("revision = %d, want 3", d.Status.Revision)
	}
	if n := len(h.replicaSets("web")); n != 2 {
		t.Fatalf("expected the v1 replica set to be reused, got %d replica sets", n)
	}
}

func TestRecreateNeverMixesVersions(t *testing.T) {
	h := newHarness(t, "n1", "n2")
	h.createDeployment("db", 3, func(d *api.Deployment) { d.Spec.Strategy.Type = api.RecreateStrategy })
	h.converge("db", nil)
	h.updateDeployment("db", func(d *api.Deployment) { d.Spec.Template.Spec.Env[0].Value = "v2" })
	h.converge("db", func() {
		pods, _ := store.List[api.Pod](h.s)
		hashes := map[string]bool{}
		for _, p := range pods { // terminating pods are still running processes
			if p.Spec.NodeName != "" && p.Status.Phase == api.PodRunning {
				hashes[p.Metadata.Labels[api.LabelPodTemplateHash]] = true
			}
		}
		if len(hashes) > 1 {
			t.Fatal("old and new versions running at the same time")
		}
	})
}

func TestScaleUpAndDown(t *testing.T) {
	h := newHarness(t, "n1")
	h.createDeployment("web", 2, nil)
	h.converge("web", nil)
	h.updateDeployment("web", func(d *api.Deployment) { n := 5; d.Spec.Replicas = &n })
	h.converge("web", nil)
	if c := h.countPods(); c.active != 5 {
		t.Fatalf("scale up: %d pods", c.active)
	}
	h.updateDeployment("web", func(d *api.Deployment) { n := 1; d.Spec.Replicas = &n })
	h.converge("web", nil)
	if c := h.countPods(); c.active != 1 {
		t.Fatalf("scale down: %d pods", c.active)
	}
}

func TestReplicaSetReplacesFailedPods(t *testing.T) {
	h := newHarness(t, "n1")
	h.createDeployment("job", 1, nil)
	h.converge("job", nil)
	pods, _ := store.List[api.Pod](h.s)
	failed := pods[0].Metadata.Name
	_, _ = store.Mutate[api.Pod](h.s, failed, func(p *api.Pod) error {
		p.Status.Phase = api.PodFailed
		return nil
	})
	h.converge("job", nil)
	pods, _ = store.List[api.Pod](h.s)
	if len(pods) != 1 || pods[0].Metadata.Name == failed {
		t.Fatalf("failed pod was not replaced: %v", pods)
	}
}

func TestDeadNodePodsAreRescheduled(t *testing.T) {
	h := newHarness(t, "n1", "n2")
	h.createDeployment("web", 4, nil)
	h.converge("web", nil)

	h.deadNodes["n1"] = true
	for i := 0; i < 8; i++ { // 8 x 5s > grace (10s) + eviction timeout (20s)
		h.now = h.now.Add(5 * time.Second)
		h.step()
	}
	n1, _ := store.Get[api.Node](h.s, "n1")
	if n1.IsReady() {
		t.Fatal("node n1 should be NotReady")
	}
	h.converge("web", nil)
	pods, _ := store.List[api.Pod](h.s)
	for _, p := range pods {
		if p.Spec.NodeName != "n2" {
			t.Fatalf("pod %s still on %s", p.Metadata.Name, p.Spec.NodeName)
		}
	}
	if len(pods) != 4 {
		t.Fatalf("expected 4 pods on n2, got %d", len(pods))
	}
}

func TestCascadingDelete(t *testing.T) {
	h := newHarness(t, "n1")
	h.createDeployment("web", 2, nil)
	h.converge("web", nil)
	if err := h.s.Delete(api.KindDeployment, "web"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		h.step()
	}
	rss, _ := store.List[api.ReplicaSet](h.s)
	pods, _ := store.List[api.Pod](h.s)
	if len(rss) != 0 || len(pods) != 0 {
		t.Fatalf("leftovers after delete: %d replica sets, %d pods", len(rss), len(pods))
	}
}

func TestEndpointsExcludePodsOnNotReadyNodes(t *testing.T) {
	h := newHarness(t, "n1", "n2")
	h.createDeployment("web", 4, nil)
	h.converge("web", nil)
	svc := &api.Service{Metadata: api.ObjectMeta{Name: "web"}, Spec: api.ServiceSpec{
		Selector: map[string]string{"app": "web"}, Ports: []api.ServicePort{{Name: "http", Port: 80, TargetPort: "http"}}}}
	if err := h.s.Create(svc); err != nil {
		t.Fatal(err)
	}
	// give every pod a port so it qualifies as an endpoint
	pods, _ := store.List[api.Pod](h.s)
	for _, p := range pods {
		_, _ = store.Mutate[api.Pod](h.s, p.Metadata.Name, func(p *api.Pod) error {
			p.Status.Ports = map[string]int{"http": 20000}
			return nil
		})
	}
	eps := &controller.EndpointsController{Store: h.s, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	endpointNodes := func() map[string]int {
		eps.ReconcileAll(context.Background())
		got, _ := store.Get[api.Service](h.s, "web")
		out := map[string]int{}
		for _, e := range got.Status.Endpoints {
			out[e.Node]++
		}
		return out
	}
	if n := endpointNodes(); n["n1"] == 0 || n["n2"] == 0 {
		t.Fatalf("expected endpoints on both nodes: %v", n)
	}

	// n1 stops heartbeating: past the grace period, but before eviction.
	h.deadNodes["n1"] = true
	for range 3 {
		h.now = h.now.Add(5 * time.Second)
		h.nodes.ReconcileAll(context.Background())
	}
	h.kubelets()
	h.nodes.ReconcileAll(context.Background())
	if n := endpointNodes(); n["n1"] != 0 || n["n2"] == 0 {
		t.Fatalf("pods on NotReady node still receive traffic: %v", n)
	}
}

func TestComputeEndpoints(t *testing.T) {
	svc := &api.Service{Spec: api.ServiceSpec{
		Selector: map[string]string{"app": "web"},
		Ports:    []api.ServicePort{{Name: "http", Port: 80, TargetPort: "http"}},
	}}
	mk := func(name string, ready bool, labels map[string]string) *api.Pod {
		return &api.Pod{
			Metadata: api.ObjectMeta{Name: name, Labels: labels},
			Spec:     api.PodSpec{NodeName: "n1", Ports: []api.PortSpec{{Name: "http"}}},
			Status:   api.PodStatus{Phase: api.PodRunning, Ready: ready, HostIP: "10.0.0.1", Ports: map[string]int{"http": 20001}},
		}
	}
	pods := []*api.Pod{
		mk("ready", true, map[string]string{"app": "web"}),
		mk("not-ready", false, map[string]string{"app": "web"}),
		mk("other-app", true, map[string]string{"app": "db"}),
	}
	eps := controller.ComputeEndpoints(svc, pods)
	if len(eps) != 1 || eps[0].Pod != "ready" || eps[0].Addresses["http"] != "10.0.0.1:20001" {
		t.Fatalf("unexpected endpoints %+v", eps)
	}
}
