package apiserver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/store"
)

// ---------------------------------------------------------------- encryption at rest

// seal encrypts the sensitive fields of obj in place.
func (s *Server) seal(obj api.Object) {
	box := s.opts.Secrets
	if box == nil {
		return
	}
	switch o := obj.(type) {
	case *api.Secret:
		for k, v := range o.Data {
			o.Data[k] = box.Seal(v)
		}
		o.Unreadable = nil
	case *api.NotificationChannel:
		o.Spec.URL = box.Seal(o.Spec.URL)
		o.Spec.TelegramToken = box.Seal(o.Spec.TelegramToken)
	}
}

// open decrypts the sensitive fields of obj in place. Values that cannot be
// decrypted become empty, and the error says why. Whoever only needs the
// rest of the object can ignore it.
func (s *Server) open(obj api.Object) error {
	box := s.opts.Secrets
	if box == nil {
		return nil
	}
	switch o := obj.(type) {
	case *api.Secret:
		var lost error
		for k, v := range o.Data {
			plain, err := box.Open(v)
			if err != nil {
				lost = err
				o.Unreadable = append(o.Unreadable, k)
			}
			o.Data[k] = plain
		}
		slices.Sort(o.Unreadable)
		return lost
	case *api.NotificationChannel:
		var err1, err2 error
		o.Spec.URL, err1 = box.Open(o.Spec.URL)
		o.Spec.TelegramToken, err2 = box.Open(o.Spec.TelegramToken)
		return cmp.Or(err1, err2)
	}
	return nil
}

// ---------------------------------------------------------------- metrics

func (s *Server) handlePostMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, "create", "metrics", "") {
		return
	}
	var rep api.MetricsReport
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodySize)).Decode(&rep); err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	if s.opts.Metrics != nil {
		s.opts.Metrics.Record(rep)
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleMetrics returns the latest usage of every pod and node, plus the
// cluster-wide history for the overview chart.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, "get", "metrics", "") {
		return
	}
	m := s.opts.Metrics
	if m == nil {
		writeJSON(w, http.StatusOK, map[string]any{"pods": map[string]any{}, "nodes": map[string]any{}, "cluster": []any{}})
		return
	}
	pods, nodes := m.Latest()
	names := make([]string, 0, len(nodes))
	if list, err := store.List[api.Node](s.store); err == nil {
		for _, n := range list {
			names = append(names, n.Metadata.Name)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"pods": pods, "nodes": nodes, "cluster": m.SumNodes(names)})
}

// handleMetricSeries returns the history of a pod, node or app (deployment / daemon set).
func (s *Server) handleMetricSeries(w http.ResponseWriter, r *http.Request) {
	m := s.opts.Metrics
	if m == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	name := r.PathValue("name")
	switch r.PathValue("resource") {
	case "pods":
		project := "" // a pod that is gone needs cluster-wide access
		if p, err := store.Get[api.Pod](s.store, name); err == nil {
			project = api.ProjectOf(&p.Metadata)
		}
		if !s.authorize(w, r, "get", "pods", project) {
			return
		}
		writeJSON(w, http.StatusOK, m.PodSeries(name))
	case "nodes":
		if !s.authorize(w, r, "get", "nodes", "") {
			return
		}
		writeJSON(w, http.StatusOK, m.NodeSeries(name))
	case "deployments":
		d, err := store.Get[api.Deployment](s.store, name)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if !s.authorize(w, r, "get", "deployments", api.ProjectOf(&d.Metadata)) {
			return
		}
		pods, _ := store.List[api.Pod](s.store)
		rss, _ := store.List[api.ReplicaSet](s.store)
		var names []string
		for _, p := range controller.DeploymentPods(d, rss, pods) {
			names = append(names, p.Metadata.Name)
		}
		writeJSON(w, http.StatusOK, m.SumPods(names))
	default:
		writeError(w, http.StatusNotFound, "NotFound", "metrics are available for pods, nodes and deployments")
	}
}

// ---------------------------------------------------------------- actions

func (s *Server) handleGitPull(w http.ResponseWriter, r *http.Request) {
	if s.opts.GitPull == nil {
		writeError(w, http.StatusNotFound, "NotFound", "git deployments are not enabled")
		return
	}
	if !s.authorizeObject(w, r, "update", "deployments", api.KindDeployment, r.PathValue("name")) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	commit, err := s.opts.GitPull(ctx, r.PathValue("name"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeStoreError(w, err)
			return
		}
		writeError(w, http.StatusBadGateway, "GitError", err.Error())
		return
	}
	note(r, "", "", "commit "+commit[:min(7, len(commit))])
	writeJSON(w, http.StatusOK, map[string]string{"commit": commit})
}

// handleCronJobRun starts a job from a cron job right now.
func (s *Server) handleCronJobRun(w http.ResponseWriter, r *http.Request) {
	cj, err := store.Get[api.CronJob](s.store, r.PathValue("name"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !s.authorize(w, r, "create", "jobs", api.ProjectOf(&cj.Metadata)) {
		return
	}
	name := fmt.Sprintf("%s-manual-%d", cj.Metadata.Name, time.Now().Unix())
	if err := controller.CreateJobFromCronJob(s.store, cj, name); err != nil {
		writeStoreError(w, err)
		return
	}
	note(r, "", api.ProjectOf(&cj.Metadata), "started "+name)
	s.recorder.Eventf(api.KindCronJob, cj.Metadata.Name, api.EventNormal, "ManualRun", "Started job %s manually", name)
	writeJSON(w, http.StatusCreated, map[string]string{"job": name})
}

// handleJobRerun creates a fresh copy of a job.
func (s *Server) handleJobRerun(w http.ResponseWriter, r *http.Request) {
	j, err := store.Get[api.Job](s.store, r.PathValue("name"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !s.authorize(w, r, "create", "jobs", api.ProjectOf(&j.Metadata)) {
		return
	}
	base := j.Metadata.Name
	if i := strings.LastIndex(base, "-rerun-"); i > 0 {
		base = base[:i]
	}
	job := &api.Job{
		Metadata: api.ObjectMeta{
			Name:            fmt.Sprintf("%s-rerun-%d", base, time.Now().Unix()),
			Labels:          j.Metadata.Labels,
			Annotations:     j.Metadata.Annotations,
			OwnerReferences: j.Metadata.OwnerReferences,
		},
		Spec: j.Spec,
	}
	if err := s.createObject(job); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, job)
}

func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	if s.opts.NotifyTest == nil {
		writeError(w, http.StatusNotFound, "NotFound", "notifications are not enabled")
		return
	}
	if !s.authorize(w, r, "update", "notificationchannels", "") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.opts.NotifyTest(ctx, r.PathValue("name")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeStoreError(w, err)
			return
		}
		writeError(w, http.StatusBadGateway, "DeliveryFailed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
