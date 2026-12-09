package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

// TestRoleBasedAccess runs a real control plane and checks what users with
// different roles may do, the Kubernetes way.
func TestRoleBasedAccess(t *testing.T) {
	cp, err := New(Config{
		Listen:       "127.0.0.1:0",
		DataDir:      t.TempDir(),
		DisableProxy: true,
		IngressAddr:  "off",
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- cp.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("control plane: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("control plane did not stop")
		}
	}()
	base := cp.LocalURL()
	system := client.New(base).WithStaticToken(cp.Token())

	// The first account becomes cluster-admin; it creates two more.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(client.New(base).Do(ctx, "POST", "/api/auth/setup", map[string]string{"username": "boss", "password": "correct horse"}, nil))
	tokens := map[string]string{}
	login := func(user, pw string) *client.Client {
		t.Helper()
		var resp struct{ Token string }
		must(client.New(base).Do(ctx, "POST", "/api/auth/tokens", map[string]string{"username": user, "password": pw}, &resp))
		tokens[user] = resp.Token
		return client.New(base).WithStaticToken(resp.Token)
	}
	boss := login("boss", "correct horse")
	must(boss.Do(ctx, "POST", "/api/auth/users", map[string]string{"username": "viewer", "password": "password1", "role": "view"}, nil))
	must(boss.Do(ctx, "POST", "/api/auth/users", map[string]string{"username": "dev", "password": "password1", "role": "edit", "project": "shop"}, nil))
	viewer := login("viewer", "password1")
	dev := login("dev", "password1")

	deployment := func(name, project string) *api.Deployment {
		d := &api.Deployment{Metadata: api.ObjectMeta{Name: name, Labels: map[string]string{}}}
		if project != "" {
			d.Metadata.Labels[api.LabelProject] = project
		}
		d.Spec.Selector = map[string]string{"app": name}
		d.Spec.Template.Metadata.Labels = map[string]string{"app": name}
		d.Spec.Template.Spec.Command = []string{"sleep", "1000"}
		return d
	}
	code := func(err error) int {
		if err == nil {
			return 200
		}
		if ae, ok := err.(*client.APIError); ok {
			return ae.Code
		}
		t.Fatalf("unexpected error: %v", err)
		return 0
	}

	must(system.Create(ctx, "deployments", deployment("infra", ""), nil))

	// view: reads everything but secrets, changes nothing.
	var deps api.List[api.Deployment]
	must(viewer.List(ctx, "deployments", client.ListOptions{}, &deps))
	if len(deps.Items) != 1 {
		t.Fatalf("viewer sees %d deployments", len(deps.Items))
	}
	if c := code(viewer.Create(ctx, "deployments", deployment("nope", ""), nil)); c != http.StatusForbidden {
		t.Fatalf("viewer create: %d", c)
	}
	if c := code(viewer.List(ctx, "secrets", client.ListOptions{}, &api.List[api.Secret]{})); c != http.StatusForbidden {
		t.Fatalf("viewer list secrets: %d", c)
	}
	if c := code(viewer.Delete(ctx, "deployments", "infra", false)); c != http.StatusForbidden {
		t.Fatalf("viewer delete: %d", c)
	}

	// edit in project "shop": only objects of that project.
	if c := code(dev.Create(ctx, "deployments", deployment("web", "shop"), nil)); c != 200 {
		t.Fatalf("dev create in own project: %d", c)
	}
	if c := code(dev.Create(ctx, "deployments", deployment("loose", ""), nil)); c != http.StatusForbidden {
		t.Fatalf("dev create outside a project: %d", c)
	}
	if c := code(dev.Create(ctx, "deployments", deployment("other", "bank"), nil)); c != http.StatusForbidden {
		t.Fatalf("dev create in another project: %d", c)
	}
	deps = api.List[api.Deployment]{}
	must(dev.List(ctx, "deployments", client.ListOptions{}, &deps))
	if len(deps.Items) != 1 || deps.Items[0].Metadata.Name != "web" {
		t.Fatalf("dev must see only project shop: %+v", deps.Items)
	}
	if c := code(dev.Get(ctx, "deployments", "infra", &api.Deployment{})); c != http.StatusForbidden {
		t.Fatalf("dev get outside project: %d", c)
	}
	moved := deployment("web", "bank")
	if c := code(dev.Update(ctx, "deployments", "web", moved, nil)); c != http.StatusForbidden {
		t.Fatalf("dev moving an app to another project: %d", c)
	}
	if c := code(dev.List(ctx, "nodes", client.ListOptions{}, &api.List[api.Node]{})); c != http.StatusForbidden {
		t.Fatalf("project roles do not cover computers: %d", c)
	}
	if _, err := dev.Scale(ctx, "web", 2); err != nil {
		t.Fatalf("dev scale own app: %v", err)
	}
	if c := code(func() error { _, err := dev.Scale(ctx, "infra", 2); return err }()); c != http.StatusForbidden {
		t.Fatalf("dev scale foreign app: %d", c)
	}
	sec := &api.Secret{Metadata: api.ObjectMeta{Name: "db", Labels: map[string]string{api.LabelProject: "shop"}}, Data: map[string]string{"pw": "x"}}
	if c := code(dev.Create(ctx, "secrets", sec, nil)); c != 200 {
		t.Fatalf("dev create secret in project: %d", c)
	}

	// Only cluster admins manage access; built-in roles are read-only.
	if c := code(dev.Do(ctx, "POST", "/api/auth/users", map[string]string{"username": "x", "password": "password1"}, nil)); c != http.StatusForbidden {
		t.Fatalf("dev create user: %d", c)
	}
	if c := code(boss.Delete(ctx, "roles", "view", false)); c != http.StatusForbidden {
		t.Fatalf("deleting a built-in role: %d", c)
	}
	var me struct {
		Name   string
		Grants []struct{ Role, Project string }
	}
	must(dev.Do(ctx, "GET", "/api/auth/whoami", nil, &me))
	if me.Name != "dev" || len(me.Grants) != 1 || me.Grants[0].Role != "edit" || me.Grants[0].Project != "shop" {
		t.Fatalf("whoami: %+v", me)
	}

	// The audit log shows who did what, including refused attempts.
	type entry struct {
		User, Action, Resource, Name, Project, Detail string
		Allowed                                       bool
	}
	var log struct{ Items []entry }
	if c := code(viewer.Do(ctx, "GET", "/api/v1/audit", nil, &log)); c != http.StatusForbidden {
		t.Fatalf("a viewer must not read the audit log: %d", c)
	}
	must(boss.Do(ctx, "GET", "/api/v1/audit?limit=100", nil, &log))
	find := func(user, action, resource, name string) *entry {
		for i := range log.Items {
			e := &log.Items[i]
			if e.User == user && e.Action == action && e.Resource == resource && e.Name == name {
				return e
			}
		}
		return nil
	}
	if e := find("boss", "create", "users", "dev"); e == nil || e.Project != "shop" || e.Detail != "role: edit" {
		t.Errorf("user creation not audited: %+v", e)
	}
	if e := find("dev", "scale", "deployments", "web"); e == nil || e.Detail != "replicas: 1 → 2" || e.Project != "shop" {
		t.Errorf("scale not audited: %+v", e)
	}
	if e := find("dev", "create", "deployments", "other"); e == nil || e.Allowed {
		t.Errorf("refused attempt not audited: %+v", e)
	}
	if e := find("dev", "create", "secrets", "db"); e == nil || strings.Contains(e.Detail, "x") {
		t.Errorf("secret creation not audited or leaks data: %+v", e)
	}
	if e := find("viewer", "login", "session", ""); e == nil {
		t.Errorf("sign-in not audited")
	}
	if e := find("system", "create", "deployments", "infra"); e == nil {
		t.Errorf("changes made with the cluster token (local CLI) must be audited")
	}

	// apply checks every object.
	manifest := "kind: Service\nmetadata: {name: s1}\nspec: {selector: {a: b}, ports: [{port: 9999}]}\n"
	req, _ := http.NewRequest("POST", base+"/api/v1/apply", strings.NewReader(manifest))
	req.Header.Set("Authorization", "Bearer "+tokens["dev"])
	resp, err := http.DefaultClient.Do(req)
	must(err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(body), "forbidden") {
		t.Fatalf("dev apply outside project: %d %s", resp.StatusCode, body)
	}
}
