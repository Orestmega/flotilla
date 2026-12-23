package server

import (
	"net"
	"net/http"
	"strings"

	"github.com/Orestmega/flotilla/pkg/agent"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/audit"
	"github.com/Orestmega/flotilla/pkg/auth"
)

// auditRequests records every change made through the API (and every
// sign-in) in the audit log. Reads, agent heartbeats and other machine
// traffic are left out so the log shows what people and scripts did.
func (cp *ControlPlane) auditRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action, resource, name, ok := classify(r)
		if !ok || cp.audit == nil {
			next.ServeHTTP(w, r)
			return
		}
		e := &audit.Entry{Action: action, Resource: resource, Name: name, IP: remoteIP(r)}
		rec := &codeRecorder{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(audit.WithEntry(r.Context(), e)))
		if agentRoutine(r, e) {
			return
		}
		if action == "apply" {
			// One manifest can change many objects, and it can fail halfway.
			// Each change belongs to the history of its object.
			for _, part := range e.Parts() {
				cp.audit.Record(part)
			}
			return
		}
		e.Code = rec.code
		e.Allowed = rec.code != http.StatusForbidden
		switch {
		case rec.code < 300, rec.code == http.StatusForbidden:
		case action == "login" && rec.code == http.StatusUnauthorized:
			// Failed sign-ins are worth knowing about. Those that were
			// refused unchecked (429) are not: there can be any number of
			// them, and they would push everything else out of the log.
		default:
			return // nothing changed (bad input, conflict, not signed in...)
		}
		if e.User == "" && e.UserKind == "" {
			return
		}
		cp.audit.Record(*e)
	})
}

// agentRoutine reports whether a request is the everyday work of an agent:
// registering its computer and removing apps that have ended. Everybody who
// has the cluster token can call themselves an agent, so whatever else they
// do is recorded.
func agentRoutine(r *http.Request, e *audit.Entry) bool {
	if e.UserKind != auth.KindSystem || !strings.HasPrefix(r.UserAgent(), agent.AgentUserAgent) {
		return false
	}
	return e.Resource == "nodes" && e.Action != "delete" || e.Resource == "pods" && e.Action == "delete"
}

// classify maps a request to an audited action, or ok=false.
func classify(r *http.Request) (action, resource, name string, ok bool) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return "", "", "", false
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 3 || parts[0] != "api" {
		return "", "", "", false
	}
	switch parts[1] {
	case "auth":
		return classifyAuth(r.Method, parts[2:])
	case "v1":
	default:
		return "", "", "", false
	}
	p := parts[2:]
	if ri, ok := api.LookupResource(p[0]); ok {
		p[0] = ri.Plural // "deploy" and "deployment" are accepted as well
	}
	switch {
	case p[0] == "metrics" || p[0] == "events":
		return "", "", "", false // posted by agents
	case p[0] == "apply":
		return "apply", "manifest", "", true
	case p[0] == "demo":
		return "create", "deployments", "demo", true
	case len(p) == 1 && r.Method == http.MethodPost:
		return "create", p[0], "", true
	case len(p) == 2 && r.Method == http.MethodPut:
		return "update", p[0], p[1], true
	case len(p) == 2 && r.Method == http.MethodDelete:
		return "delete", p[0], p[1], true
	case len(p) == 3 && p[2] == "status":
		return "", "", "", false // reported by agents
	case len(p) == 3 && r.Method == http.MethodPost:
		return p[2], p[0], p[1], true // scale, rollback, restart, pull, run, rerun, test
	}
	return "", "", "", false
}

func classifyAuth(method string, p []string) (action, resource, name string, ok bool) {
	switch {
	case p[0] == "login", p[0] == "tokens" && method == http.MethodPost:
		return "login", "session", "", true
	case p[0] == "setup":
		return "setup", "users", "", true
	case p[0] == "join":
		return "join", "users", "", true
	case p[0] == "password":
		return "change-password", "users", "", true
	case p[0] == "token":
		return "rotate", "clustertoken", "", true
	case p[0] == "users", p[0] == "serviceaccounts", p[0] == "invites":
		switch {
		case method == http.MethodPost && len(p) == 1:
			return "create", p[0], "", true
		case method == http.MethodPost && len(p) == 3 && p[2] == "token":
			return "rotate", p[0], p[1], true
		case method == http.MethodPut && len(p) == 2:
			return "update", p[0], p[1], true
		case method == http.MethodDelete && len(p) == 2:
			return "delete", p[0], p[1], true
		}
	}
	return "", "", "", false
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type codeRecorder struct {
	http.ResponseWriter
	code int
}

func (c *codeRecorder) WriteHeader(code int) {
	c.code = code
	c.ResponseWriter.WriteHeader(code)
}

func (c *codeRecorder) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
