// Package rbac decides what a caller may do, the way Kubernetes RBAC does:
// Roles list allowed verbs on resources, RoleBindings give roles to users
// and service accounts, either cluster-wide or inside one project.
//
// Four roles ship with flotilla, named after their Kubernetes twins:
//
//	view           look at everything except secrets
//	edit           view + create, change and delete apps, jobs, configs and secrets
//	admin          edit + computers, projects and notifications
//	cluster-admin  everything, including accounts and access
package rbac

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/store"
)

var (
	read     = []string{"get", "list", "watch"}
	write    = []string{"create", "update", "delete"}
	workload = []string{"deployments", "replicasets", "pods", "services", "jobs", "cronjobs", "daemonsets",
		"autoscalers", "configmaps", "ingresses"}
)

func rule(verbs []string, resources ...string) api.PolicyRule {
	return api.PolicyRule{Verbs: verbs, Resources: resources}
}

// Builtins returns the roles that ship with flotilla.
func Builtins() []*api.Role {
	view := []api.PolicyRule{
		rule(read, append(slices.Clone(workload), "nodes", "projects", "events", "metrics", "pods/log")...),
	}
	edit := append(slices.Clone(view),
		rule(write, append(slices.Clone(workload), "secrets")...),
		rule(read, "secrets"),
	)
	admin := append(slices.Clone(edit),
		rule([]string{"*"}, "nodes", "projects", "notificationchannels"),
		rule(read, "roles", "rolebindings", "users", "serviceaccounts", "invites", "audit"),
	)
	mk := func(name, desc string, rules []api.PolicyRule) *api.Role {
		return &api.Role{
			TypeMeta: api.TypeMeta{APIVersion: api.APIVersion, Kind: api.KindRole},
			Metadata: api.ObjectMeta{Name: name, Labels: map[string]string{api.LabelBuiltin: "true"}},
			Spec:     api.RoleSpec{Description: desc, Rules: rules},
		}
	}
	return []*api.Role{
		mk(api.RoleView, "Look at apps, jobs, computers, logs and usage. Cannot see secrets or change anything.", view),
		mk(api.RoleEdit, "Everything in view, plus create, change and delete apps, jobs, services, routes, configs and secrets.", edit),
		mk(api.RoleAdmin, "Everything in edit, plus computers, projects and notifications. Can see accounts and the audit log but not change access.", admin),
		mk(api.RoleClusterAdmin, "Full control, including accounts, roles and the cluster token.", []api.PolicyRule{rule([]string{"*"}, "*")}),
	}
}

// IsBuiltin reports whether an object is one of the built-in roles.
func IsBuiltin(obj api.Object) bool {
	r, ok := obj.(*api.Role)
	return ok && r.Metadata.Labels[api.LabelBuiltin] == "true"
}

