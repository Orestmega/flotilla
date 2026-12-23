// Package apiserver exposes the cluster state over a REST API.
//
//	GET    /api/v1/{resource}                list (?labelSelector=, ?nodeName= for pods)
//	POST   /api/v1/{resource}                create
//	GET    /api/v1/{resource}/{name}         get
//	PUT    /api/v1/{resource}/{name}         replace spec, labels and annotations
//	DELETE /api/v1/{resource}/{name}         delete (pods: graceful unless ?force=true)
//	PUT    /api/v1/{resource}/{name}/status  replace status (agents, heartbeats)
//	GET    /api/v1/pods/{name}/log           stream logs (?follow=true&tail=N)
//	GET    /api/v1/deployments|daemonsets|jobs/{name}/log
//	                                         logs of all instances as one stream (also ?format=json)
//	POST   /api/v1/deployments/{name}/scale|rollback|restart
//	GET    /api/v1/events                    list events (?kind=&name=)
//	POST   /api/v1/events                    record an event
//	GET    /api/v1/watch                     server-sent events stream (?kind=Pod,Node)
package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/internal/version"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/audit"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/metrics"
	"github.com/Orestmega/flotilla/pkg/secretbox"
	"github.com/Orestmega/flotilla/pkg/store"
)

const maxBodySize = 1 << 20

// Options configures optional features of the API server.
type Options struct {
	// UI, if set, is served at "/".
	UI http.Handler
	// AgentToken returns the token sent to agents when proxying logs.
	AgentToken func() string
	// DemoCommand is the command of the built-in demo app. If empty,
	// POST /api/v1/demo is disabled.
	DemoCommand []string
	// Info returns extra fields for GET /api/v1/info (e.g. addresses).
	Info func() map[string]any
	// Secrets encrypts sensitive fields at rest (nil = plain text).
	Secrets *secretbox.Box
	// Metrics stores usage samples reported by agents.
	Metrics *metrics.Store
	// GitPull deploys the newest commit of a Git-backed deployment.
	GitPull func(ctx context.Context, name string) (string, error)
	// NotifyTest sends a test message through a notification channel.
	NotifyTest func(ctx context.Context, name string) error
	// Audit records who changed what (nil = no audit log).
	Audit *audit.Log
	// Access returns the access checker for a request's caller. Nil lets
	// everyone do everything (tests and --insecure-no-auth).
	Access func(r *http.Request) Checker
	// StillValid reports whether the account behind an open request may
	// still be used. Nil means always.
	StillValid func(r *http.Request) bool
	// KeepAdmin runs change, which replaces the role or role binding with
	// this name by next (nil = deletes it), unless that would take the last
	// cluster admin away. Nil runs every change.
	KeepAdmin func(kind, name string, next api.Object, change func() error) error
}

// Server is the HTTP API of the control plane.
type Server struct {
	store        store.Store
	recorder     *events.Recorder
	log          *slog.Logger
	mux          *http.ServeMux
	client       *http.Client // used to reach agents (logs)
	agentClients sync.Map     // agent certificate fingerprint -> *http.Client
	opts         Options
}

