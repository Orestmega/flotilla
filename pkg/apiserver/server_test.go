package apiserver_test

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/apiserver"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

func setup(t *testing.T) (*client.Client, *store.BoltStore) {
	t.Helper()
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(apiserver.New(s, events.NewRecorder(100), slog.New(slog.NewTextHandler(io.Discard, nil)), apiserver.Options{}))
	t.Cleanup(func() {
		srv.Close()
		_ = s.Close()
	})
	return client.New(srv.URL), s
}

func deployment(name string, replicas int) *api.Deployment {
	return &api.Deployment{
		Metadata: api.ObjectMeta{Name: name, Labels: map[string]string{"team": "a"}},
		Spec: api.DeploymentSpec{
			Replicas: &replicas,
			Template: api.PodTemplate{Spec: api.PodSpec{Command: []string{"./app"}}},
		},
	}
}

func TestCreateGetListDelete(t *testing.T) {
	c, _ := setup(t)
	ctx := context.Background()

	var created api.Deployment
	if err := c.Create(ctx, "deployments", deployment("web", 2), &created); err != nil {
		t.Fatal(err)
	}
	if created.Metadata.UID == "" || created.Metadata.Generation != 1 || created.Spec.Selector["app"] != "web" {
		t.Fatalf("server did not set defaults/system fields: %+v", created.Metadata)
	}
	if err := c.Create(ctx, "deployments", deployment("web", 2), nil); !client.IsConflict(err) {
		t.Fatalf("duplicate create: %v", err)
	}
	_ = c.Create(ctx, "deploy", deployment("api", 1), nil) // aliases work too

	var list api.List[api.Deployment]
	if err := c.List(ctx, "deployments", client.ListOptions{LabelSelector: "team=a"}, &list); err != nil || len(list.Items) != 2 {
		t.Fatalf("list: %v %d", err, len(list.Items))
	}
	if list.Items[0].Metadata.Name != "api" {
		t.Fatal("list is not sorted by name")
	}

	if err := c.Delete(ctx, "deployments", "web", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, "deployments", "web", &api.Deployment{}); !client.IsNotFound(err) {
		t.Fatalf("get after delete: %v", err)
	}
}

func TestValidationErrorIs422(t *testing.T) {
	c, _ := setup(t)
	d := deployment("Invalid Name", 1)
	err := c.Create(context.Background(), "deployments", d, nil)
	var ae *client.APIError
	if !asAPIError(err, &ae) || ae.Code != 422 {
		t.Fatalf("expected 422, got %v", err)
	}
}

func asAPIError(err error, target **client.APIError) bool {
	ae, ok := err.(*client.APIError)
	if ok {
		*target = ae
	}
	return ok
}

func TestUpdateSemantics(t *testing.T) {
	c, _ := setup(t)
	ctx := context.Background()
	var d api.Deployment
	_ = c.Create(ctx, "deployments", deployment("web", 1), &d)

	// Spec change bumps the generation and keeps the status.
	n := 3
	d.Spec.Replicas = &n
	d.Status.Replicas = 99 // must be ignored
	var updated api.Deployment
	if err := c.Update(ctx, "deployments", "web", &d, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Metadata.Generation != 2 || updated.Status.Replicas != 0 {
		t.Fatalf("unexpected update result: gen=%d status=%+v", updated.Metadata.Generation, updated.Status)
	}

	// A stale resourceVersion is rejected.
	d.Spec.Replicas = &n
	if err := c.Update(ctx, "deployments", "web", &d, nil); !client.IsConflict(err) {
		t.Fatalf("stale update: %v", err)
	}

	// The selector is immutable.
	updated.Spec.Selector = map[string]string{"app": "other"}
	updated.Spec.Template.Metadata.Labels = map[string]string{"app": "other"}
	if err := c.Update(ctx, "deployments", "web", &updated, nil); err == nil {
		t.Fatal("selector change was accepted")
	}
}

func TestPodGracefulDelete(t *testing.T) {
	c, s := setup(t)
	ctx := context.Background()
	pod := &api.Pod{Metadata: api.ObjectMeta{Name: "p1"}, Spec: api.PodSpec{Command: []string{"x"}}}
	if err := c.Create(ctx, "pods", pod, nil); err != nil {
		t.Fatal(err)
	}
	_, _ = store.Mutate[api.Pod](s, "p1", func(p *api.Pod) error { p.Spec.NodeName = "n1"; return nil })

	if err := c.Delete(ctx, "pods", "p1", false); err != nil {
		t.Fatal(err)
	}
	var got api.Pod
	if err := c.Get(ctx, "pods", "p1", &got); err != nil || !got.IsTerminating() {
		t.Fatalf("scheduled pod should be terminating, got %v %+v", err, got.Metadata)
	}
	if err := c.Delete(ctx, "pods", "p1", true); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, "pods", "p1", &got); !client.IsNotFound(err) {
		t.Fatalf("force delete: %v", err)
	}
}

