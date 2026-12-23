package apiserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/store"
)

var terminatePod = controller.TerminatePod

// ScaleRequest is the body of POST /deployments/{name}/scale.
type ScaleRequest struct {
	Replicas int `json:"replicas"`
}

// RollbackRequest is the body of POST /deployments/{name}/rollback.
// ToRevision 0 means "the previous revision".
type RollbackRequest struct {
	ToRevision int64 `json:"toRevision"`
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodySize)).Decode(v); err != nil && err != io.EOF {
		writeError(w, http.StatusBadRequest, "BadRequest", "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func (s *Server) handleScale(w http.ResponseWriter, r *http.Request) {
	var req ScaleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Replicas < 0 {
		writeError(w, http.StatusUnprocessableEntity, "Invalid", "replicas must not be negative")
		return
	}
	if !s.authorizeObject(w, r, "update", "deployments", api.KindDeployment, r.PathValue("name")) {
		return
	}
	before := 0
	d, err := store.Mutate[api.Deployment](s.store, r.PathValue("name"), func(d *api.Deployment) error {
		before = d.DesiredReplicas()
		if d.DesiredReplicas() == req.Replicas {
			return store.ErrNoChange
		}
		n := req.Replicas
		d.Spec.Replicas = &n
		d.Metadata.Generation++
		return nil
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	note(r, d.Metadata.Name, api.ProjectOf(&d.Metadata), fmt.Sprintf("replicas: %d → %d", before, req.Replicas))
	s.recorder.Eventf(api.KindDeployment, d.Metadata.Name, api.EventNormal, "Scaled", "Scaled to %d replicas", req.Replicas)
	writeJSON(w, http.StatusOK, d)
}

// handleRollback restores the pod template of an earlier revision. The
// deployment controller then performs a normal rolling update to it.
func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	var req RollbackRequest
	if !decodeBody(w, r, &req) {
		return
	}
	name := r.PathValue("name")
	d, err := store.Get[api.Deployment](s.store, name)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	note(r, name, api.ProjectOf(&d.Metadata), "")
	if req.ToRevision > 0 {
		note(r, "", "", fmt.Sprintf("to version %d", req.ToRevision))
	}
	if !s.authorize(w, r, "update", "deployments", api.ProjectOf(&d.Metadata)) {
		return
	}
	history, err := s.revisionHistory(d)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	current := api.TemplateHash(&d.Spec.Template)
	var target *api.ReplicaSet
	if req.ToRevision > 0 {
		for _, rs := range history {
			if api.Revision(rs) == req.ToRevision {
				target = rs
			}
		}
	} else {
		// newest revision whose template differs from the current one
		for i := len(history) - 1; i >= 0; i-- {
			if history[i].Metadata.Labels[api.LabelPodTemplateHash] != current {
				target = history[i]
				break
			}
		}
	}
	if target == nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "no matching revision found in rollout history")
		return
	}
	tmpl := api.DeepCopy(&target.Spec.Template)
	delete(tmpl.Metadata.Labels, api.LabelPodTemplateHash)

	updated, err := store.Mutate[api.Deployment](s.store, name, func(d *api.Deployment) error {
		if api.JSONEqual(d.Spec.Template, *tmpl) {
			return store.ErrNoChange
		}
		d.Spec.Template = *tmpl
		d.Metadata.Generation++
		// Like Kubernetes, restore the change cause of the target revision.
		d.Metadata.Annotations = api.CopyMap(d.Metadata.Annotations)
		if cause := target.Metadata.Annotations[api.AnnotationChangeCause]; cause != "" {
			d.Metadata.Annotations[api.AnnotationChangeCause] = cause
		} else {
			delete(d.Metadata.Annotations, api.AnnotationChangeCause)
		}
		return nil
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.recorder.Eventf(api.KindDeployment, name, api.EventNormal, "DeploymentRollback", "Rolled back to revision %d", api.Revision(target))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) revisionHistory(d *api.Deployment) ([]*api.ReplicaSet, error) {
	rss, err := store.List[api.ReplicaSet](s.store)
	if err != nil {
		return nil, err
	}
	var out []*api.ReplicaSet
	for _, rs := range rss {
		if ref := rs.Metadata.Owner(api.KindDeployment); ref != nil && ref.UID == d.Metadata.UID {
			out = append(out, rs)
		}
	}
	sort.Slice(out, func(i, j int) bool { return api.Revision(out[i]) < api.Revision(out[j]) })
	return out, nil
}

// handleRestart triggers a rolling restart by stamping the pod template.
func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeObject(w, r, "update", "deployments", api.KindDeployment, r.PathValue("name")) {
		return
	}
	d, err := store.Mutate[api.Deployment](s.store, r.PathValue("name"), func(d *api.Deployment) error {
		d.Spec.Template.Metadata.Annotations = api.CopyMap(d.Spec.Template.Metadata.Annotations)
		d.Spec.Template.Metadata.Annotations[api.AnnotationRestartedAt] = time.Now().UTC().Format(time.RFC3339Nano)
		d.Metadata.Generation++
		return nil
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.recorder.Eventf(api.KindDeployment, d.Metadata.Name, api.EventNormal, "RolloutRestart", "Rolling restart requested")
	writeJSON(w, http.StatusOK, d)
}

// handlePodLog proxies a log stream from the agent running the pod.
func (s *Server) handlePodLog(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	pod, err := store.Get[api.Pod](s.store, name)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !s.authorize(w, r, "get", "pods/log", api.ProjectOf(&pod.Metadata)) {
		return
	}
	if pod.Spec.NodeName == "" {
		writeError(w, http.StatusBadRequest, "BadRequest", fmt.Sprintf("pod %s is not scheduled yet", name))
		return
	}
	node, err := store.Get[api.Node](s.store, pod.Spec.NodeName)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if node.Status.Address == "" || !node.IsReady() {
		writeError(w, http.StatusServiceUnavailable, "Unavailable", fmt.Sprintf("node %s is not reachable", node.Metadata.Name))
		return
	}
	q := url.Values{}
	q.Set("follow", strconv.FormatBool(r.URL.Query().Get("follow") == "true"))
	if tail := r.URL.Query().Get("tail"); tail != "" {
		q.Set("tail", tail)
	}
	scheme, httpc := "http", s.client
	if fp := node.Status.APICertSHA256; fp != "" {
		scheme, httpc = "https", s.agentClient(fp)
	}
	target := fmt.Sprintf("%s://%s/pods/%s/log?%s", scheme, node.Status.Address, url.PathEscape(name), q.Encode())
	ctx, cancel := s.whileAllowed(r, "get", "pods/log", api.ProjectOf(&pod.Metadata))
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	if s.opts.AgentToken != nil {
		req.Header.Set("Authorization", "Bearer "+s.opts.AgentToken())
	}
	resp, err := httpc.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "AgentUnreachable", err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		// The agent does not know the cluster token. Passed on as it is, this
		// would tell the caller that their own session is over.
		writeError(w, http.StatusBadGateway, "AgentRefused",
			fmt.Sprintf("the agent on computer %s has an old cluster token; restart it with the current one", node.Metadata.Name))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}