// EnsureBuiltins creates the built-in roles, or resets them if they were
// changed.
func EnsureBuiltins(st store.Store) error {
	for _, want := range Builtins() {
		var cur api.Role
		err := st.Get(api.KindRole, want.Metadata.Name, &cur)
		switch {
		case errors.Is(err, store.ErrNotFound):
			api.SetDefaults(want)
			if err := st.Create(want); err != nil && !errors.Is(err, store.ErrAlreadyExists) {
				return err
			}
		case err != nil:
			return err
		case !api.JSONEqual(cur.Spec, want.Spec) || cur.Metadata.Labels[api.LabelBuiltin] != "true":
			cur.Spec = want.Spec
			cur.Metadata.Labels = want.Metadata.Labels
			if err := st.Update(&cur); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------- checking

// Authorizer answers access questions from the roles and bindings in the
// store. It implements auth.Access.
type Authorizer struct {
	Store store.Store
}

type grant struct {
	role, project, binding string
	rules                  []api.PolicyRule
}

// Checker answers questions for one caller from a snapshot of the roles
// and bindings, so checking many objects (a list) stays cheap.
type Checker struct {
	superuser bool
	grants    []grant
}

// For returns a checker for id.
func (a *Authorizer) For(id auth.Identity) *Checker {
	if id.Kind == auth.KindSystem {
		return &Checker{superuser: true}
	}
	c := &Checker{}
	if id.Kind == "" {
		return c
	}
	roles := map[string]*api.Role{}
	if rs, err := store.List[api.Role](a.Store); err == nil {
		for _, r := range rs {
			roles[r.Metadata.Name] = r
		}
	}
	bindings, _ := store.List[api.RoleBinding](a.Store)
	for _, b := range bindings {
		if !b.Has(id.Kind, id.Name) {
			continue
		}
		if r := roles[b.Spec.Role]; r != nil {
			c.grants = append(c.grants, grant{role: r.Metadata.Name, project: b.Spec.Project, binding: b.Metadata.Name, rules: r.Spec.Rules})
		}
	}
	return c
}

// Superuser reports whether the caller may do everything (cluster token).
func (c *Checker) Superuser() bool { return c.superuser }

// Allowed reports whether the caller may do verb on resource for an object
// in project ("" = no project / the cluster).
func (c *Checker) Allowed(verb, resource, project string) bool {
	if c.superuser {
		return true
	}
	for _, g := range c.grants {
		if g.project != "" && (api.ClusterScoped(resource) || g.project != project) {
			continue
		}
		for _, r := range g.rules {
			if r.Allows(verb, resource) {
				return true
			}
		}
	}
	return false
}

// AllowedSomewhere reports whether the caller may do verb on resource in at
// least one place (used to decide between 403 and a filtered list).
func (c *Checker) AllowedSomewhere(verb, resource string) bool {
	if c.superuser {
		return true
	}
	for _, g := range c.grants {
		if g.project != "" && api.ClusterScoped(resource) {
			continue
		}
		for _, r := range g.rules {
			if r.Allows(verb, resource) {
				return true
			}
		}
	}
	return false
}

// Covers reports whether the caller may already do everything that rules
// allow in project.
//
// Nobody can give others, or take over from them, more than they have
// themselves. Otherwise the right to invite people or to edit roles would
// quietly mean full control. Kubernetes has the same rule.
func (c *Checker) Covers(rules []api.PolicyRule, project string) bool {
	for _, r := range rules {
		for _, resource := range r.Resources {
			for _, verb := range r.Verbs {
				if !c.Allowed(verb, resource, project) {
					return false
				}
			}
		}
	}
	return true
}

// Allowed implements auth.Access.
func (a *Authorizer) Allowed(id auth.Identity, verb, resource, project string) bool {
	return a.For(id).Allowed(verb, resource, project)
}

// MayGive implements auth.Access.
func (a *Authorizer) MayGive(id auth.Identity, role, project string) bool {
	var r api.Role
	if err := a.Store.Get(api.KindRole, role, &r); err != nil {
		return false
	}
	return a.For(id).Covers(r.Spec.Rules, project)
}

// MayActAs implements auth.Access.
func (a *Authorizer) MayActAs(id, other auth.Identity) bool {
	c := a.For(id)
	for _, g := range a.For(other).grants {
		if !c.Covers(g.rules, g.project) {
			return false
		}
	}
	return true
}

// Grants implements auth.Access.
func (a *Authorizer) Grants(id auth.Identity) []auth.Grant {
	out := []auth.Grant{}
	for _, g := range a.For(id).grants {
		out = append(out, auth.Grant{Role: g.role, Project: g.project, Binding: g.binding, Rules: g.rules})
	}
	return out
}

// RoleExists implements auth.Access.
func (a *Authorizer) RoleExists(name string) bool {
	var r api.Role
	return a.Store.Get(api.KindRole, name, &r) == nil
}

// ClusterAdmins implements auth.Access: users bound cluster-wide to a role
// that allows everything.
func (a *Authorizer) ClusterAdmins() []string { return a.ClusterAdminsAfter("", "", nil) }

// ClusterAdminsAfter returns who the cluster admins would be if next
// replaced the role or role binding with this name, or if that were deleted
// (next == nil).
func (a *Authorizer) ClusterAdminsAfter(kind, name string, next api.Object) []string {
	roles, _ := store.List[api.Role](a.Store)
	bindings, _ := store.List[api.RoleBinding](a.Store)
	switch kind {
	case api.KindRole:
		roles = replace(roles, name, next)
	case api.KindRoleBinding:
		bindings = replace(bindings, name, next)
	}
	full := map[string]bool{}
	for _, r := range roles {
		full[r.Metadata.Name] = allowsEverything(r)
	}
	set := map[string]bool{}
	for _, b := range bindings {
		if b.Spec.Project != "" || !full[b.Spec.Role] {
			continue
		}
		for _, s := range b.Spec.Subjects {
			if s.Kind == api.SubjectUser {
				set[s.Name] = true
			}
		}
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// replace returns list with next instead of the object called name.
func replace[T api.Object](list []T, name string, next api.Object) []T {
	list = slices.DeleteFunc(list, func(o T) bool { return o.GetObjectMeta().Name == name })
	if o, ok := next.(T); ok {
		list = append(list, o)
	}
	return list
}

func allowsEverything(r *api.Role) bool {
	for _, rule := range r.Spec.Rules {
		if slices.Contains(rule.Verbs, "*") && slices.Contains(rule.Resources, "*") {
			return true
		}
	}
	return false
}

// BindingName is the name Bind gives the binding of a subject to a role.
func BindingName(subject auth.Identity, role, project string) string {
	kind := "user"
	if subject.Kind == auth.KindServiceAccount {
		kind = "sa"
	}
	name := fmt.Sprintf("%s-%s-%s", kind, subject.Name, role)
	if project != "" {
		name += "-in-" + project
	}
	return strings.ReplaceAll(name, "_", "-")
}

// Bind implements auth.Access: it adds subject to the binding of role (in
// project) that carries its name, or creates that binding.
//
// Different bindings can want the same name: those of the users "a_b" and
// "a-b", for example. The later one then gets a number at the end.
func (a *Authorizer) Bind(subject auth.Identity, role, project string) error {
	who := api.Subject{Kind: subject.Kind, Name: subject.Name}
	name := BindingName(subject, role, project)
	for n := 2; ; n++ {
		b := &api.RoleBinding{
			Metadata: api.ObjectMeta{Name: name},
			Spec:     api.RoleBindingSpec{Role: role, Project: project, Subjects: []api.Subject{who}},
		}
		api.SetDefaults(b)
		if err := api.Validate(b); err != nil {
			return err
		}
		err := a.Store.Create(b)
		if !errors.Is(err, store.ErrAlreadyExists) {
			return err
		}
		_, err = store.Mutate(a.Store, name, func(cur *api.RoleBinding) error {
			switch {
			case cur.Spec.Role != role || cur.Spec.Project != project:
				return errNameTaken
			case cur.Has(who.Kind, who.Name):
				return store.ErrNoChange
			}
			cur.Spec.Subjects = append(cur.Spec.Subjects, who)
			return nil
		})
		if !errors.Is(err, errNameTaken) {
			return err
		}
		name = fmt.Sprintf("%s-%d", BindingName(subject, role, project), n)
	}
}

// errNameTaken means that a binding of something else has this name.
var errNameTaken = errors.New("the name belongs to another binding")

// Forget implements auth.Access: it removes subject from every binding and
// deletes bindings left without subjects.
func (a *Authorizer) Forget(subject auth.Identity) error {
	raws, err := a.Store.List(api.KindRoleBinding)
	if err != nil {
		return err
	}
	for _, raw := range raws {
		var b api.RoleBinding
		if err := json.Unmarshal(raw, &b); err != nil {
			return err
		}
		if !b.Has(subject.Kind, subject.Name) {
			continue
		}
		b.Spec.Subjects = slices.DeleteFunc(b.Spec.Subjects, func(s api.Subject) bool {
			return s.Kind == subject.Kind && s.Name == subject.Name
		})
		if len(b.Spec.Subjects) == 0 {
			err = a.Store.Delete(api.KindRoleBinding, b.Metadata.Name)
		} else {
			err = a.Store.Update(&b)
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}
