package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Orestmega/flotilla/internal/text"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/audit"
)

// note adds the target object, its project and a short description of the
// change to the audit entry of the request (if it is being audited).
func note(r *http.Request, name, project, detail string) {
	e := audit.From(r.Context())
	if e == nil {
		return
	}
	if name != "" {
		e.Name = name
	}
	if project != "" {
		e.Project = project
	}
	if detail != "" {
		e.Detail = detail
	}
}

// noteApplied adds what an apply did to one object of its manifest.
func noteApplied(r *http.Request, obj api.Object, change string, allowed bool) {
	ri, _ := api.LookupResource(obj.GetKind())
	meta := obj.GetObjectMeta()
	code := http.StatusOK
	if !allowed {
		code = http.StatusForbidden
	}
	audit.From(r.Context()).AddPart(audit.Entry{
		Resource: ri.Plural, Name: meta.Name, Project: api.ProjectOf(meta), Detail: change, Code: code, Allowed: allowed,
	})
}

// handleAudit lists the audit log: GET /api/v1/audit?user=&resource=&name=&limit=
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, "list", "audit", "") {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	resource := q.Get("resource")
	if ri, ok := api.LookupResource(resource); ok {
		resource = ri.Plural
	}
	items := s.opts.Audit.List(audit.Query{User: q.Get("user"), Resource: resource, Name: q.Get("name"), Limit: limit})
	writeJSON(w, http.StatusOK, map[string]any{"kind": "AuditList", "items": items})
}

// sensitive kinds never show values in the audit log, only what changed.
func sensitive(obj api.Object) bool {
	switch obj.(type) {
	case *api.Secret, *api.NotificationChannel:
		return true
	}
	return false
}

// secretName matches the usual names of variables with a password or token.
var secretName = regexp.MustCompile(`(?i)passw|secret|token|credential|api_?key|(^|[^a-z])(key|pass|pwd)([^a-z]|$)`)

// holdsSecret guesses whether the changed value at path is a password that
// somebody put into a plain variable instead of a Secret.
func holdsSecret(obj api.Object, path string) bool {
	_, name, isVariable := strings.Cut(path, "env ")
	if _, isConfig := obj.(*api.ConfigMap); isConfig {
		name, isVariable = path, true
	}
	// "env X.valueFrom.secretKeyRef.name" only says where the secret is.
	return isVariable && !strings.Contains(name, ".valueFrom.") && secretName.MatchString(name)
}

// describeChange summarises how next differs from cur, e.g.
// "replicas: 2 → 3, env VERSION: v1 → v2".
func describeChange(cur, next api.Object) string {
	before, after := map[string]string{}, map[string]string{}
	flatten("", toAny(api.SpecOf(cur)), before)
	flatten("", toAny(api.SpecOf(next)), after)
	flatten("labels", toAny(cur.GetObjectMeta().Labels), before)
	flatten("labels", toAny(next.GetObjectMeta().Labels), after)
	keys := map[string]bool{}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	var changed []string
	for k := range keys {
		if before[k] != after[k] {
			changed = append(changed, k)
		}
	}
	if len(changed) == 0 {
		return ""
	}
	sort.Strings(changed)
	hide := sensitive(next)
	const show = 4
	parts := make([]string, 0, show+1)
	for i, k := range changed {
		if i == show {
			parts = append(parts, fmt.Sprintf("+%d more", len(changed)-show))
			break
		}
		if hide || holdsSecret(next, k) {
			parts = append(parts, k+" changed")
			continue
		}
		parts = append(parts, fmt.Sprintf("%s: %s → %s", k, short(before[k]), short(after[k])))
	}
	return strings.Join(parts, ", ")
}

func toAny(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// flatten turns nested JSON into "path: value" pairs. Lists of named
// items (env, ports, volumes) are keyed by name, so "env VERSION" reads
// better than "template.spec.env[1].value".
func flatten(prefix string, v any, out map[string]string) {
	join := func(k string) string {
		if prefix == "" {
			return k
		}
		return prefix + "." + k
	}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			flatten(join(k), val, out)
		}
	case []any:
		for i, item := range x {
			key := fmt.Sprintf("%s[%d]", prefix, i)
			if m, ok := item.(map[string]any); ok {
				if n, ok := m["name"].(string); ok && n != "" {
					key = prefix + " " + n
					delete(m, "name")
					if val, ok := m["value"]; ok && len(m) == 1 {
						flatten(key, val, out)
						continue
					}
				}
			}
			flatten(key, item, out)
		}
	case nil:
	default:
		key := strings.TrimPrefix(prefix, "template.spec.")
		out[key] = fmt.Sprint(x)
	}
}

func short(s string) string {
	if s == "" {
		return "—"
	}
	return text.Shorten(text.HideCredentials(s), 40)
}
