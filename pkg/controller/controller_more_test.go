package controller_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/metrics"
	"github.com/Orestmega/flotilla/pkg/store"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// finishJobPods simulates processes of job pods exiting with the given phase.
func (h *harness) finishJobPods(phase api.PodPhase) {
	pods, _ := store.List[api.Pod](h.s)
	for _, p := range pods {
		if p.Metadata.Labels["job-name"] == "" || p.Status.Phase != api.PodRunning {
			continue
		}
		started := time.Now().UTC()
		_, _ = store.Mutate[api.Pod](h.s, p.Metadata.Name, func(p *api.Pod) error {
			p.Status.Phase, p.Status.Ready, p.Status.StartedAt = phase, false, &started
			return nil
		})
	}
}

func newJob(name string, completions, parallelism, backoff int) *api.Job {
	j := &api.Job{
		Metadata: api.ObjectMeta{Name: name},
		Spec: api.JobSpec{
			Completions: &completions, Parallelism: &parallelism, BackoffLimit: &backoff,
			Template: api.PodTemplate{Spec: api.PodSpec{Command: []string{"backup"}}},
		},
	}
	api.SetDefaults(j)
	return j
}

func TestJobRunsToCompletion(t *testing.T) {
	h := newHarness(t, "n1")
	jc := &controller.JobController{Store: h.s, Recorder: events.NewRecorder(10), Log: quiet}
	if err := h.s.Create(newJob("backup", 3, 2, 1)); err != nil {
		t.Fatal(err)
	}
	maxActive := 0
	for i := 0; i < 20; i++ {
		jc.ReconcileAll(context.Background())
		h.sched.ScheduleAll(context.Background())
		h.kubelets()
		j, _ := store.Get[api.Job](h.s, "backup")
		maxActive = max(maxActive, j.Status.Active)
		if j.Status.Phase == api.JobComplete {
			if j.Status.Succeeded != 3 || j.Status.CompletionTime == nil {
				t.Fatalf("unexpected status %+v", j.Status)
			}
			if maxActive > 2 {
				t.Fatalf("parallelism violated: %d active pods", maxActive)
			}
			return
		}
		h.finishJobPods(api.PodSucceeded)
	}
	t.Fatal("job did not complete")
}

func TestJobFailsAfterBackoffLimit(t *testing.T) {
	h := newHarness(t, "n1")
	clock := time.Now()
	jc := &controller.JobController{Store: h.s, Recorder: events.NewRecorder(10), Log: quiet, Now: func() time.Time { return clock }}
	_ = h.s.Create(newJob("flaky", 1, 1, 2))
	for i := 0; i < 40; i++ {
		clock = clock.Add(3 * time.Minute) // jump over the retry back-off
		jc.ReconcileAll(context.Background())
		h.sched.ScheduleAll(context.Background())
		h.kubelets()
		h.finishJobPods(api.PodFailed)
		if j, _ := store.Get[api.Job](h.s, "flaky"); j.Status.Phase == api.JobFailed {
			if j.Status.Failed != 3 {
				t.Fatalf("expected 3 failed attempts (backoffLimit 2), got %d", j.Status.Failed)
			}
			return
		}
	}
	t.Fatal("job did not fail")
}