// New creates the API server.
func New(s store.Store, rec *events.Recorder, log *slog.Logger, opts Options) *Server {
	srv := &Server{store: s, recorder: rec, log: log, mux: http.NewServeMux(), client: &http.Client{}, opts: opts}
	m := srv.mux
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	m.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"version": version.Version, "commit": version.Commit})
	})
	m.HandleFunc("GET /api/v1/info", srv.handleInfo)
	m.HandleFunc("POST /api/v1/apply", srv.handleApply)
	m.HandleFunc("POST /api/v1/demo", srv.handleDemo)
	m.HandleFunc("GET /api/v1/watch", srv.handleWatch)
	m.HandleFunc("POST /api/v1/metrics", srv.handlePostMetrics)
	m.HandleFunc("GET /api/v1/metrics", srv.handleMetrics)
	m.HandleFunc("GET /api/v1/metrics/{resource}/{name}", srv.handleMetricSeries)
	m.HandleFunc("POST /api/v1/deployments/{name}/pull", srv.handleGitPull)
	m.HandleFunc("POST /api/v1/cronjobs/{name}/run", srv.handleCronJobRun)
	m.HandleFunc("POST /api/v1/jobs/{name}/rerun", srv.handleJobRerun)
	m.HandleFunc("POST /api/v1/notificationchannels/{name}/test", srv.handleNotifyTest)
	m.HandleFunc("GET /api/v1/audit", srv.handleAudit)
	m.HandleFunc("GET /api/v1/events", srv.handleListEvents)
	m.HandleFunc("POST /api/v1/events", srv.handleCreateEvent)
	m.HandleFunc("GET /api/v1/{resource}", srv.handleList)
	m.HandleFunc("POST /api/v1/{resource}", srv.handleCreate)
	m.HandleFunc("GET /api/v1/{resource}/{name}", srv.handleGet)
	m.HandleFunc("PUT /api/v1/{resource}/{name}", srv.handleUpdate)
	m.HandleFunc("DELETE /api/v1/{resource}/{name}", srv.handleDelete)
	m.HandleFunc("PUT /api/v1/{resource}/{name}/status", srv.handleUpdateStatus)
	m.HandleFunc("GET /api/v1/pods/{name}/log", srv.handlePodLog)
	m.HandleFunc("GET /api/v1/deployments/{name}/log", srv.workloadLog(api.KindDeployment))
	m.HandleFunc("GET /api/v1/daemonsets/{name}/log", srv.workloadLog(api.KindDaemonSet))
	m.HandleFunc("GET /api/v1/jobs/{name}/log", srv.workloadLog(api.KindJob))
	m.HandleFunc("POST /api/v1/deployments/{name}/scale", srv.handleScale)
	m.HandleFunc("POST /api/v1/deployments/{name}/rollback", srv.handleRollback)
	m.HandleFunc("POST /api/v1/deployments/{name}/restart", srv.handleRestart)
	if opts.UI != nil {
		m.Handle("/", opts.UI)
	}
	return srv
}

// ServeHTTP implements http.Handler with logging and panic recovery.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	defer func() {
		if v := recover(); v != nil {
			s.log.Error("panic in handler", "panic", v, "stack", string(debug.Stack()))
			writeError(rec, http.StatusInternalServerError, "InternalError", "internal server error")
		}
		level := slog.LevelDebug
		if rec.status >= 500 {
			level = slog.LevelWarn
		}
		s.log.Log(r.Context(), level, "request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration", time.Since(start))
	}()
	s.mux.ServeHTTP(rec, r)
}

// ---------------------------------------------------------------- CRUD

func (s *Server) resource(w http.ResponseWriter, r *http.Request) (api.ResourceInfo, bool) {
	ri, ok := api.LookupResource(r.PathValue("resource"))
	if !ok {
		writeError(w, http.StatusNotFound, "NotFound", fmt.Sprintf("unknown resource %q", r.PathValue("resource")))
	}
	return ri, ok
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	ri, ok := s.resource(w, r)
	if !ok {
		return
	}
	sel, err := api.ParseSelector(r.URL.Query().Get("labelSelector"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	nodeName := r.URL.Query().Get("nodeName")
	access := s.checker(r)
	if !access.AllowedSomewhere("list", ri.Plural) {
		forbid(w, r, "list", ri.Plural, "")
		return
	}
	raws, err := s.store.List(ri.Kind)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	items := make([]api.Object, 0, len(raws))
	for _, raw := range raws {
		obj := ri.New()
		if err := json.Unmarshal(raw, obj); err != nil {
			writeStoreError(w, err)
			return
		}
		// One lost value must not hide everything else.
		if err := s.open(obj); err != nil {
			if ch, ok := obj.(*api.NotificationChannel); ok {
				ch.Status.LastError = err.Error()
			}
		}
		if !sel.Matches(obj.GetObjectMeta().Labels) || !access.Allowed("list", ri.Plural, api.ProjectOf(obj.GetObjectMeta())) {
			continue
		}
		if p, isPod := obj.(*api.Pod); isPod && nodeName != "" && p.Spec.NodeName != nodeName {
			continue
		}
		items = append(items, obj)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].GetObjectMeta().Name < items[j].GetObjectMeta().Name })
	writeJSON(w, http.StatusOK, api.List[api.Object]{Kind: ri.Kind + "List", Items: items})
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	ri, ok := s.resource(w, r)
	if !ok {
		return
	}
	obj := ri.New()
	if err := s.store.Get(ri.Kind, r.PathValue("name"), obj); err != nil {
		writeStoreError(w, err)
		return
	}
	if !s.authorize(w, r, "get", ri.Plural, api.ProjectOf(obj.GetObjectMeta())) {
		return
	}
	if err := s.open(obj); err != nil {
		writeStoreError(w, err)
		return
	}
	if r.URL.Query().Get("format") == "manifest" {
		b, err := api.ManifestYAML(obj)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(b)
		return
	}
	writeJSON(w, http.StatusOK, obj)
}

