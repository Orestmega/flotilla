package apiserver

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strconv"

	"github.com/Orestmega/flotilla/internal/version"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

// ApplyResult reports what happened to one object of an applied manifest.
type ApplyResult struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Action string `json:"action"` // created | configured | unchanged | failed
	Error  string `json:"error,omitempty"`
}

// handleApply creates or updates every object of a YAML/JSON manifest.
// It powers the YAML editor of the web UI.
func (s *Server) handleApply(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBodySize))
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	objs, err := api.ParseManifest(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidManifest", err.Error())
		return
	}
	if len(objs) == 0 {
		writeError(w, http.StatusBadRequest, "InvalidManifest", "the manifest is empty")
		return
	}
	access := s.checker(r)
	results := make([]ApplyResult, 0, len(objs))
	failed := false
	for _, obj := range objs {
		res := ApplyResult{Kind: obj.GetKind(), Name: obj.GetObjectMeta().Name}
		var change string
		res.Action, change, err = s.applyObject(access, obj)
		denied := errors.Is(err, errForbidden)
		if err != nil {
			failed = true
			res.Action, res.Error = "failed", err.Error()
		}
		results = append(results, res)
		if denied || err == nil && res.Action != "unchanged" {
			noteApplied(r, obj, change, !denied)
		}
	}
	code := http.StatusOK
	if failed {
		code = http.StatusUnprocessableEntity
	}
	writeJSON(w, code, map[string]any{"results": results})
}

// errForbidden is part of every error that means a missing permission.
var errForbidden = errors.New("forbidden")

// errDenied describes a refused part of an apply.
func errDenied(verb, resource, project string) error {
	where := "in the cluster"
	if project != "" {
		where = "in project " + project
	}
	return fmt.Errorf("%w: you may not %s %s %s", errForbidden, verb, resource, where)
}

// applyObject creates or updates obj. It returns what it did and, for an
// update, a description of the change.
func (s *Server) applyObject(access Checker, obj api.Object) (action, change string, err error) {
	ri, _ := api.LookupResource(obj.GetKind())
	project := api.ProjectOf(obj.GetObjectMeta())
	cur := ri.New()
	err = s.store.Get(ri.Kind, obj.GetObjectMeta().Name, cur)
	if errors.Is(err, store.ErrNotFound) {
		if !access.Allowed("create", ri.Plural, project) {
			return "", "", errDenied("create", ri.Plural, project)
		}
		if err := s.admit(access, obj); err != nil {
			return "", "", err
		}
		return "created", "", s.createObject(obj)
	}
	if err != nil {
		return "", "", err
	}
	if old := api.ProjectOf(cur.GetObjectMeta()); !access.Allowed("update", ri.Plural, old) || !access.Allowed("update", ri.Plural, project) {
		return "", "", errDenied("update", ri.Plural, project)
	}
	if err := s.admit(access, obj); err != nil {
		return "", "", err
	}
	if err := s.open(cur); err != nil {
		return "", "", err
	}
	obj.GetObjectMeta().ResourceVersion = 0 // last write wins
	_, changed, err := s.updateObject(obj)
	if !changed {
		return "unchanged", "", err
	}
	return "configured", describeChange(cur, obj), err
}

// DemoName is the name of the deployment and service created by POST /api/v1/demo.
const DemoName = "demo"

// handleDemo deploys the built-in demo app (3 replicas behind a service) so
// new users can see the whole system working with one click.
func (s *Server) handleDemo(w http.ResponseWriter, r *http.Request) {
	if len(s.opts.DemoCommand) == 0 {
		writeError(w, http.StatusNotFound, "NotFound", "the demo app is not available")
		return
	}
	if !s.authorize(w, r, "create", "deployments", "") || !s.authorize(w, r, "create", "services", "") {
		return
	}
	if _, err := store.Get[api.Deployment](s.store, DemoName); err == nil {
		writeError(w, http.StatusConflict, "AlreadyExists", "the demo app is already running")
		return
	}
	port, err := s.freeServicePort(8080, 8099)
	if err != nil {
		writeError(w, http.StatusConflict, "NoFreePort", err.Error())
		return
	}
	replicas := 3
	probe := func(delay int) *api.Probe {
		return &api.Probe{HTTPGet: &api.HTTPGetAction{Path: "/healthz", Port: "http"}, InitialDelaySeconds: delay, PeriodSeconds: 2}
	}
	d := &api.Deployment{
		Metadata: api.ObjectMeta{
			Name:        DemoName,
			Annotations: map[string]string{api.AnnotationChangeCause: "demo app"},
		},
		Spec: api.DeploymentSpec{
			Replicas: &replicas,
			Template: api.PodTemplate{
				Metadata: api.TemplateMeta{Labels: map[string]string{"app": DemoName}},
				Spec: api.PodSpec{
					Command: append([]string{}, s.opts.DemoCommand...),
					Env: []api.EnvVar{
						{Name: "VERSION", Value: "v1"},
						{Name: "MESSAGE", Value: "Hello from flotilla!"},
					},
					Ports:          []api.PortSpec{{Name: "http"}},
					Resources:      api.ResourceRequirements{Requests: api.ResourceList{CPU: 100, Memory: 32 << 20}},
					ReadinessProbe: probe(0),
					LivenessProbe:  probe(10),
				},
			},
			Strategy: api.DeploymentStrategy{RollingUpdate: &api.RollingUpdate{MaxSurge: "1", MaxUnavailable: "0"}},
		},
	}
	svc := &api.Service{
		Metadata: api.ObjectMeta{Name: DemoName},
		Spec: api.ServiceSpec{
			Selector: map[string]string{"app": DemoName},
			Ports:    []api.ServicePort{{Name: "http", Port: port, TargetPort: "http"}},
		},
	}
	if err := s.createObject(d); err != nil {
		writeStoreError(w, err)
		return
	}
	if _, _, err := s.applyObject(allowAll{}, svc); err != nil {
		writeStoreError(w, err)
		return
	}
	s.recorder.Eventf(api.KindDeployment, DemoName, api.EventNormal, "DemoCreated", "Demo app deployed, reachable on port %d", port)
	writeJSON(w, http.StatusCreated, map[string]any{"deployment": DemoName, "service": DemoName, "port": port})
}

// freeServicePort finds a port in [from, to] not used by any service and
// currently free on this machine.
func (s *Server) freeServicePort(from, to int) (int, error) {
	svcs, err := store.List[api.Service](s.store)
	if err != nil {
		return 0, err
	}
	used := map[int]bool{}
	for _, svc := range svcs {
		for _, p := range svc.Spec.Ports {
			used[p.Port] = true
		}
	}
	for p := from; p <= to; p++ {
		if used[p] {
			continue
		}
		ln, err := net.Listen("tcp", ":"+strconv.Itoa(p))
		if err != nil {
			continue
		}
		_ = ln.Close()
		return p, nil
	}
	return 0, fmt.Errorf("no free port between %d and %d", from, to)
}

// handleInfo returns version and environment details for the web UI.
func (s *Server) handleInfo(w http.ResponseWriter, _ *http.Request) {
	info := map[string]any{
		"version": version.Version,
		"commit":  version.Commit,
		"os":      runtime.GOOS,
		"arch":    runtime.GOARCH,
		"demo":    len(s.opts.DemoCommand) > 0,
	}
	if s.opts.Info != nil {
		for k, v := range s.opts.Info() {
			info[k] = v
		}
	}
	writeJSON(w, http.StatusOK, info)
}