func TestCronJobSchedulesAndPrunes(t *testing.T) {
	h := newHarness(t, "n1")
	start := time.Date(2026, 1, 1, 10, 0, 30, 0, time.Local)
	clock := start
	cc := &controller.CronJobController{Store: h.s, Recorder: events.NewRecorder(50), Log: quiet, Now: func() time.Time { return clock }}
	keep := 2
	cj := &api.CronJob{
		Metadata: api.ObjectMeta{Name: "report", CreationTimestamp: start},
		Spec: api.CronJobSpec{
			Schedule:                   "*/5 * * * *",
			SuccessfulJobsHistoryLimit: &keep,
			JobTemplate:                api.JobTemplate{Spec: api.JobSpec{Template: api.PodTemplate{Spec: api.PodSpec{Command: []string{"report"}}}}},
		},
	}
	api.SetDefaults(cj)
	if err := api.Validate(cj); err != nil {
		t.Fatal(err)
	}
	_ = h.s.Create(cj)

	cc.ReconcileAll(context.Background())
	if jobs, _ := store.List[api.Job](h.s); len(jobs) != 0 {
		t.Fatalf("job created before the schedule: %d", len(jobs))
	}
	got, _ := store.Get[api.CronJob](h.s, "report")
	if got.Status.NextScheduleTime == nil || !got.Status.NextScheduleTime.Equal(time.Date(2026, 1, 1, 10, 5, 0, 0, time.Local)) {
		t.Fatalf("next schedule = %v", got.Status.NextScheduleTime)
	}

	// Four schedule points pass; each one creates exactly one job.
	for i := 0; i < 4; i++ {
		clock = clock.Add(5 * time.Minute)
		cc.ReconcileAll(context.Background())
		cc.ReconcileAll(context.Background()) // idempotent
		jobs, _ := store.List[api.Job](h.s)
		for _, j := range jobs { // mark them finished
			_, _ = store.Mutate[api.Job](h.s, j.Metadata.Name, func(j *api.Job) error {
				now := clock.UTC()
				j.Status.Phase, j.Status.CompletionTime = api.JobComplete, &now
				return nil
			})
		}
	}
	cc.ReconcileAll(context.Background())
	jobs, _ := store.List[api.Job](h.s)
	if len(jobs) != keep {
		t.Fatalf("history limit not applied: %d jobs", len(jobs))
	}
	for _, j := range jobs {
		if !strings.HasPrefix(j.Metadata.Name, "report-") || j.Metadata.Owner(api.KindCronJob) == nil {
			t.Fatalf("unexpected job %+v", j.Metadata)
		}
	}
}

func TestCronJobForbidSkipsWhileRunning(t *testing.T) {
	h := newHarness(t, "n1")
	clock := time.Date(2026, 1, 1, 10, 0, 0, 0, time.Local)
	cc := &controller.CronJobController{Store: h.s, Recorder: events.NewRecorder(50), Log: quiet, Now: func() time.Time { return clock }}
	cj := &api.CronJob{
		Metadata: api.ObjectMeta{Name: "sync", CreationTimestamp: clock},
		Spec: api.CronJobSpec{Schedule: "@every 1m", ConcurrencyPolicy: api.ConcurrencyForbid,
			JobTemplate: api.JobTemplate{Spec: api.JobSpec{Template: api.PodTemplate{Spec: api.PodSpec{Command: []string{"sync"}}}}}},
	}
	api.SetDefaults(cj)
	_ = h.s.Create(cj)
	for i := 0; i < 3; i++ {
		clock = clock.Add(time.Minute)
		cc.ReconcileAll(context.Background())
	}
	if jobs, _ := store.List[api.Job](h.s); len(jobs) != 1 {
		t.Fatalf("Forbid must not start overlapping jobs, got %d", len(jobs))
	}
}

func TestDaemonSetRunsOnEveryMatchingNode(t *testing.T) {
	h := newHarness(t, "n1", "n2", "n3")
	_, _ = store.Mutate[api.Node](h.s, "n3", func(n *api.Node) error { n.Metadata.Labels = map[string]string{"role": "db"}; return nil })
	dc := &controller.DaemonSetController{Store: h.s, Recorder: events.NewRecorder(50), Log: quiet}
	ds := &api.DaemonSet{
		Metadata: api.ObjectMeta{Name: "agent"},
		Spec:     api.DaemonSetSpec{Template: api.PodTemplate{Spec: api.PodSpec{Command: []string{"monitor"}, Env: []api.EnvVar{{Name: "V", Value: "1"}}}}},
	}
	api.SetDefaults(ds)
	_ = h.s.Create(ds)
	step := func() {
		dc.ReconcileAll(context.Background())
		h.kubelets()
	}
	for i := 0; i < 3; i++ {
		step()
	}
	perNode := func() map[string]int {
		pods, _ := store.List[api.Pod](h.s)
		m := map[string]int{}
		for _, p := range pods {
			if p.IsActive() {
				m[p.Spec.NodeName]++
			}
		}
		return m
	}
	if m := perNode(); len(m) != 3 || m["n1"] != 1 || m["n2"] != 1 || m["n3"] != 1 {
		t.Fatalf("expected one pod per node, got %v", m)
	}

	// Restrict to role=db: pods leave the other nodes.
	_, _ = store.Mutate[api.DaemonSet](h.s, "agent", func(d *api.DaemonSet) error {
		d.Spec.Template.Spec.NodeSelector = map[string]string{"role": "db"}
		return nil
	})
	for i := 0; i < 10; i++ {
		step()
	}
	if m := perNode(); len(m) != 1 || m["n3"] != 1 {
		t.Fatalf("expected a pod only on n3, got %v", m)
	}
	got, _ := store.Get[api.DaemonSet](h.s, "agent")
	if got.Status.Desired != 1 || got.Status.Updated != 1 || got.Status.Ready != 1 {
		t.Fatalf("status %+v", got.Status)
	}
}