func (s *Server) decode(w http.ResponseWriter, r *http.Request, ri api.ResourceInfo) (api.Object, bool) {
	obj := ri.New()
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodySize)).Decode(obj); err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "invalid JSON body: "+err.Error())
		return nil, false
	}
	if k := obj.GetTypeMeta().Kind; k != "" && k != ri.Kind {
		writeError(w, http.StatusBadRequest, "BadRequest", fmt.Sprintf("kind %q does not match resource %q", k, ri.Plural))
		return nil, false
	}
	return obj, true
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	ri, ok := s.resource(w, r)
	if !ok {
		return
	}
	obj, ok := s.decode(w, r, ri)
	if !ok {
		return
	}
	note(r, obj.GetObjectMeta().Name, api.ProjectOf(obj.GetObjectMeta()), "")
	if !s.authorize(w, r, "create", ri.Plural, api.ProjectOf(obj.GetObjectMeta())) {
		return
	}
	if err := s.admit(s.checker(r), obj); err != nil {
		writeStoreError(w, err)
		return
	}
	if err := s.createObject(obj); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, obj)
}

// createObject applies defaults, validates and stores a new object.
func (s *Server) createObject(obj api.Object) error {
	meta := obj.GetObjectMeta()
	meta.UID, meta.ResourceVersion, meta.Generation = "", 0, 1
	meta.DeletionTimestamp = nil
	meta.CreationTimestamp = time.Now().UTC()
	if obj.GetKind() != api.KindNode { // nodes register together with their status
		api.ResetStatus(obj)
	}
	if p, isPod := obj.(*api.Pod); isPod {
		p.Status.Phase = api.PodPending
	}
	api.SetDefaults(obj)
	if err := api.Validate(obj); err != nil {
		return err
	}
	s.seal(obj)
	err := s.store.Create(obj)
	_ = s.open(obj) // the response shows plain values
	return err
}

// handleUpdate replaces the user-controlled parts of an object: spec, labels
// and annotations. Status and system metadata are preserved. If the request
// carries a resourceVersion it must match (optimistic locking).
func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	ri, ok := s.resource(w, r)
	if !ok {
		return
	}
	obj, ok := s.decode(w, r, ri)
	if !ok {
		return
	}
	name := r.PathValue("name")
	meta := obj.GetObjectMeta()
	if meta.Name == "" {
		meta.Name = name
	}
	if meta.Name != name {
		writeError(w, http.StatusBadRequest, "BadRequest", "metadata.name does not match the URL")
		return
	}
	if !s.authorizeObject(w, r, "update", ri.Plural, ri.Kind, name) || !s.authorize(w, r, "update", ri.Plural, api.ProjectOf(meta)) {
		return
	}
	if cur := ri.New(); s.store.Get(ri.Kind, name, cur) == nil {
		_ = s.open(cur)
		next := ri.New()
		if b, err := json.Marshal(obj); err == nil && json.Unmarshal(b, next) == nil {
			api.SetDefaults(next)
			note(r, name, api.ProjectOf(meta), describeChange(cur, next))
		}
	}
	if err := s.admit(s.checker(r), obj); err != nil {
		writeStoreError(w, err)
		return
	}
	result, _, err := s.updateObject(obj)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// updateObject merges obj into the stored object of the same name. It
