package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

const testPassword = "password1"

// people is a control plane with real accounts, roles and bindings.
type people struct {
	t      *testing.T
	cp     *ControlPlane
	base   string
	system *client.Client // uses the cluster token
}

func newPeople(t *testing.T) *people {
	t.Helper()
	cp := newControlPlane(t, nil)
	srv := httptest.NewServer(cp.Handler())
	t.Cleanup(srv.Close)
	return &people{t: t, cp: cp, base: srv.URL, system: client.New(srv.URL).WithStaticToken(cp.Token())}
}

// must fails the test on an error.
func (p *people) must(err error) {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
}

// add creates an account with a role ("" = none) and signs in.
func (p *people) add(name, role, project string) *client.Client {
	p.t.Helper()
	p.must(p.post(p.system, "/api/auth/users", map[string]string{"username": name, "password": testPassword, "role": role, "project": project}, nil))
	return p.login(name, testPassword)
}

func (p *people) login(name, password string) *client.Client {
	p.t.Helper()
	var resp struct{ Token string }
	p.must(p.post(client.New(p.base), "/api/auth/tokens", map[string]string{"username": name, "password": password}, &resp))
	return client.New(p.base).WithStaticToken(resp.Token)
}

func (p *people) post(c *client.Client, path string, body, out any) error {
	return c.Do(context.Background(), http.MethodPost, path, body, out)
}

// role creates a custom role that allows verbs on resources.
func (p *people) role(name string, verbs []string, resources ...string) {
	p.t.Helper()
	p.must(p.system.Create(context.Background(), "roles", newRole(name, verbs, resources...), nil))
}

// bind gives a user another role.
func (p *people) bind(user, role, project string) {
	p.t.Helper()
	p.must(p.system.Create(context.Background(), "rolebindings", newBinding(user+"-"+role, role, project, user), nil))
}

func newRole(name string, verbs []string, resources ...string) *api.Role {
	return &api.Role{
		Metadata: api.ObjectMeta{Name: name},
		Spec:     api.RoleSpec{Rules: []api.PolicyRule{{Verbs: verbs, Resources: resources}}},
	}
}

func newBinding(name, role, project string, users ...string) *api.RoleBinding {
	b := &api.RoleBinding{Metadata: api.ObjectMeta{Name: name}, Spec: api.RoleBindingSpec{Role: role, Project: project}}
	for _, u := range users {
		b.Spec.Subjects = append(b.Spec.Subjects, api.Subject{Kind: api.SubjectUser, Name: u})
	}
	return b
}

// code is the HTTP status of a request made with the client.
func (p *people) code(err error) int {
	p.t.Helper()
	var ae *client.APIError
	switch {
	case err == nil:
		return http.StatusOK
	case errors.As(err, &ae):
		return ae.Code
	}
	p.t.Fatalf("unexpected error: %v", err)
	return 0
}

// token returns a new API token of a user.
func (p *people) token(name string) string {
	p.t.Helper()
	tok, err := p.cp.auth.CreateUserToken(name, testPassword, "")
	p.must(err)
	return tok
}

// Somebody types "--project Shop" and corrects it a moment later. The first
// attempt must not leave an account without a role behind.
func TestMalformedProjectCreatesNothing(t *testing.T) {
	p := newPeople(t)
	type m = map[string]string
	for path, body := range map[string]m{
		"/api/auth/users":           {"username": "olena", "password": testPassword, "role": "edit"},
		"/api/auth/serviceaccounts": {"name": "ci", "role": "edit"},
		"/api/auth/invites":         {"role": "edit"},
	} {
		body["project"] = "My Shop"
		if code := p.code(p.post(p.system, path, body, nil)); code != http.StatusUnprocessableEntity {
			t.Errorf("%s: got %d, want 422", path, code)
		}
		body["project"] = "my-shop"
		if err := p.post(p.system, path, body, nil); err != nil {
			t.Errorf("%s: second attempt: %v", path, err)
		}
	}
	if n := p.invites(); n != 1 {
		t.Errorf("%d invites, want 1", n)
	}
}
