package controller

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/metrics"
	"github.com/Orestmega/flotilla/pkg/store"
)

const (
	// tolerance avoids flapping: no change while usage is within ±10% of the target.
	tolerance = 0.1
	// downscaleWindow: scale down only to the highest recommendation of this window.
	downscaleWindow = 60 * time.Second
)

// AutoscalerController adjusts deployment replicas to keep average CPU or
// memory usage near a target, like the Kubernetes HPA.
type AutoscalerController struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
	Metrics  *metrics.Store
	Now      func() time.Time

	mu      sync.Mutex
	history map[string][]recommendation
}

type recommendation struct {
	at       time.Time
	replicas int
}

func (c *AutoscalerController) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Run starts the reconcile loop.
func (c *AutoscalerController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindAutoscaler}, 10*time.Second, c.ReconcileAll)
}

// ReconcileAll evaluates every autoscaler once.
func (c *AutoscalerController) ReconcileAll(ctx context.Context) {
	as, err := store.List[api.Autoscaler](c.Store)
	if err != nil || len(as) == 0 || c.Metrics == nil {
		return
	}
	pods, err1 := store.List[api.Pod](c.Store)
	rss, err2 := store.List[api.ReplicaSet](c.Store)
	if err1 != nil || err2 != nil {
		return
	}
	for _, a := range as {
		if ctx.Err() != nil {
			return
		}
		logErr(c.Log, "reconcile autoscaler", c.reconcile(a, pods, rss), "autoscaler", a.Metadata.Name)
	}
}

// DeploymentPods returns the active pods of a deployment.
func DeploymentPods(d *api.Deployment, rss []*api.ReplicaSet, pods []*api.Pod) []*api.Pod {
	owned := map[string]bool{}
	for _, rs := range rss {
		if ref := rs.Metadata.Owner(api.KindDeployment); ref != nil && ref.UID == d.Metadata.UID {
			owned[rs.Metadata.UID] = true
		}
	}
	var out []*api.Pod
	for _, p := range pods {
		if ref := p.Metadata.Owner(api.KindReplicaSet); ref != nil && owned[ref.UID] && p.IsActive() {
			out = append(out, p)
		}
	}
	return out
}

func (c *AutoscalerController) reconcile(a *api.Autoscaler, pods []*api.Pod, rss []*api.ReplicaSet) error {
	st := a.Status
	st.Message = ""
	d, err := store.Get[api.Deployment](c.Store, a.Spec.Target)
	if err != nil {
		st.Message = fmt.Sprintf("app %q not found", a.Spec.Target)
		return c.saveStatus(a, st)
	}
	current := d.DesiredReplicas()
	st.CurrentReplicas = current

	spec := d.Spec.Template.Spec
	var cpuSum, memSum float64
	n := 0
	for _, p := range DeploymentPods(d, rss, pods) {
		if !p.IsReady() {
			continue
		}
		if u, ok := c.Metrics.PodUsage(p.Metadata.Name); ok {
			cpuSum += float64(u.CPU)
			memSum += float64(u.Memory)
			n++
		}
	}
	if n == 0 {
		st.Message = "waiting for usage data from running instances"
		st.CurrentCPUPercent, st.CurrentMemoryPercent = nil, nil
		return c.saveStatus(a, st)
	}

	desired := a.Spec.MinReplicas
	recommend := func(avg, base float64, target int) (int, int) {
		util := avg / base * 100
		ratio := util / float64(target)
		r := current
		if math.Abs(ratio-1) > tolerance {
			r = int(math.Ceil(float64(n) * ratio))
		}
		return r, int(math.Round(util))
	}
	if a.Spec.TargetCPUPercent > 0 {
		base := float64(spec.Resources.Requests.CPU)
		if base == 0 {
			base = 1000 // percent of one core
		}
		r, util := recommend(cpuSum/float64(n), base, a.Spec.TargetCPUPercent)
		st.CurrentCPUPercent = &util
		desired = max(desired, r)
	}
	if a.Spec.TargetMemoryPercent > 0 {
		base := float64(spec.Resources.Requests.Memory)
		if base == 0 {
			base = float64(spec.Resources.Limits.Memory)
		}
		if base == 0 {
			st.Message = "set a memory request or limit to scale by memory"
		} else {
			r, util := recommend(memSum/float64(n), base, a.Spec.TargetMemoryPercent)
			st.CurrentMemoryPercent = &util
			desired = max(desired, r)
		}
	}
	desired = min(max(desired, a.Spec.MinReplicas), a.Spec.MaxReplicas)
	desired = c.stabilize(a.Metadata.Name, current, desired)
	st.DesiredReplicas = desired

	if desired != current {
		_, err := store.Mutate[api.Deployment](c.Store, d.Metadata.Name, func(cur *api.Deployment) error {
			n := desired
			cur.Spec.Replicas = &n
			cur.Metadata.Generation++
			return nil
		})
		if err != nil {
			return err
		}
		now := c.now().UTC()
		st.LastScaleTime = &now
		st.CurrentReplicas = desired
		reason := "ScaledUp"
		if desired < current {
			reason = "ScaledDown"
		}
		c.Recorder.Eventf(api.KindDeployment, d.Metadata.Name, api.EventNormal, reason,
			"Autoscaler changed instances from %d to %d (%s)", current, desired, usageText(st))
	}
	return c.saveStatus(a, st)
}

func usageText(st api.AutoscalerStatus) string {
	s := ""
	if st.CurrentCPUPercent != nil {
		s = fmt.Sprintf("CPU %d%%", *st.CurrentCPUPercent)
	}
	if st.CurrentMemoryPercent != nil {
		if s != "" {
			s += ", "
		}
		s += fmt.Sprintf("memory %d%%", *st.CurrentMemoryPercent)
	}
	return s
}

// stabilize applies scale-up immediately but only scales down to the highest
// recommendation seen during the last minute, which prevents flapping.
func (c *AutoscalerController) stabilize(name string, current, desired int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.history == nil {
		c.history = map[string][]recommendation{}
	}
	now := c.now()
	h := append(c.history[name], recommendation{at: now, replicas: desired})
	cut := 0
	for cut < len(h) && now.Sub(h[cut].at) > downscaleWindow {
		cut++
	}
	h = h[cut:]
	c.history[name] = h
	if desired >= current {
		return desired
	}
	highest := desired
	for _, r := range h {
		highest = max(highest, r.replicas)
	}
	return min(highest, current)
}

func (c *AutoscalerController) saveStatus(a *api.Autoscaler, st api.AutoscalerStatus) error {
	if api.JSONEqual(st, a.Status) {
		return nil
	}
	_, err := store.Mutate[api.Autoscaler](c.Store, a.Metadata.Name, func(cur *api.Autoscaler) error {
		if cur.Metadata.UID != a.Metadata.UID {
			return store.ErrNoChange
		}
		cur.Status = st
		return nil
	})
	return store.IgnoreNotFound(err)
}