// returns the resulting object and whether anything changed.
func (s *Server) updateObject(obj api.Object) (api.Object, bool, error) {
	ri, _ := api.LookupResource(obj.GetKind())
	meta := obj.GetObjectMeta()
	requestedRV := meta.ResourceVersion
	api.SetDefaults(obj)
	if err := api.Validate(obj); err != nil {
		return nil, false, err
	}
	for attempt := 0; attempt < 10; attempt++ {
		cur := ri.New()
		if err := s.store.Get(ri.Kind, meta.Name, cur); err != nil {
			return nil, false, err
		}
		_ = s.open(cur) // a lost value can be entered again
		cm := cur.GetObjectMeta()
		if requestedRV != 0 && requestedRV != cm.ResourceVersion {
			return nil, false, store.ErrConflict
		}
		if err := protectBuiltin(cur); err != nil {
			return nil, false, err
		}
		if err := checkImmutable(cur, obj); err != nil {
			return nil, false, err
		}
		meta.UID, meta.CreationTimestamp, meta.DeletionTimestamp = cm.UID, cm.CreationTimestamp, cm.DeletionTimestamp
		meta.ResourceVersion, meta.Generation = cm.ResourceVersion, cm.Generation
		if meta.OwnerReferences == nil {
			meta.OwnerReferences = cm.OwnerReferences
		}
		api.CopyStatus(obj, cur)
		specChanged := !api.SpecEqual(cur, obj)
		if !specChanged && api.JSONEqual(meta, cm) {
			return cur, false, nil // nothing to do
		}
		if specChanged {
			meta.Generation++
		}
		s.seal(obj)
		err := s.keepAdmin(ri.Kind, meta.Name, obj, func() error { return s.store.Update(obj) })
		_ = s.open(obj)
		if err == nil {
			return obj, true, nil
		}
		if !errors.Is(err, store.ErrConflict) || requestedRV != 0 {
			return nil, false, err
		}
	}
	return nil, false, store.ErrConflict
}

func checkImmutable(cur, next api.Object) error {
	switch c := cur.(type) {
	case *api.Deployment:
		n := next.(*api.Deployment)
		if !api.JSONEqual(c.Spec.Selector, n.Spec.Selector) {
			return &api.ValidationError{Problems: []string{"spec.selector: field is immutable"}}
		}
	case *api.Pod:
		n := next.(*api.Pod)
		if n.Spec.NodeName == "" {
			n.Spec.NodeName = c.Spec.NodeName // binding is owned by the scheduler
		}
	}
	return nil
}

// handleUpdateStatus replaces the status of an object. For nodes it doubles
// as the heartbeat endpoint.
func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	ri, ok := s.resource(w, r)
	if !ok {
		return
	}
	in, ok := s.decode(w, r, ri)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if !s.authorizeObject(w, r, "update", ri.Plural+"/status", ri.Kind, name) {
		return
	}
	for attempt := 0; attempt < 10; attempt++ {
		cur := ri.New()
		if err := s.store.Get(ri.Kind, name, cur); err != nil {
			writeStoreError(w, err)
			return
		}
		if uid := in.GetObjectMeta().UID; uid != "" && uid != cur.GetObjectMeta().UID {
			writeError(w, http.StatusConflict, "Conflict", "UID mismatch: the object was replaced")
			return
		}
		api.CopyStatus(cur, in)
		if n, isNode := cur.(*api.Node); isNode {
			n.Status.LastHeartbeat = time.Now().UTC()
			if n.Status.State != api.NodeReady {
				s.log.Info("node is ready", "node", name)
				s.recorder.Eventf(api.KindNode, name, api.EventNormal, "NodeReady", "Node %s is ready", name)
			}
			n.Status.State = api.NodeReady
			n.Status.Message = ""
		}
		err := s.store.Update(cur)
		if err == nil {
			writeJSON(w, http.StatusOK, cur)
			return
		}
		if !errors.Is(err, store.ErrConflict) {
			writeStoreError(w, err)
			return
		}
	}
	writeStoreError(w, store.ErrConflict)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	ri, ok := s.resource(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	obj := ri.New()
	if err := s.store.Get(ri.Kind, name, obj); err != nil {
		writeStoreError(w, err)
		return
	}
	note(r, name, api.ProjectOf(obj.GetObjectMeta()), "")
	if !s.authorize(w, r, "delete", ri.Plural, api.ProjectOf(obj.GetObjectMeta())) {
		return
	}
	if err := protectBuiltin(obj); err != nil {
		writeStoreError(w, err)
		return
	}
	force := r.URL.Query().Get("force") == "true"
	var err error
	if ri.Kind == api.KindPod && !force {
		err = terminatePod(s.store, name)
	} else {
		err = s.keepAdmin(ri.Kind, name, nil, func() error { return s.store.Delete(ri.Kind, name) })
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, obj)
}

