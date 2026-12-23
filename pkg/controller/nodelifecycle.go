package controller

import (
	"context"
	"log/slog"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// NodeLifecycleController marks nodes NotReady when their agent stops
// sending heartbeats and evicts their pods so they get rescheduled.
type NodeLifecycleController struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
	// GracePeriod is how long a node may miss heartbeats before it is NotReady.
	GracePeriod time.Duration
	// EvictionTimeout is how long pods stay on a NotReady node before eviction.
	EvictionTimeout time.Duration
	// Now is the clock (overridable in tests).
	Now func() time.Time

	listening time.Time // since when agents could report without a break
	lastPass  time.Time
}

// maxPause is the longest time between two passes, normally one second. If
// it takes longer, flotilla was off or its computer was asleep.
const maxPause = 5 * time.Second

// Run starts the reconcile loop. It resyncs often because the controller
// reacts to the passage of time rather than to changes.
func (c *NodeLifecycleController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindNode}, time.Second, c.ReconcileAll)
}

func (c *NodeLifecycleController) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// ReconcileAll checks every node once.
func (c *NodeLifecycleController) ReconcileAll(ctx context.Context) {
	nodes, err := store.List[api.Node](c.Store)
	if err != nil {
		c.Log.Error("list nodes", "err", err)
		return
	}
	// Without Round, Go would measure the pause with a clock that stops while
	// a Linux or macOS computer sleeps.
	now := c.now().Round(0)
	if now.Sub(c.lastPass) > maxPause {
		c.listening = now
	}
	defer func() { c.lastPass = c.now().Round(0) }()
	silence := func(n *api.Node) time.Duration {
		return min(n.HeartbeatAge(now), now.Sub(c.listening))
	}

	var pods []*api.Pod
	for _, n := range nodes {
		if n.IsReady() && silence(n) > c.GracePeriod {
			age := n.HeartbeatAge(now)
			_, err := store.Mutate[api.Node](c.Store, n.Metadata.Name, func(cur *api.Node) error {
				if silence(cur) <= c.GracePeriod {
					return store.ErrNoChange // heartbeat arrived meanwhile
				}
				cur.Status.State = api.NodeNotReady
				cur.Status.Message = "agent stopped posting heartbeats"
				return nil
			})
			if err == nil {
				c.Log.Warn("node not ready", "node", n.Metadata.Name, "lastHeartbeat", age.Round(time.Second))
				c.Recorder.Eventf(api.KindNode, n.Metadata.Name, api.EventWarning, "NodeNotReady",
					"Node %s stopped posting heartbeats %s ago", n.Metadata.Name, age.Round(time.Second))
				n.Status.State = api.NodeNotReady
			}
		}
		if !n.IsReady() && silence(n) > c.GracePeriod+c.EvictionTimeout {
			if pods == nil {
				if pods, err = store.List[api.Pod](c.Store); err != nil {
					c.Log.Error("list pods", "err", err)
					return
				}
			}
			c.evict(n, pods)
		}
	}
}

func (c *NodeLifecycleController) evict(n *api.Node, pods []*api.Pod) {
	for _, p := range pods {
		if p.Spec.NodeName != n.Metadata.Name {
			continue
		}
		// The agent is unreachable, so the pod cannot be stopped gracefully:
		// remove it from the store and let its replica set replace it.
		if err := store.IgnoreNotFound(c.Store.Delete(api.KindPod, p.Metadata.Name)); err != nil {
			c.Log.Warn("evict pod", "pod", p.Metadata.Name, "err", err)
			continue
		}
		c.Log.Info("evicted pod from unreachable node", "pod", p.Metadata.Name, "node", n.Metadata.Name)
		c.Recorder.Eventf(api.KindPod, p.Metadata.Name, api.EventWarning, "Evicted",
			"Evicted from unreachable node %s", n.Metadata.Name)
	}
}
