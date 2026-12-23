package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/store"
)

// The person in this test may look at everything and manage people, and
// nothing more. That must not be a back door to full control.
func TestNobodyGivesMoreThanTheyHave(t *testing.T) {
	ctx := context.Background()
	p := newPeople(t)
	p.role("people", []string{"*"}, "users", "serviceaccounts", "invites", "roles", "rolebindings")
	p.add("boss", api.RoleClusterAdmin, "")
	p.add("guest", api.RoleView, "")
	lead := p.add("lead", api.RoleView, "")
	p.bind("lead", "people", "")
	p.must(p.post(p.system, "/api/auth/serviceaccounts", map[string]string{"name": "robot", "role": api.RoleClusterAdmin}, nil))
	// Prepared for a colleague who has no account yet.
	p.bind("newcomer", api.RoleClusterAdmin, "")

	type m = map[string]any
	put := func(path string, body any) func(*client.Client) error {
		return func(c *client.Client) error { return c.Do(ctx, http.MethodPut, path, body, nil) }
	}
	post := func(path string, body any) func(*client.Client) error {
		return func(c *client.Client) error { return p.post(c, path, body, nil) }
	}
	create := func(resource string, obj api.Object) func(*client.Client) error {
		return func(c *client.Client) error { return c.Create(ctx, resource, obj, nil) }
	}
	all := []string{"*"}
	refused := map[string]func(*client.Client) error{
		"invite a cluster admin":              post("/api/auth/invites", m{"role": api.RoleClusterAdmin}),
		"invite an editor":                    post("/api/auth/invites", m{"role": api.RoleEdit, "project": "shop"}),
		"add a cluster admin":                 post("/api/auth/users", m{"username": "u1", "password": testPassword, "role": api.RoleClusterAdmin}),
		"add a cluster admin robot":           post("/api/auth/serviceaccounts", m{"name": "s1", "role": api.RoleClusterAdmin}),
		"take a name that already has rights": post("/api/auth/users", m{"username": "newcomer", "password": testPassword}),
		"set an admin's password":             put("/api/auth/users/boss", m{"password": "password2"}),
		"get a token of an admin robot":       post("/api/auth/serviceaccounts/robot/token", nil),
		"bind themselves to cluster-admin":    create("rolebindings", newBinding("b1", api.RoleClusterAdmin, "", "lead")),
		"bind to a role that comes later":     create("rolebindings", newBinding("b2", "later", "", "lead")),
		"make a role that allows everything":  create("roles", newRole("r1", all, "*")),
		"make a role that changes apps":       create("roles", newRole("r2", []string{"update"}, "deployments")),
		"widen their own role":                put("/api/v1/roles/people", newRole("people", all, "*")),
		"widen their own binding":             put("/api/v1/rolebindings/lead-people", newBinding("lead-people", api.RoleClusterAdmin, "", "lead")),
	}
	for name, try := range refused {
		if code := p.code(try(lead)); code != http.StatusForbidden {
			t.Errorf("%s: got %d, want 403", name, code)
		}
	}
	allowed := map[string]func(*client.Client) error{
		"invite a viewer":           post("/api/auth/invites", m{"role": api.RoleView}),
		"invite a viewer (project)": post("/api/auth/invites", m{"role": api.RoleView, "project": "shop"}),
		"add a viewer":              post("/api/auth/users", m{"username": "u2", "password": testPassword, "role": api.RoleView}),
		"add somebody without role": post("/api/auth/users", m{"username": "u3", "password": testPassword}),
		"add a viewer robot":        post("/api/auth/serviceaccounts", m{"name": "s2", "role": api.RoleView}),
		"set a viewer's password":   put("/api/auth/users/guest", m{"password": "password2"}),
		"bind a viewer":             create("rolebindings", newBinding("b3", api.RoleView, "", "u3")),
		"make a role to read logs":  create("roles", newRole("r3", []string{"get"}, "pods/log")),
	}
	for name, try := range allowed {
		if err := try(lead); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The YAML editor is just another way to do the same.
	req, _ := http.NewRequest(http.MethodPost, p.base+"/api/v1/apply", strings.NewReader(
		"kind: RoleBinding\nmetadata: {name: b4}\nspec: {role: cluster-admin, subjects: [{kind: User, name: lead}]}\n---\n"+
			"kind: Role\nmetadata: {name: people}\nspec: {rules: [{resources: ['*'], verbs: ['*']}]}\n"))
	req.Header.Set("Authorization", "Bearer "+p.token("lead"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity || strings.Count(string(body), `"failed"`) != 2 {
		t.Errorf("apply: %d %s", resp.StatusCode, body)
	}
	if _, err := store.Get[api.RoleBinding](p.cp.store, "b4"); err == nil {
		t.Error("apply created the binding")
	}

	// Somebody who has everything can give everything.
	boss := p.login("boss", testPassword)
	for _, name := range []string{"invite a cluster admin", "add a cluster admin", "add a cluster admin robot", "take a name that already has rights",
		"get a token of an admin robot", "make a role that allows everything", "bind to a role that comes later"} {
		if err := refused[name](boss); err != nil {
			t.Errorf("a cluster admin may not %s: %v", name, err)
		}
	}
}
