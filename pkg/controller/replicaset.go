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

// maxBurst limits how many pods a replica set creates in one pass.
const maxBurst = 50

// ReplicaSetController keeps the number of active pods of every replica set
// equal to spec.replicas.
type ReplicaSetController struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
}

// Run starts the reconcile loop.
func (c *ReplicaSetController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindReplicaSet, api.KindPod}, 10*time.Second, c.ReconcileAll)
}

// ReconcileAll reconciles every replica set once.
func (c *ReplicaSetController) ReconcileAll(ctx context.Context) {
	rss, err := store.List[api.ReplicaSet](c.Store)
	if err != nil {
		c.Log.Error("list replicasets", "err", err)
		return
	}
	pods, err := store.List[api.Pod](c.Store)
	if err != nil {
		c.Log.Error("list pods", "err", err)
		return
	}
	byOwner := map[string][]*api.Pod{}
	for _, p := range pods {
		if ref := p.Metadata.Owner(api.KindReplicaSet); ref != nil {
			byOwner[ref.UID] = append(byOwner[ref.UID], p)
		}
	}
	for _, rs := range rss {
		if ctx.Err() != nil {
			return
		}
		logErr(c.Log, "reconcile replicaset", c.reconcile(rs, byOwner[rs.Metadata.UID]), "replicaset", rs.Metadata.Name)
	}
}

func (c *ReplicaSetController) reconcile(rs *api.ReplicaSet, pods []*api.Pod) error {
	var active []*api.Pod
	for _, p := range pods {
		switch {
		case p.IsTerminating():
		case p.IsTerminal():
			// Finished or failed pods are replaced by fresh ones.
			if err := store.IgnoreNotFound(c.Store.Delete(api.KindPod, p.Metadata.Name)); err != nil {
				return err
			}
			c.Recorder.Eventf(api.KindReplicaSet, rs.Metadata.Name, api.EventNormal, "RemovedFinishedPod",
				"Removed %s pod %s", p.Status.Phase, p.Metadata.Name)
		default:
			active = append(active, p)
		}
	}

	diff := rs.Spec.Replicas - len(active)
	switch {
	case diff > 0:
		for i := 0; i < min(diff, maxBurst); i++ {
			pod, err := c.createPod(rs)
			if err != nil {
				return err
			}
			active = append(active, pod)
			c.Recorder.Eventf(api.KindReplicaSet, rs.Metadata.Name, api.EventNormal, "SuccessfulCreate", "Created pod %s", pod.Metadata.Name)
		}
	case diff < 0:
		sort.SliceStable(active, func(i, j int) bool { return deletionLess(active[i], active[j]) })
		victims := active[:-diff]
		active = active[-diff:]
		for _, p := range victims {
			if err := TerminatePod(c.Store, p.Metadata.Name); err != nil {
				return err
			}
			c.Recorder.Eventf(api.KindReplicaSet, rs.Metadata.Name, api.EventNormal, "SuccessfulDelete", "Deleted pod %s", p.Metadata.Name)
		}
	}

	status := api.ReplicaSetStatus{ObservedGeneration: rs.Metadata.Generation, Replicas: len(active)}
	for _, p := range active {
		if p.IsReady() {
			status.ReadyReplicas++
		}
	}
	if status == rs.Status {
		return nil
	}
	_, err := store.Mutate[api.ReplicaSet](c.Store, rs.Metadata.Name, func(cur *api.ReplicaSet) error {
		if cur.Metadata.UID != rs.Metadata.UID {
			return store.ErrNoChange
		}
		cur.Status = status
		return nil
	})
	return store.IgnoreNotFound(err)
}

func (c *ReplicaSetController) createPod(rs *api.ReplicaSet) (*api.Pod, error) {
	tmpl := api.DeepCopy(&rs.Spec.Template)
	for attempt := 0; ; attempt++ {
		pod := &api.Pod{
			Metadata: api.ObjectMeta{
				Name:            rs.Metadata.Name + "-" + randomSuffix(5),
				Labels:          tmpl.Metadata.Labels,
				Annotations:     tmpl.Metadata.Annotations,
				OwnerReferences: []api.OwnerReference{{Kind: api.KindReplicaSet, Name: rs.Metadata.Name, UID: rs.Metadata.UID}},
			},
			Spec:   tmpl.Spec,
			Status: api.PodStatus{Phase: api.PodPending},
		}
		api.SetDefaults(pod)
		err := c.Store.Create(pod)
		if err == nil {
			return pod, nil
		}
		if !errors.Is(err, store.ErrAlreadyExists) || attempt > 3 {
			return nil, err
		}
	}
}

// deletionLess orders pods so that the ones that are cheapest to lose come
// first: unscheduled < not running < not ready < ready; then more restarts,
// then newer.
func deletionLess(a, b *api.Pod) bool {
	rank := func(p *api.Pod) int {
		switch {
		case p.Spec.NodeName == "":
			return 0
		case p.Status.Phase != api.PodRunning:
			return 1
		case !p.Status.Ready:
			return 2
		default:
			return 3
		}
	}
	if ra, rb := rank(a), rank(b); ra != rb {
		return ra < rb
	}
	if a.Status.RestartCount != b.Status.RestartCount {
		return a.Status.RestartCount > b.Status.RestartCount
	}
	return a.Metadata.CreationTimestamp.After(b.Metadata.CreationTimestamp)
}
