package controller

import (
	"context"
	"log/slog"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// DaemonSetController keeps exactly one pod of every daemon set on each
// matching, ready computer and rolls out template changes one node at a time.
type DaemonSetController struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
}

// Run starts the reconcile loop.
func (c *DaemonSetController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindDaemonSet, api.KindPod, api.KindNode}, 10*time.Second, c.ReconcileAll)
}

// ReconcileAll reconciles every daemon set once.
func (c *DaemonSetController) ReconcileAll(ctx context.Context) {
	dss, err := store.List[api.DaemonSet](c.Store)
	if err != nil || len(dss) == 0 {
		return
	}
	pods, err1 := store.List[api.Pod](c.Store)
	nodes, err2 := store.List[api.Node](c.Store)
	if err1 != nil || err2 != nil {
		return
	}
	byOwner := map[string][]*api.Pod{}
	for _, p := range pods {
		if ref := p.Metadata.Owner(api.KindDaemonSet); ref != nil {
			byOwner[ref.UID] = append(byOwner[ref.UID], p)
		}
	}
	for _, ds := range dss {
		if ctx.Err() != nil {
			return
		}
		logErr(c.Log, "reconcile daemonset", c.reconcile(ds, byOwner[ds.Metadata.UID], nodes), "daemonset", ds.Metadata.Name)
	}
}

func (c *DaemonSetController) reconcile(ds *api.DaemonSet, pods []*api.Pod, nodes []*api.Node) error {
	hash := api.TemplateHash(&ds.Spec.Template)
	nodeByName := map[string]*api.Node{}
	for _, n := range nodes {
		nodeByName[n.Metadata.Name] = n
	}
	matches := func(n *api.Node) bool {
		return n != nil && api.MatchLabels(ds.Spec.Template.Spec.NodeSelector, n.Metadata.Labels)
	}

	perNode := map[string][]*api.Pod{}
	for _, p := range pods {
		switch {
		case p.IsTerminating():
		case p.IsTerminal():
			// replaced on the next pass
			_ = store.IgnoreNotFound(c.Store.Delete(api.KindPod, p.Metadata.Name))
		case !matches(nodeByName[p.Spec.NodeName]):
			_ = TerminatePod(c.Store, p.Metadata.Name)
		default:
			perNode[p.Spec.NodeName] = append(perNode[p.Spec.NodeName], p)
		}
	}

	st := api.DaemonSetStatus{ObservedGeneration: ds.Metadata.Generation}
	var outdated []*api.Pod
	unavailable := 0
	for _, n := range nodes {
		if !matches(n) {
			continue
		}
		st.Desired++
		current := perNode[n.Metadata.Name]
		if len(current) == 0 {
			if n.IsReady() {
				pod, err := createOwnedPod(c.Store, &ds.Spec.Template, ds.Metadata, api.KindDaemonSet,
					map[string]string{api.LabelPodTemplateHash: hash}, n.Metadata.Name)
				if err != nil {
					return err
				}
				c.Recorder.Eventf(api.KindDaemonSet, ds.Metadata.Name, api.EventNormal, "SuccessfulCreate", "Created pod %s on %s", pod.Metadata.Name, n.Metadata.Name)
			}
			unavailable++
			continue
		}
		for _, extra := range current[1:] {
			_ = TerminatePod(c.Store, extra.Metadata.Name)
		}
		p := current[0]
		st.Current++
		if p.IsReady() {
			st.Ready++
		} else {
			unavailable++
		}
		if p.Metadata.Labels[api.LabelPodTemplateHash] == hash {
			st.Updated++
		} else {
			outdated = append(outdated, p)
		}
	}
	// Rolling update: replace one outdated pod at a time, only while every
	// other pod is available.
	if len(outdated) > 0 && unavailable == 0 {
		p := outdated[0]
		if err := TerminatePod(c.Store, p.Metadata.Name); err != nil {
			return err
		}
		c.Recorder.Eventf(api.KindDaemonSet, ds.Metadata.Name, api.EventNormal, "Updating", "Replacing %s on %s with the new version", p.Metadata.Name, p.Spec.NodeName)
	}

	if st == ds.Status {
		return nil
	}
	_, err := store.Mutate[api.DaemonSet](c.Store, ds.Metadata.Name, func(cur *api.DaemonSet) error {
		if cur.Metadata.UID != ds.Metadata.UID {
			return store.ErrNoChange
		}
		cur.Status = st
		return nil
	})
	return store.IgnoreNotFound(err)
}
