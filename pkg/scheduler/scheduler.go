// Package scheduler assigns pending pods to nodes.
//
// Scheduling happens in two phases, like in Kubernetes:
//
//  1. Filter: drop nodes that cannot run the pod (not ready, cordoned,
//     node selector mismatch, insufficient CPU/memory, host port taken).
//  2. Score: prefer the node with the most free resources left after
//     placement, and spread replicas of the same replica set across nodes.
package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// spreadPenalty is subtracted from a node's score for every pod of the same
// owner already placed on it.
const spreadPenalty = 15.0

// Scheduler binds pending pods to nodes.
type Scheduler struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
}

// Run starts the scheduling loop.
func (s *Scheduler) Run(ctx context.Context) {
	controller.RunLoop(ctx, s.Store, []string{api.KindPod, api.KindNode}, 5*time.Second, s.ScheduleAll)
}

// ScheduleAll tries to place every pending pod once.
func (s *Scheduler) ScheduleAll(ctx context.Context) {
	nodes, err := store.List[api.Node](s.Store)
	if err != nil {
		s.Log.Error("list nodes", "err", err)
		return
	}
	pods, err := store.List[api.Pod](s.Store)
	if err != nil {
		s.Log.Error("list pods", "err", err)
		return
	}
	var pending []*api.Pod
	for _, p := range pods {
		if p.Spec.NodeName == "" && !p.IsTerminating() && !p.IsTerminal() {
			pending = append(pending, p)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].Metadata.CreationTimestamp.Before(pending[j].Metadata.CreationTimestamp)
	})

	for _, pod := range pending {
		if ctx.Err() != nil {
			return
		}
		node, reason := Pick(pod, nodes, pods)
		if node == "" {
			s.markUnschedulable(pod, reason)
			continue
		}
		bound, err := store.Mutate[api.Pod](s.Store, pod.Metadata.Name, func(p *api.Pod) error {
			if p.Spec.NodeName != "" || p.IsTerminating() {
				return store.ErrNoChange
			}
			p.Spec.NodeName = node
			p.Status.Reason, p.Status.Message = "", ""
			return nil
		})
		if err != nil {
			if store.IgnoreNotFound(err) != nil {
				s.Log.Warn("bind pod", "pod", pod.Metadata.Name, "err", err)
			}
			continue
		}
		*pod = *bound // so later decisions in this pass account for it
		s.Log.Info("scheduled pod", "pod", pod.Metadata.Name, "node", node)
		s.Recorder.Eventf(api.KindPod, pod.Metadata.Name, api.EventNormal, "Scheduled",
			"Successfully assigned %s to %s", pod.Metadata.Name, node)
	}
}

func (s *Scheduler) markUnschedulable(pod *api.Pod, reason string) {
	if pod.Status.Reason == "Unschedulable" && pod.Status.Message == reason {
		return
	}
	_, err := store.Mutate[api.Pod](s.Store, pod.Metadata.Name, func(p *api.Pod) error {
		if p.Spec.NodeName != "" {
			return store.ErrNoChange
		}
		p.Status.Phase = api.PodPending
		p.Status.Reason = "Unschedulable"
		p.Status.Message = reason
		return nil
	})
	if err == nil {
		s.Recorder.Eventf(api.KindPod, pod.Metadata.Name, api.EventWarning, "FailedScheduling", "%s", reason)
	}
}

// Pick returns the best node for pod, or "" and a human readable reason.
// pods is the full list of pods, used to compute current node usage.
func Pick(pod *api.Pod, nodes []*api.Node, pods []*api.Pod) (string, string) {
	type usage struct {
		res   api.ResourceList
		ports map[int]bool
		owned int // pods of the same owner
	}
	used := map[string]*usage{}
	get := func(node string) *usage {
		u := used[node]
		if u == nil {
			u = &usage{ports: map[int]bool{}}
			used[node] = u
		}
		return u
	}
	owner := ownerUID(pod)
	for _, p := range pods {
		if p.Spec.NodeName == "" || p.IsTerminal() || p.Metadata.UID == pod.Metadata.UID {
			continue
		}
		u := get(p.Spec.NodeName)
		u.res = u.res.Add(p.Spec.Resources.Requests)
		for _, port := range p.Spec.Ports {
			if port.HostPort > 0 {
				u.ports[port.HostPort] = true
			}
		}
		if owner != "" && ownerUID(p) == owner {
			u.owned++
		}
	}

	sorted := append([]*api.Node(nil), nodes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Metadata.Name < sorted[j].Metadata.Name })

	req := pod.Spec.Resources.Requests
	reasons := map[string]int{}
	best, bestScore := "", 0.0
	for _, n := range sorted {
		u := get(n.Metadata.Name)
		capacity := n.Status.Capacity
		free := api.ResourceList{CPU: capacity.CPU - u.res.CPU, Memory: capacity.Memory - u.res.Memory}
		switch {
		case !n.IsReady():
			reasons["node(s) not ready"]++
			continue
		case n.Spec.Unschedulable:
			reasons["node(s) unschedulable"]++
			continue
		case !api.MatchLabels(pod.Spec.NodeSelector, n.Metadata.Labels):
			reasons["node(s) didn't match node selector"]++
			continue
		case req.CPU > free.CPU:
			reasons["insufficient cpu"]++
			continue
		case req.Memory > free.Memory:
			reasons["insufficient memory"]++
			continue
		case portConflict(pod, u.ports):
			reasons["node(s) didn't have free ports"]++
			continue
		}
		score := (fraction(int64(free.CPU-req.CPU), int64(capacity.CPU)) +
			fraction(int64(free.Memory-req.Memory), int64(capacity.Memory))) / 2 * 100
		score -= spreadPenalty * float64(u.owned)
		if best == "" || score > bestScore {
			best, bestScore = n.Metadata.Name, score
		}
	}
	if best != "" {
		return best, ""
	}
	if len(nodes) == 0 {
		return "", "0/0 nodes are available: no nodes registered"
	}
	parts := make([]string, 0, len(reasons))
	for r, n := range reasons {
		parts = append(parts, fmt.Sprintf("%d %s", n, r))
	}
	sort.Strings(parts)
	return "", fmt.Sprintf("0/%d nodes are available: %s", len(nodes), strings.Join(parts, ", "))
}

func fraction(a, b int64) float64 {
	if b <= 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func portConflict(pod *api.Pod, used map[int]bool) bool {
	for _, p := range pod.Spec.Ports {
		if p.HostPort > 0 && used[p.HostPort] {
			return true
		}
	}
	return false
}

func ownerUID(p *api.Pod) string {
	if ref := p.Metadata.Owner(api.KindReplicaSet); ref != nil {
		return ref.UID
	}
	return ""
}