func TestNodeHeartbeat(t *testing.T) {
	c, _ := setup(t)
	ctx := context.Background()
	node := &api.Node{Metadata: api.ObjectMeta{Name: "n1"}, Status: api.NodeStatus{Capacity: api.ResourceList{CPU: 2000}}}
	if err := c.Create(ctx, "nodes", node, nil); err != nil {
		t.Fatal(err)
	}
	var got api.Node
	if err := c.UpdateStatus(ctx, "nodes", "n1", node, &got); err != nil {
		t.Fatal(err)
	}
	if !got.IsReady() || time.Since(got.Status.LastHeartbeat) > time.Minute || got.Status.Capacity.CPU != 2000 {
		t.Fatalf("heartbeat not applied: %+v", got.Status)
	}
}

func TestNodeMachineTotals(t *testing.T) {
	c, _ := setup(t)
	ctx := context.Background()
	machine := api.ResourceList{CPU: 16000, Memory: 32 << 30}
	node := &api.Node{Metadata: api.ObjectMeta{Name: "n1"}, Status: api.NodeStatus{
		Capacity: api.ResourceList{CPU: 2000, Memory: 4 << 30}, Machine: machine,
	}}
	if err := c.Create(ctx, "nodes", node, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateStatus(ctx, "nodes", "n1", node, nil); err != nil {
		t.Fatal(err)
	}

	// Editing the node (labels, cordon) must not lose what the agent said.
	var got api.Node
	if err := c.Get(ctx, "nodes", "n1", &got); err != nil {
		t.Fatal(err)
	}
	got.Spec.Unschedulable = true
	got.Status = api.NodeStatus{}
	if err := c.Update(ctx, "nodes", "n1", &got, &got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Machine != machine {
		t.Fatalf("machine = %+v after an update, want %+v", got.Status.Machine, machine)
	}

	// The dashboard falls back to the capacity when the field is missing,
	// so an agent that does not know it must leave it out, not send zeros.
	node.Status.Machine = api.ResourceList{}
	var raw struct{ Status map[string]any }
	if err := c.UpdateStatus(ctx, "nodes", "n1", node, &raw); err != nil {
		t.Fatal(err)
	}
	if v, ok := raw.Status["machine"]; ok || raw.Status["capacity"] == nil {
		t.Fatalf("machine = %v (present: %v) in %v", v, ok, raw.Status)
	}

	node.Status.Machine.CPU = -1
	if err := c.UpdateStatus(ctx, "nodes", "n1", node, nil); err == nil {
		t.Error("a negative total was accepted")
	}
}

// The controller labels replica sets with the project of the app. A rollback
// took that label over into the app, so its template was a new one: the old
// version stayed in the history, next to a copy of itself.
func TestRollbackFindsTheOldReplicaSetInAProject(t *testing.T) {
	for name, own := range map[string]string{"only the app has the project": "", "the template has it too": "shop"} {
		t.Run(name, func(t *testing.T) {
			c, s := setup(t)
			ctx := t.Context()
			d := deployment("web", 1)
			d.Metadata.Labels[api.LabelProject] = "shop"
			if own != "" {
				d.Spec.Template.Metadata.Labels = map[string]string{"app": "web", api.LabelProject: own}
			}
			var v1 api.Deployment
			if err := c.Create(ctx, "deployments", d, &v1); err != nil {
				t.Fatal(err)
			}

			ctrl := &controller.DeploymentController{Store: s, Recorder: events.NewRecorder(10), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
			ctrl.ReconcileAll(ctx)
			if _, err := store.Mutate[api.Deployment](s, "web", func(d *api.Deployment) error {
				d.Spec.Template.Spec.Command = []string{"./app", "--new"}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			ctrl.ReconcileAll(ctx)
			back, err := c.Rollback(ctx, "web", 1)
			if err != nil {
				t.Fatal(err)
			}
			if !api.JSONEqual(back.Spec.Template, v1.Spec.Template) {
				t.Errorf("template %+v, want %+v", back.Spec.Template, v1.Spec.Template)
			}
			ctrl.ReconcileAll(ctx)
			if all, _ := store.List[api.ReplicaSet](s); len(all) != 2 {
				t.Errorf("%d versions after the way back, want the 2 from before", len(all))
			}
		})
	}
}

func TestScaleRestartRollback(t *testing.T) {
	c, s := setup(t)
	ctx := context.Background()
	var d api.Deployment
	_ = c.Create(ctx, "deployments", deployment("web", 1), &d)

	scaled, err := c.Scale(ctx, "web", 4)
	if err != nil || scaled.DesiredReplicas() != 4 {
		t.Fatalf("scale: %v", err)
	}
	restarted, err := c.Restart(ctx, "web")
	if err != nil || restarted.Spec.Template.Metadata.Annotations[api.AnnotationRestartedAt] == "" {
		t.Fatalf("restart: %v", err)
	}

	// Without history, rollback fails cleanly.
	if _, err := c.Rollback(ctx, "web", 0); err == nil {
		t.Fatal("rollback without history should fail")
	}

	// Fake a revision-1 replica set holding the original template.
	tmpl := api.DeepCopy(&d.Spec.Template)
	tmpl.Metadata.Labels = map[string]string{"app": "web", api.LabelPodTemplateHash: "abc"}
	rs := &api.ReplicaSet{
		Metadata: api.ObjectMeta{Name: "web-abc", Annotations: map[string]string{api.AnnotationRevision: "1"},
			OwnerReferences: []api.OwnerReference{{Kind: api.KindDeployment, Name: "web", UID: d.Metadata.UID}}},
		Spec: api.ReplicaSetSpec{Selector: tmpl.Metadata.Labels, Template: *tmpl},
	}
	if err := s.Create(rs); err != nil {
		t.Fatal(err)
	}
	rolled, err := c.Rollback(ctx, "web", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rolled.Spec.Template.Metadata.Annotations[api.AnnotationRestartedAt]; ok {
		t.Fatal("template was not restored from revision 1")
	}
}

func TestWatchStreamsChanges(t *testing.T) {
	c, _ := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, err := c.Watch(ctx, "Service")
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Create(ctx, "pods", &api.Pod{Metadata: api.ObjectMeta{Name: "ignored"}, Spec: api.PodSpec{Command: []string{"x"}}}, nil)
	svc := &api.Service{Metadata: api.ObjectMeta{Name: "web"}, Spec: api.ServiceSpec{
		Selector: map[string]string{"app": "web"}, Ports: []api.ServicePort{{Port: 80}}}}
	if err := c.Create(ctx, "services", svc, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-events:
		if ev.Kind != api.KindService || ev.Type != api.Added || ev.Name != "web" {
			t.Fatalf("unexpected event %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("no watch event received")
	}
}
