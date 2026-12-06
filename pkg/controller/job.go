package controller

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// JobController runs the pods of a job until enough of them succeed or the
// job gives up after backoffLimit failures.
type JobController struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
	Now      func() time.Time
}

func (c *JobController) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Run starts the reconcile loop.
func (c *JobController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindJob, api.KindPod}, 5*time.Second, c.ReconcileAll)
}

// ReconcileAll reconciles every job once.
func (c *JobController) ReconcileAll(ctx context.Context) {
	jobs, err := store.List[api.Job](c.Store)
	if err != nil {
		c.Log.Error("list jobs", "err", err)
		return
	}
	pods, err := store.List[api.Pod](c.Store)
	if err != nil {
		c.Log.Error("list pods", "err", err)
		return
	}
	byOwner := map[string][]*api.Pod{}
	for _, p := range pods {
		if ref := p.Metadata.Owner(api.KindJob); ref != nil {
			byOwner[ref.UID] = append(byOwner[ref.UID], p)
		}
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return
		}
		logErr(c.Log, "reconcile job", c.reconcile(j, byOwner[j.Metadata.UID]), "job", j.Metadata.Name)
	}
}

func (c *JobController) reconcile(j *api.Job, pods []*api.Pod) error {
	now := c.now().UTC()
	if j.Finished() {
		for _, p := range pods {
			if p.IsActive() {
				_ = TerminatePod(c.Store, p.Metadata.Name)
			}
		}
		if ttl := j.Spec.TTLSecondsAfterFinished; ttl != nil && j.Status.CompletionTime != nil &&
			now.Sub(*j.Status.CompletionTime) > time.Duration(*ttl)*time.Second {
			return store.IgnoreNotFound(c.Store.Delete(api.KindJob, j.Metadata.Name))
		}
		return nil
	}

	var active []*api.Pod
	succeeded, failed := 0, 0
	var lastFailure time.Time
	for _, p := range pods {
		switch {
		case p.Status.Phase == api.PodSucceeded:
			succeeded++
		case p.Status.Phase == api.PodFailed:
			failed++
			if p.Status.StartedAt != nil && p.Status.StartedAt.After(lastFailure) {
				lastFailure = *p.Status.StartedAt
			}
		case p.IsActive():
			active = append(active, p)
		}
	}

	st := j.Status
	st.Active, st.Succeeded, st.Failed = len(active), succeeded, failed
	if st.StartTime == nil {
		st.StartTime = &now
	}
	completions, parallelism, backoff := *j.Spec.Completions, *j.Spec.Parallelism, *j.Spec.BackoffLimit

	finish := func(phase, reason, msg string) {
		st.Phase, st.Message = phase, msg
		st.CompletionTime = &now
		for _, p := range active {
			_ = TerminatePod(c.Store, p.Metadata.Name)
		}
		st.Active = 0
		typ := api.EventNormal
		if phase == api.JobFailed {
			typ = api.EventWarning
		}
		c.Recorder.Eventf(api.KindJob, j.Metadata.Name, typ, reason, "%s", msg)
	}

	switch {
	case succeeded >= completions:
		finish(api.JobComplete, "Completed", "Job completed successfully")
	case failed > backoff:
		finish(api.JobFailed, "BackoffLimitExceeded", "Job failed: too many failed attempts")
	case j.Spec.ActiveDeadlineSeconds > 0 && now.Sub(*st.StartTime) > time.Duration(j.Spec.ActiveDeadlineSeconds)*time.Second:
		finish(api.JobFailed, "DeadlineExceeded", "Job was running longer than its deadline")
	default:
		st.Phase = api.JobRunning
		if len(active) == 0 && succeeded == 0 && failed == 0 {
			st.Phase = api.JobPending
		}
		// Retry failed pods with an exponential back-off: 5s, 10s, 20s ... 2m.
		delay := time.Duration(0)
		if failed > 0 {
			delay = min(5*time.Second<<min(failed-1, 5), 2*time.Minute)
		}
		if failed == 0 || now.Sub(lastFailure) >= delay {
			want := min(parallelism, completions-succeeded) - len(active)
			for i := 0; i < want; i++ {
				pod, err := createOwnedPod(c.Store, &j.Spec.Template, j.Metadata, api.KindJob, map[string]string{"job-name": j.Metadata.Name}, "")
				if err != nil {
					return err
				}
				st.Active++
				c.Recorder.Eventf(api.KindJob, j.Metadata.Name, api.EventNormal, "SuccessfulCreate", "Created pod %s", pod.Metadata.Name)
			}
		}
	}

	if api.JSONEqual(st, j.Status) {
		return nil
	}
	_, err := store.Mutate[api.Job](c.Store, j.Metadata.Name, func(cur *api.Job) error {
		if cur.Metadata.UID != j.Metadata.UID {
			return store.ErrNoChange
		}
		cur.Status = st
		return nil
	})
	return store.IgnoreNotFound(err)
}

// createOwnedPod creates a pod from a template, owned by the given object.
// nodeName pre-binds the pod (used by daemon sets).
func createOwnedPod(s store.Store, tmpl *api.PodTemplate, owner api.ObjectMeta, ownerKind string, extraLabels map[string]string, nodeName string) (*api.Pod, error) {
	t := api.DeepCopy(tmpl)
	labels := api.CopyMap(t.Metadata.Labels)
	for k, v := range extraLabels {
		labels[k] = v
	}
	if p := api.ProjectOf(&owner); p != "" {
		labels[api.LabelProject] = p
	}
	for attempt := 0; ; attempt++ {
		pod := &api.Pod{
			Metadata: api.ObjectMeta{
				Name:            owner.Name + "-" + randomSuffix(5),
				Labels:          labels,
				Annotations:     t.Metadata.Annotations,
				OwnerReferences: []api.OwnerReference{{Kind: ownerKind, Name: owner.Name, UID: owner.UID}},
			},
			Spec:   t.Spec,
			Status: api.PodStatus{Phase: api.PodPending},
		}
		pod.Spec.NodeName = nodeName
		api.SetDefaults(pod)
		err := s.Create(pod)
		if err == nil {
			return pod, nil
		}
		if !errors.Is(err, store.ErrAlreadyExists) || attempt > 3 {
			return nil, err
		}
	}
}

// sortByCreation sorts objects oldest first.
func sortByCreation[T api.Object](objs []T) {
	sort.Slice(objs, func(i, k int) bool {
		return objs[i].GetObjectMeta().CreationTimestamp.Before(objs[k].GetObjectMeta().CreationTimestamp)
	})
}
