package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// CronJobController creates jobs on schedule and prunes old ones.
type CronJobController struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
	Now      func() time.Time
}

func (c *CronJobController) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Run starts the reconcile loop. It resyncs often because it reacts to time.
func (c *CronJobController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindCronJob, api.KindJob}, 2*time.Second, c.ReconcileAll)
}

// ReconcileAll reconciles every cron job once.
func (c *CronJobController) ReconcileAll(ctx context.Context) {
	cjs, err := store.List[api.CronJob](c.Store)
	if err != nil || len(cjs) == 0 {
		return
	}
	jobs, err := store.List[api.Job](c.Store)
	if err != nil {
		c.Log.Error("list jobs", "err", err)
		return
	}
	byOwner := map[string][]*api.Job{}
	for _, j := range jobs {
		if ref := j.Metadata.Owner(api.KindCronJob); ref != nil {
			byOwner[ref.UID] = append(byOwner[ref.UID], j)
		}
	}
	for _, cj := range cjs {
		if ctx.Err() != nil {
			return
		}
		logErr(c.Log, "reconcile cronjob", c.reconcile(cj, byOwner[cj.Metadata.UID]), "cronjob", cj.Metadata.Name)
	}
}

func (c *CronJobController) reconcile(cj *api.CronJob, jobs []*api.Job) error {
	now := c.now()
	st := cj.Status
	st.Message = ""

	sortByCreation(jobs)
	var active, succeeded, failed []*api.Job
	for _, j := range jobs {
		switch j.Status.Phase {
		case api.JobComplete:
			succeeded = append(succeeded, j)
		case api.JobFailed:
			failed = append(failed, j)
		default:
			active = append(active, j)
		}
	}
	st.Active = nil
	for _, j := range active {
		st.Active = append(st.Active, j.Metadata.Name)
	}
	if n := len(succeeded); n > 0 {
		t := succeeded[n-1].Status.CompletionTime
		st.LastSuccessfulTime = t
	}
	if last := lastFinished(succeeded, failed); last != nil {
		st.LastResult = last.Status.Phase
	}
	c.prune(succeeded, *cj.Spec.SuccessfulJobsHistoryLimit)
	c.prune(failed, *cj.Spec.FailedJobsHistoryLimit)

	sched, err := api.ParseSchedule(cj.Spec.Schedule)
	if err != nil {
		st.Message = "invalid schedule: " + err.Error()
		st.NextScheduleTime = nil
		return c.saveStatus(cj, st)
	}
	if cj.Spec.Suspend {
		st.NextScheduleTime = nil
		return c.saveStatus(cj, st)
	}

	last := cj.Metadata.CreationTimestamp
	if st.LastScheduleTime != nil {
		last = maxTime(last, *st.LastScheduleTime)
	}
	next := sched.Next(last)
	if !now.Before(next) {
		// Run once for the most recent missed time (no catch-up storm after downtime).
		due := next
		for i := 0; i < 100000; i++ {
			n := sched.Next(due)
			if n.After(now) {
				break
			}
			due = n
		}
		switch {
		case cj.Spec.ConcurrencyPolicy == api.ConcurrencyForbid && len(active) > 0:
			c.Recorder.Eventf(api.KindCronJob, cj.Metadata.Name, api.EventNormal, "JobAlreadyActive",
				"Skipped the run at %s because the previous job is still running", due.Format("15:04"))
		default:
			if cj.Spec.ConcurrencyPolicy == api.ConcurrencyReplace {
				for _, j := range active {
					_ = store.IgnoreNotFound(c.Store.Delete(api.KindJob, j.Metadata.Name))
				}
			}
			name := fmt.Sprintf("%s-%d", cj.Metadata.Name, due.Unix()/60)
			if err := CreateJobFromCronJob(c.Store, cj, name); err != nil && !errors.Is(err, store.ErrAlreadyExists) {
				return err
			}
			c.Recorder.Eventf(api.KindCronJob, cj.Metadata.Name, api.EventNormal, "SuccessfulCreate", "Started job %s", name)
		}
		dueUTC := due.UTC()
		st.LastScheduleTime = &dueUTC
		last = due
	}
	nextUTC := sched.Next(maxTime(last, now)).UTC()
	st.NextScheduleTime = &nextUTC
	return c.saveStatus(cj, st)
}

func (c *CronJobController) prune(jobs []*api.Job, keep int) {
	for i := 0; i < len(jobs)-keep; i++ {
		_ = store.IgnoreNotFound(c.Store.Delete(api.KindJob, jobs[i].Metadata.Name))
	}
}

func (c *CronJobController) saveStatus(cj *api.CronJob, st api.CronJobStatus) error {
	if api.JSONEqual(st, cj.Status) {
		return nil
	}
	_, err := store.Mutate[api.CronJob](c.Store, cj.Metadata.Name, func(cur *api.CronJob) error {
		if cur.Metadata.UID != cj.Metadata.UID {
			return store.ErrNoChange
		}
		cur.Status = st
		return nil
	})
	return store.IgnoreNotFound(err)
}

// CreateJobFromCronJob creates a job from a cron job's template.
func CreateJobFromCronJob(s store.Store, cj *api.CronJob, name string) error {
	t := api.DeepCopy(&cj.Spec.JobTemplate)
	labels := api.CopyMap(t.Metadata.Labels)
	labels["cronjob-name"] = cj.Metadata.Name
	if p := api.ProjectOf(&cj.Metadata); p != "" {
		labels[api.LabelProject] = p
	}
	job := &api.Job{
		Metadata: api.ObjectMeta{
			Name:            name,
			Labels:          labels,
			Annotations:     t.Metadata.Annotations,
			OwnerReferences: []api.OwnerReference{{Kind: api.KindCronJob, Name: cj.Metadata.Name, UID: cj.Metadata.UID}},
		},
		Spec: t.Spec,
	}
	if job.Spec.Template.Metadata.Labels == nil {
		job.Spec.Template.Metadata.Labels = map[string]string{}
	}
	job.Spec.Template.Metadata.Labels["cronjob-name"] = cj.Metadata.Name
	api.SetDefaults(job)
	return s.Create(job)
}

func lastFinished(a, b []*api.Job) *api.Job {
	var last *api.Job
	for _, list := range [][]*api.Job{a, b} {
		for _, j := range list {
			if j.Status.CompletionTime == nil {
				continue
			}
			if last == nil || j.Status.CompletionTime.After(*last.Status.CompletionTime) {
				last = j
			}
		}
	}
	return last
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