// ---------------------------------------------------------------- events & watch

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	if !s.checker(r).AllowedSomewhere("list", "events") {
		forbid(w, r, "list", "events", "")
		return
	}
	q := r.URL.Query()
	kind := q.Get("kind")
	if ri, ok := api.LookupResource(kind); ok {
		kind = ri.Kind
	}
	writeJSON(w, http.StatusOK, api.List[api.Event]{Kind: "EventList", Items: s.recorder.List(kind, q.Get("name"))})
}

func (s *Server) handleCreateEvent(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, "create", "events", "") {
		return
	}
	var ev api.Event
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodySize)).Decode(&ev); err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	if ev.InvolvedObject.Kind == "" || ev.InvolvedObject.Name == "" || ev.Reason == "" {
		writeError(w, http.StatusUnprocessableEntity, "Invalid", "involvedObject and reason are required")
		return
	}
	s.recorder.Add(ev)
	w.WriteHeader(http.StatusAccepted)
}

// handleWatch streams store changes as server-sent events.
func (s *Server) handleWatch(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "InternalError", "streaming unsupported")
		return
	}
	kinds := map[string]bool{}
	for _, k := range splitComma(r.URL.Query().Get("kind")) {
		if ri, ok := api.LookupResource(k); ok {
			kinds[ri.Kind] = true
		}
	}
	access := s.checker(r)
	events, cancel := s.store.Subscribe(4096)
	defer cancel()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, ": connected\n\n")
	flusher.Flush()

	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	recheck := time.NewTicker(recheckInterval)
	defer recheck.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-recheck.C:
			if !s.stillValid(r) {
				return
			}
			access = s.checker(r) // pick up role changes
		case ev, ok := <-events:
			if !ok {
				return // client was too slow; it will reconnect and re-list
			}
			if len(kinds) > 0 && !kinds[ev.Kind] {
				continue
			}
			if ri, ok := api.LookupResource(ev.Kind); !ok || !access.Allowed("watch", ri.Plural, watchProject(ev.Object)) {
				continue
			}
			data, _ := json.Marshal(ev)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// ---------------------------------------------------------------- helpers

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the connection (write deadlines).
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, code int, reason, msg string) {
	writeJSON(w, code, api.Status{Kind: "Status", Code: code, Reason: reason, Message: msg})
}

func writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "NotFound", err.Error())
	case errors.Is(err, store.ErrAlreadyExists):
		writeError(w, http.StatusConflict, "AlreadyExists", err.Error())
	case errors.Is(err, auth.ErrLastAdmin):
		writeError(w, http.StatusConflict, "LastAdmin", err.Error())
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "Conflict", err.Error())
	case api.IsValidationError(err):
		writeError(w, http.StatusUnprocessableEntity, "Invalid", err.Error())
	case errors.Is(err, errBuiltin), errors.Is(err, errForbidden):
		writeError(w, http.StatusForbidden, "Forbidden", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "InternalError", err.Error())
	}
}

func splitComma(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}
