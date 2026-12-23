package api

import (
	"slices"
	"strings"
)

// Access control, modelled on Kubernetes RBAC: a Role lists what may be
// done (verbs on resources) and a RoleBinding gives a role to users or
// service accounts, either in the whole cluster or inside one project
// (flotilla's projects play the part of Kubernetes namespaces).
const (
	KindRole        = "Role"
	KindRoleBinding = "RoleBinding"

	// SubjectUser and SubjectServiceAccount are the kinds of RoleBinding subjects.
	SubjectUser           = "User"
	SubjectServiceAccount = "ServiceAccount"

	// LabelBuiltin marks the roles that ship with flotilla. They are
	// recreated on every start and cannot be changed or deleted.
	LabelBuiltin = "flotilla.io/builtin"

	// The built-in roles, named like their Kubernetes counterparts.
	RoleClusterAdmin = "cluster-admin"
	RoleAdmin        = "admin"
	RoleEdit         = "edit"
	RoleView         = "view"
)

// Verbs a rule can allow. "*" allows all of them.
var Verbs = []string{"get", "list", "watch", "create", "update", "delete"}

// ExtraResources can appear in rules besides the API resources: parts of
// resources and things managed outside /api/v1.
var ExtraResources = []string{
	"pods/log",        // reading app output
	"metrics",         // cluster-wide CPU and memory usage
	"events",          // the event log
	"users",           // dashboard accounts
	"serviceaccounts", // API tokens for scripts and CI
	"invites",         // sign-up links
	clusterToken,      // the token agents join with
	"audit",           // who changed what
}

const clusterToken = "clustertoken"

// ClusterScoped reports whether objects of a resource belong to the cluster
// as a whole, so only cluster-wide bindings can grant access to them.
func ClusterScoped(resource string) bool {
	switch resource {
	case "pods", "pods/log", "replicasets", "deployments", "services", "jobs", "cronjobs", "daemonsets",
		"autoscalers", "configmaps", "secrets", "ingresses":
		return false
	}
	return true
}

// Role is a named set of permissions.
type Role struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta `json:"metadata"`
	Spec     RoleSpec   `json:"spec"`
}

// RoleSpec lists the rules of a role.
type RoleSpec struct {
	Description string       `json:"description,omitempty"`
	Rules       []PolicyRule `json:"rules"`
}

// PolicyRule allows verbs on resources ("*" matches everything, except that
// reading everything does not include the cluster token).
type PolicyRule struct {
	Resources []string `json:"resources"`
	Verbs     []string `json:"verbs"`
}

// Allows reports whether the rule permits verb on resource.
func (r PolicyRule) Allows(verb, resource string) bool {
	if resource == clusterToken && !slices.Contains(r.Resources, resource) && !slices.Contains(r.Verbs, "*") {
		// With this token one can do everything. A role that may only look
		// at everything must not turn into full control that way.
		return false
	}
	return matches(r.Verbs, verb) && matches(r.Resources, resource)
}

func matches(list []string, v string) bool {
	return slices.Contains(list, "*") || slices.Contains(list, v)
}

func (*Role) GetKind() string              { return KindRole }
func (r *Role) GetObjectMeta() *ObjectMeta { return &r.Metadata }

// RoleBinding gives a role to subjects in the cluster or in one project.
type RoleBinding struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta      `json:"metadata"`
	Spec     RoleBindingSpec `json:"spec"`
}

// RoleBindingSpec says who gets which role, and where.
type RoleBindingSpec struct {
	Role string `json:"role"`
	// Project limits the binding to objects of one project. Empty means
	// the whole cluster.
	Project  string    `json:"project,omitempty"`
	Subjects []Subject `json:"subjects"`
}

// Subject is a user or a service account.
type Subject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func (*RoleBinding) GetKind() string              { return KindRoleBinding }
func (b *RoleBinding) GetObjectMeta() *ObjectMeta { return &b.Metadata }

// Has reports whether the binding names the subject.
func (b *RoleBinding) Has(kind, name string) bool {
	return slices.Contains(b.Spec.Subjects, Subject{Kind: kind, Name: name})
}

func validateRBAC(v *validator, obj Object) {
	switch o := obj.(type) {
	case *Role:
		if len(o.Spec.Rules) == 0 {
			v.addf("spec.rules: at least one rule is required")
		}
		for i, r := range o.Spec.Rules {
			if len(r.Verbs) == 0 || len(r.Resources) == 0 {
				v.addf("spec.rules[%d]: verbs and resources are required", i)
			}
			for _, verb := range r.Verbs {
				if verb != "*" && !slices.Contains(Verbs, verb) {
					v.addf("spec.rules[%d].verbs: unknown verb %q (allowed: %s or *)", i, verb, strings.Join(Verbs, ", "))
				}
			}
			for _, res := range r.Resources {
				if !knownResource(res) {
					v.addf("spec.rules[%d].resources: unknown resource %q", i, res)
				}
			}
		}
	case *RoleBinding:
		if o.Spec.Role == "" {
			v.addf("spec.role: required (e.g. view, edit, admin or cluster-admin)")
		}
		if o.Spec.Project != "" {
			validateName(v, "spec.project", o.Spec.Project)
		}
		if len(o.Spec.Subjects) == 0 {
			v.addf("spec.subjects: at least one subject is required")
		}
		for i, s := range o.Spec.Subjects {
			if s.Kind != SubjectUser && s.Kind != SubjectServiceAccount {
				v.addf("spec.subjects[%d].kind: must be User or ServiceAccount", i)
			}
			if s.Name == "" {
				v.addf("spec.subjects[%d].name: required", i)
			}
		}
	}
}

func knownResource(res string) bool {
	if res == "*" || slices.Contains(ExtraResources, res) {
		return true
	}
	if base, sub, ok := strings.Cut(res, "/"); ok {
		_, found := LookupResource(base)
		return found && sub == "status"
	}
	ri, ok := LookupResource(res)
	return ok && ri.Plural == res
}