func TestAutoscalerScalesWithLoad(t *testing.T) {
	h := newHarness(t, "n1")
	h.createDeployment("web", 2, func(d *api.Deployment) {
		d.Spec.Template.Spec.Resources.Requests.CPU = 100
	})
	h.converge("web", nil)
	m := metrics.NewStore()
	clock := time.Now()
	ac := &controller.AutoscalerController{Store: h.s, Recorder: events.NewRecorder(50), Log: quiet, Metrics: m, Now: func() time.Time { return clock }}
	hpa := &api.Autoscaler{Metadata: api.ObjectMeta{Name: "web"}, Spec: api.AutoscalerSpec{Target: "web", MinReplicas: 1, MaxReplicas: 6, TargetCPUPercent: 50}}
	api.SetDefaults(hpa)
	_ = h.s.Create(hpa)

	report := func(cpu api.CPU) {
		pods, _ := store.List[api.Pod](h.s)
		r := api.MetricsReport{Node: "n1", Pods: map[string]api.Usage{}}
		for _, p := range pods {
			if p.IsReady() {
				r.Pods[p.Metadata.Name] = api.Usage{CPU: cpu}
			}
		}
		m.Record(r)
	}

	// 2 pods at 100% of their request with a 50% target -> 4 pods.
	report(100)
	ac.ReconcileAll(context.Background())
	d, _ := store.Get[api.Deployment](h.s, "web")
	if d.DesiredReplicas() != 4 {
		t.Fatalf("expected scale up to 4, got %d", d.DesiredReplicas())
	}
	h.converge("web", nil)

	// Load drops: scale-down waits for the stabilization window.
	report(10)
	ac.ReconcileAll(context.Background())
	if d, _ = store.Get[api.Deployment](h.s, "web"); d.DesiredReplicas() != 4 {
		t.Fatalf("scaled down too early: %d", d.DesiredReplicas())
	}
	clock = clock.Add(2 * time.Minute)
	report(10)
	ac.ReconcileAll(context.Background())
	if d, _ = store.Get[api.Deployment](h.s, "web"); d.DesiredReplicas() != 1 {
		t.Fatalf("expected scale down to the minimum, got %d", d.DesiredReplicas())
	}
	a, _ := store.Get[api.Autoscaler](h.s, "web")
	if a.Status.CurrentCPUPercent == nil || a.Status.LastScaleTime == nil {
		t.Fatalf("status not updated: %+v", a.Status)
	}
}

func TestGitControllerPinsAndPulls(t *testing.T) {
	h := newHarness(t, "n1")
	commit := "1111111111111111111111111111111111111111"
	gc := &controller.GitController{Store: h.s, Recorder: events.NewRecorder(50), Log: quiet,
		Resolve: func(_ context.Context, url, branch string) (string, error) { return commit, nil }}
	h.createDeployment("site", 1, func(d *api.Deployment) {
		d.Spec.Template.Spec.Source = &api.SourceSpec{Git: &api.GitSource{URL: "https://example.com/site.git", Branch: "main"}}
	})
	gc.ReconcileAll(context.Background())
	d, _ := store.Get[api.Deployment](h.s, "site")
	if d.Spec.Template.Spec.Source.Git.Commit != commit {
		t.Fatalf("commit not pinned: %+v", d.Spec.Template.Spec.Source.Git)
	}
	commit = "2222222222222222222222222222222222222222"
	got, err := gc.Pull(context.Background(), "site", "manual")
	if err != nil || got != commit {
		t.Fatalf("pull: %v %s", err, got)
	}
	d, _ = store.Get[api.Deployment](h.s, "site")
	if d.Spec.Template.Spec.Source.Git.Commit != commit || !strings.Contains(d.Metadata.Annotations[api.AnnotationChangeCause], "2222222") {
		t.Fatalf("deployment not updated: %+v", d.Metadata.Annotations)
	}
}
