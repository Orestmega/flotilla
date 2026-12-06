package controller

import (
	"context"
	"log/slog"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// GarbageCollector implements cascading deletion (replica sets and pods
// whose owner is gone) and finalizes terminating pods that no agent will
// ever clean up.
type GarbageCollector struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
	// StuckTimeout force-deletes pods that stay terminating longer than
	// their grace period plus this timeout.
	StuckTimeout time.Duration
	Now          func() time.Time
}

// Run starts the reconcile loop.
func (c *GarbageCollector) Run(ctx context.Context) {
	kinds := []string{api.KindDeployment, api.KindReplicaSet, api.KindPod, api.KindNode, api.KindJob, api.KindCronJob, api.KindDaemonSet}
	RunLoop(ctx, c.Store, kinds, 5*time.Second, c.ReconcileAll)
}

// ReconcileAll performs one collection pass.
func (c *GarbageCollector) ReconcileAll(ctx context.Context) {
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	// List dependents before owners: an object is always created after its
	// owner, so anything we see here has an owner that is visible below
	// unless it really was deleted.
	pods, err3 := store.List[api.Pod](c.Store)
	nodes, err4 := store.List[api.Node](c.Store)
	rss, err2 := store.List[api.ReplicaSet](c.Store)
	jobs, err5 := store.List[api.Job](c.Store)
	dss, err6 := store.List[api.DaemonSet](c.Store)
	deps, err1 := store.List[api.Deployment](c.Store)
	cjs, err7 := store.List[api.CronJob](c.Store)
	for _, err := range []error{err1, err2, err3, err4, err5, err6, err7} {
		if err != nil {
			c.Log.Error("garbage collector list", "err", err)
			return
		}
	}

	depUIDs := map[string]bool{}
	for _, d := range deps {
		depUIDs[d.Metadata.UID] = true
	}
	rsUIDs := map[string]bool{}
	for _, rs := range rss {
		if ref := rs.Metadata.Owner(api.KindDeployment); ref != nil && !depUIDs[ref.UID] {
			if err := store.IgnoreNotFound(c.Store.Delete(api.KindReplicaSet, rs.Metadata.Name)); err != nil {
				c.Log.Warn("delete orphan replicaset", "replicaset", rs.Metadata.Name, "err", err)
			} else {
				c.Log.Info("deleted orphan replicaset", "replicaset", rs.Metadata.Name)
			}
			continue
		}
		rsUIDs[rs.Metadata.UID] = true
	}

	// Pods and jobs of other owners.
	owners := map[string]bool{}
	for uid := range rsUIDs {
		owners[uid] = true
	}
	for _, ds := range dss {
		owners[ds.Metadata.UID] = true
	}
	cjUIDs := map[string]bool{}
	for _, cj := range cjs {
		cjUIDs[cj.Metadata.UID] = true
	}
	for _, j := range jobs {
		if ref := j.Metadata.Owner(api.KindCronJob); ref != nil && !cjUIDs[ref.UID] {
			_ = store.IgnoreNotFound(c.Store.Delete(api.KindJob, j.Metadata.Name))
			continue
		}
		owners[j.Metadata.UID] = true
	}
	ownerUID := func(p *api.Pod) (string, bool) {
		for _, k := range []string{api.KindReplicaSet, api.KindJob, api.KindDaemonSet} {
			if ref := p.Metadata.Owner(k); ref != nil {
				return ref.UID, true
			}
		}
		return "", false
	}

	nodeByName := map[string]*api.Node{}
	for _, n := range nodes {
		nodeByName[n.Metadata.Name] = n
	}
	for _, p := range pods {
		if ctx.Err() != nil {
			return
		}
		name := p.Metadata.Name
		if uid, owned := ownerUID(p); owned && !owners[uid] && !p.IsTerminating() {
			logErr(c.Log, "terminate orphan pod", TerminatePod(c.Store, name), "pod", name)
			continue
		}
		node := nodeByName[p.Spec.NodeName]
		if p.Spec.NodeName != "" && node == nil {
			// The node was deleted: nobody will ever run or stop this pod.
			logErr(c.Log, "delete pod of removed node", store.IgnoreNotFound(c.Store.Delete(api.KindPod, name)), "pod", name)
			continue
		}
		if !p.IsTerminating() {
			continue
		}
		grace := time.Duration(p.Spec.TerminationGracePeriodSeconds) * time.Second
		stuck := now.Sub(*p.Metadata.DeletionTimestamp) > grace+c.StuckTimeout
		if node == nil || !node.IsReady() || stuck {
			logErr(c.Log, "finalize terminating pod", store.IgnoreNotFound(c.Store.Delete(api.KindPod, name)), "pod", name)
		}
	}
}
