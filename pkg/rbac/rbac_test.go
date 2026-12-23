package rbac

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/store"
)

func TestBuiltinsAreValid(t *testing.T) {
	for _, r := range Builtins() {
		api.SetDefaults(r)
		if err := api.Validate(r); err != nil {
			t.Errorf("%s: %v", r.Metadata.Name, err)
		}
	}
}

func TestChecker(t *testing.T) {
	st, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := EnsureBuiltins(st); err != nil {
		t.Fatal(err)
	}
	if err := EnsureBuiltins(st); err != nil { // idempotent
		t.Fatal(err)
	}
	a := &Authorizer{Store: st}
	olena := auth.Identity{Kind: auth.KindUser, Name: "olena"}
	ci := auth.Identity{Kind: auth.KindServiceAccount, Name: "ci"}
	if err := a.Bind(olena, api.RoleView, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.Bind(olena, api.RoleEdit, "shop"); err != nil {
		t.Fatal(err)
	}
	if err := a.Bind(ci, api.RoleClusterAdmin, ""); err != nil {
		t.Fatal(err)
	}

	c := a.For(olena)
	cases := []struct {
		verb, resource, project string
		want                    bool
	}{
		{"list", "deployments", "", true},     // view, cluster-wide
		{"list", "deployments", "bank", true}, // view covers every project
		{"create", "deployments", "shop", true},
		{"create", "deployments", "bank", false},
		{"create", "deployments", "", false},
		{"get", "secrets", "shop", true},
		{"get", "secrets", "bank", false}, // view excludes secrets
		{"get", "pods/log", "bank", true},
		{"update", "nodes", "", false},
		{"list", "users", "", false},
	}
	for _, tc := range cases {
		if got := c.Allowed(tc.verb, tc.resource, tc.project); got != tc.want {
			t.Errorf("olena %s %s in %q: got %v", tc.verb, tc.resource, tc.project, got)
		}
	}
	if !c.AllowedSomewhere("create", "secrets") || c.AllowedSomewhere("create", "nodes") {
		t.Error("AllowedSomewhere is wrong")
	}
	if !a.Allowed(ci, "delete", "users", "") {
		t.Error("cluster-admin service account must do everything")
	}
	if a.Allowed(auth.Identity{Kind: auth.KindUser, Name: "stranger"}, "list", "pods", "") {
		t.Error("users without bindings get nothing")
	}
	if !a.Allowed(auth.System, "delete", "roles", "") {
		t.Error("the cluster token is a superuser")
	}
	if got := a.ClusterAdmins(); len(got) != 0 {
		t.Errorf("service accounts are not counted as admin users: %v", got)
	}

	if err := a.Forget(olena); err != nil {
		t.Fatal(err)
	}
	if a.Allowed(olena, "list", "pods", "") {
		t.Error("Forget must remove every binding")
	}
	bindings, _ := store.List[api.RoleBinding](st)
	if len(bindings) != 1 {
		t.Errorf("empty bindings must be deleted, left %d", len(bindings))
	}
}

func TestCovers(t *testing.T) {
	rules := func(verbs []string, resources ...string) []api.PolicyRule {
		return []api.PolicyRule{rule(verbs, resources...)}
	}
	mine := func(project string, r []api.PolicyRule) *Checker {
		return &Checker{grants: []grant{{project: project, rules: r}}}
	}
	all := rules([]string{"*"}, "*")
	cases := []struct {
		name    string
		have    *Checker
		give    []api.PolicyRule
		project string
		want    bool
	}{
		{"everything covers everything", mine("", all), all, "", true},
		{"the cluster token covers everything", &Checker{superuser: true}, all, "", true},
		{"part of what I have", mine("", rules(read, "pods", "jobs")), rules([]string{"get"}, "jobs"), "", true},
		{"one verb too many", mine("", rules(read, "pods")), rules([]string{"get", "delete"}, "pods"), "", false},
		{"one resource too many", mine("", rules(read, "pods")), rules(read, "pods", "secrets"), "", false},
		{"every known verb is less than *", mine("", rules(api.Verbs, "pods")), rules([]string{"*"}, "pods"), "", false},
		{"the cluster includes its projects", mine("", rules(read, "pods")), rules(read, "pods"), "shop", true},
		{"a project does not include the cluster", mine("shop", rules(read, "pods")), rules(read, "pods"), "", false},
		{"nor another project", mine("shop", rules(read, "pods")), rules(read, "pods"), "bank", false},
		{"no rights at all", &Checker{}, rules(read, "pods"), "", false},
	}
	for _, c := range cases {
		if got := c.have.Covers(c.give, c.project); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

// The name of a binding is made from the user, the role and the project, and
// different ones can have the same name. Giving somebody a role must never
// take it away from somebody else.
func TestBindKeepsTheRolesOfOthers(t *testing.T) {
	user := func(name string) auth.Identity { return auth.Identity{Kind: auth.KindUser, Name: name} }
	type give struct {
		to            auth.Identity
		role, project string
	}
	cases := map[string][]give{
		"similar names": {{user("anna_k"), "view", ""}, {user("anna-k"), "view", ""}},
		"role that looks like a project": {
			{user("anna"), "edit", "shop"}, {user("anna"), "edit-in-shop", ""}, {user("anna"), "edit", "shop"},
		},
		"three times the same name": {
			{user("a"), "b-c", ""}, {user("a-b"), "c", ""}, {user("a_b"), "c", ""}, {user("a"), "b-c", ""},
		},
	}
	for name, given := range cases {
		t.Run(name, func(t *testing.T) {
			st, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			a := &Authorizer{Store: st}
			distinct := map[give]bool{}
			for _, g := range given {
				distinct[g] = true
				if err := a.Store.Create(&api.Role{Metadata: api.ObjectMeta{Name: g.role}, Spec: api.RoleSpec{Rules: Builtins()[0].Spec.Rules}}); err != nil && !errors.Is(err, store.ErrAlreadyExists) {
					t.Fatal(err)
				}
				if err := a.Bind(g.to, g.role, g.project); err != nil {
					t.Fatal(err)
				}
			}
			for g := range distinct {
				count := 0
				for _, has := range a.Grants(g.to) {
					if has.Role == g.role && has.Project == g.project {
						count++
					}
				}
				if count != 1 {
					t.Errorf("%s has role %q in project %q %d times, want once", g.to, g.role, g.project, count)
				}
			}
		})
	}
}
