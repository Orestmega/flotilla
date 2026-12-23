package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/pki"
	"github.com/Orestmega/flotilla/pkg/rbac"
	"github.com/Orestmega/flotilla/pkg/store"
)

// Checker answers access questions for the caller of one request (see
// package rbac). Every handler asks it before reading or changing state.
type Checker interface {
	// Allowed reports whether the caller may do verb on resource for an
	// object in project ("" = no project / the cluster).
	Allowed(verb, resource, project string) bool
	// AllowedSomewhere reports whether verb on resource is allowed in at
	// least one project or cluster-wide.
	AllowedSomewhere(verb, resource string) bool
	// Covers reports whether the caller may already do everything that
	// rules allow in project.
	Covers(rules []api.PolicyRule, project string) bool
}

type allowAll struct{}

func (allowAll) Allowed(string, string, string) bool  { return true }
func (allowAll) AllowedSomewhere(string, string) bool { return true }
func (allowAll) Covers([]api.PolicyRule, string) bool { return true }

func (s *Server) checker(r *http.Request) Checker {
	if s.opts.Access == nil {
		return allowAll{}
	}
	return s.opts.Access(r)
}

// recheckInterval is how often an open stream looks at the rights of its
// caller again. Without that, somebody whose account was deleted could go
// on watching for as long as they keep the page open.
const recheckInterval = 2 * time.Second

func (s *Server) stillValid(r *http.Request) bool {
	return s.opts.StillValid == nil || s.opts.StillValid(r)
}

// whileAllowed returns a context for a stream. It ends with the request, or
// soon after the caller loses the account or the right the stream needs.
func (s *Server) whileAllowed(r *http.Request, verb, resource, project string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(r.Context())
	go func() {
		recheck := time.NewTicker(recheckInterval)
		defer recheck.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-recheck.C:
				if !s.stillValid(r) || !s.checker(r).Allowed(verb, resource, project) {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}

// authorize answers 403 and returns false unless the caller may do verb on
// resource in project.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request, verb, resource, project string) bool {
	if s.checker(r).Allowed(verb, resource, project) {
		return true
	}
	forbid(w, r, verb, resource, project)
	return false
}

func forbid(w http.ResponseWriter, r *http.Request, verb, resource, project string) {
	who := "anonymous"
	if id, ok := auth.IdentityFrom(r.Context()); ok {
		who = id.String()
	}
	where := "in the cluster"
	if project != "" {
		where = "in project " + project
	}
	writeError(w, http.StatusForbidden, "Forbidden", fmt.Sprintf("%s may not %s %s %s", who, verb, resource, where))
}

// objectProject loads an object and returns the project it belongs to.
func (s *Server) objectProject(w http.ResponseWriter, kind, name string) (string, bool) {
	ri, _ := api.LookupResource(kind)
	obj := ri.New()
	if err := s.store.Get(ri.Kind, name, obj); err != nil {
		writeStoreError(w, err)
		return "", false
	}
	return api.ProjectOf(obj.GetObjectMeta()), true
}

// authorizeObject loads an object and checks verb on resource in its project.
func (s *Server) authorizeObject(w http.ResponseWriter, r *http.Request, verb, resource, kind, name string) bool {
	project, ok := s.objectProject(w, kind, name)
	if !ok {
		return false
	}
	note(r, "", project, "")
	return s.authorize(w, r, verb, resource, project)
}

// errBuiltin is returned when someone tries to change a built-in role.
var errBuiltin = errors.New("built-in roles cannot be changed or deleted; create your own role instead")

func protectBuiltin(cur api.Object) error {
	if rbac.IsBuiltin(cur) {
		return errBuiltin
	}
	return nil
}

// keepAdmin runs change, which replaces an object by next (nil = deletes it).
// Roles and role bindings must leave somebody who can manage the cluster.
func (s *Server) keepAdmin(kind, name string, next api.Object, change func() error) error {
	if s.opts.KeepAdmin == nil || (kind != api.KindRole && kind != api.KindRoleBinding) {
		return change()
	}
	return s.opts.KeepAdmin(kind, name, next, change)
}

// errEscalation is returned for roles and bindings that would give somebody
// more rights than the caller has.
var errEscalation = fmt.Errorf("%w: this would give more rights than you have yourself", errForbidden)

// admit looks at the content of an object that the caller may create or
// update as such. It removes or refuses what the caller has no right to.
func (s *Server) admit(access Checker, obj api.Object) error {
	switch o := obj.(type) {
	case *api.Node:
		// Agents register together with their status, which says where they
		// listen. The control plane sends the cluster token to that address
		// when it fetches logs, so only those who may report a status can
		// set it.
		if !access.Allowed("update", "nodes/status", "") {
			api.ResetStatus(o)
		}
	case *api.Role:
		if !access.Covers(o.Spec.Rules, "") { // it may be bound to anybody, anywhere
			return errEscalation
		}
	case *api.RoleBinding:
		// A role that does not exist yet can become anything later.
		rules := []api.PolicyRule{{Verbs: []string{"*"}, Resources: []string{"*"}}}
		role, err := store.Get[api.Role](s.store, o.Spec.Role)
		if err == nil {
			rules = role.Spec.Rules
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if !access.Covers(rules, o.Spec.Project) {
			return errEscalation
		}
	}
	return nil
}

// watchProject extracts the project label from a watch event's object.
func watchProject(raw json.RawMessage) string {
	var o struct {
		Metadata struct {
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
	}
	_ = json.Unmarshal(raw, &o)
	return o.Metadata.Labels[api.LabelProject]
}

// agentClient returns an HTTP client that talks to an agent's HTTPS API
// and accepts only the certificate the agent reported.
func (s *Server) agentClient(fingerprint string) *http.Client {
	if c, ok := s.agentClients.Load(fingerprint); ok {
		return c.(*http.Client)
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: pki.PinnedConfig(fingerprint)}}
	s.agentClients.Store(fingerprint, c)
	return c
}
