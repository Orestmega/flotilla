package controller_test

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// Version 0.1.0 accepted a schedule for 30 February. It started a job right
// away, dated to the year 1, and kept the processor busy ever after.
func TestScheduleThatNeverComes(t *testing.T) {
	h := newHarness(t)
	created := h.now.Add(-48 * time.Hour)
	cj := &api.CronJob{Metadata: api.ObjectMeta{Name: "report", CreationTimestamp: created}, Spec: api.CronJobSpec{Schedule: "0 0 30 2 *"}}
	cj.Spec.JobTemplate.Spec.Template.Spec.Command = []string{"report"}
	cj.Status.LastScheduleTime, cj.Status.NextScheduleTime = &time.Time{}, &time.Time{} // what 0.1.0 left behind
	api.SetDefaults(cj)
	if err := h.s.Create(cj); err != nil {
		t.Fatal(err)
	}
	c := &controller.CronJobController{Store: h.s, Recorder: events.NewRecorder(10), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return h.now }}
	start := time.Now()
	c.ReconcileAll(t.Context())
	if took := time.Since(start); took > time.Second {
		t.Errorf("one pass took %s", took)
	}
	if jobs, _ := store.List[api.Job](h.s); len(jobs) != 0 {
		t.Errorf("started %s for a day that does not exist", jobs[0].Metadata.Name)
		_ = h.s.Delete(api.KindJob, jobs[0].Metadata.Name)
	}
	got, err := store.Get[api.CronJob](h.s, "report")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status.Message == "" || got.Status.NextScheduleTime != nil {
		t.Errorf("message = %q, next run = %v; want the reason and no time", got.Status.Message, got.Status.NextScheduleTime)
	}

	// Once the schedule is corrected, only the newest missed run is made up for.
	_, err = store.Mutate[api.CronJob](h.s, "report", func(cj *api.CronJob) error {
		cj.Spec.Schedule = "0 * * * *"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		c.ReconcileAll(t.Context())
	}
	jobs, _ := store.List[api.Job](h.s)
	if len(jobs) != 1 {
		t.Fatalf("%d jobs after correcting the schedule, want 1", len(jobs))
	}
	got, _ = store.Get[api.CronJob](h.s, "report")
	if want := h.now.Truncate(time.Hour); !got.Status.LastScheduleTime.Equal(want) {
		t.Errorf("last run = %s, want %s", got.Status.LastScheduleTime, want)
	}
}
