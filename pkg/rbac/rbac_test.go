package rbac

import (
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
