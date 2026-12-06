package controller

import (
	"context"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

// EndpointsController keeps service.status.endpoints in sync with the ready
// pods matching each service's selector.
type EndpointsController struct {
	Store store.Store
	Log   *slog.Logger
}

// Run starts the reconcile loop.
func (c *EndpointsController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindService, api.KindPod, api.KindNode}, 10*time.Second, c.ReconcileAll)
}

// ReconcileAll recomputes the endpoints of every service.
func (c *EndpointsController) ReconcileAll(ctx context.Context) {
	svcs, err := store.List[api.Service](c.Store)
	if err != nil {
		c.Log.Error("list services", "err", err)
		return
	}
	if len(svcs) == 0 {
		return
	}
	pods, err := store.List[api.Pod](c.Store)
	if err != nil {
		c.Log.Error("list pods", "err", err)
		return
	}
	nodes, err := store.List[api.Node](c.Store)
	if err != nil {
		c.Log.Error("list nodes", "err", err)
		return
	}
	readyNodes := map[string]bool{}
	for _, n := range nodes {
		readyNodes[n.Metadata.Name] = n.IsReady()
	}
	// Pods on an unreachable node stop receiving traffic right away, even
	// before they are evicted.
	var serving []*api.Pod
	for _, p := range pods {
		if readyNodes[p.Spec.NodeName] {
			serving = append(serving, p)
		}
	}
	sort.Slice(serving, func(i, j int) bool { return serving[i].Metadata.Name < serving[j].Metadata.Name })
	for _, svc := range svcs {
		eps := ComputeEndpoints(svc, serving)
		if api.JSONEqual(eps, svc.Status.Endpoints) {
			continue
		}
		_, err := store.Mutate[api.Service](c.Store, svc.Metadata.Name, func(cur *api.Service) error {
			cur.Status.Endpoints = eps
			return nil
		})
		logErr(c.Log, "update endpoints", store.IgnoreNotFound(err), "service", svc.Metadata.Name)
	}
}

// ComputeEndpoints returns the ready backends of a service.
func ComputeEndpoints(svc *api.Service, pods []*api.Pod) []api.Endpoint {
	var eps []api.Endpoint
	for _, p := range pods {
		if !p.IsReady() || !api.MatchLabels(svc.Spec.Selector, p.Metadata.Labels) {
			continue
		}
		addrs := map[string]string{}
		for _, sp := range svc.Spec.Ports {
			if port := resolveTargetPort(sp, p); port > 0 {
				addrs[sp.Key()] = net.JoinHostPort(p.Status.HostIP, strconv.Itoa(port))
			}
		}
		if len(addrs) > 0 {
			eps = append(eps, api.Endpoint{Pod: p.Metadata.Name, Node: p.Spec.NodeName, Addresses: addrs})
		}
	}
	return eps
}

func resolveTargetPort(sp api.ServicePort, p *api.Pod) int {
	target := sp.TargetPort
	if target == "" {
		if len(p.Spec.Ports) == 0 {
			return 0
		}
		target = p.Spec.Ports[0].Name
	}
	if n, err := strconv.Atoi(target); err == nil {
		return n
	}
	return p.Status.Ports[target]
}
