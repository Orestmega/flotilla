package server

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/agent"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/audit"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/client"
)

// audited returns the entries of the audit log, newest first.
func (p *people) audited(q audit.Query) []audit.Entry { return p.cp.audit.List(q) }

func (p *people) auditFile() string {
	p.t.Helper()
	b, err := os.ReadFile(filepath.Join(p.cp.cfg.DataDir, audit.FileName))
	p.must(err)
	return string(b)
}

// The log keeps a limited number of entries, so nobody without rights may
// be able to fill it: that would push out the history they want to hide.
func TestStrangersCannotFloodTheAuditLog(t *testing.T) {
	p := newPeople(t)
	nobody := p.add("nobody", "", "") // may sign in, but has no role
	before := len(p.audited(audit.Query{}))
	size := len(p.auditFile())

	stranger := client.New(p.base)
	for range 60 {
		_ = p.post(stranger, "/api/auth/login", map[string]string{"username": strings.Repeat("x", 30_000), "password": "guess"}, nil)
	}
	if n := len(p.audited(audit.Query{})) - before; n == 0 || n > 10 {
		t.Errorf("60 guesses left %d entries, want the few that were checked", n)
	}
	long := newRole(strings.Repeat("x", 500_000), []string{"get"}, "pods")
	if code := p.code(nobody.Create(context.Background(), "roles", long, nil)); code != http.StatusForbidden {
		t.Fatalf("create without a role: %d", code)
	}
	if e := p.audited(audit.Query{Limit: 1})[0]; e.Resource != "roles" || e.Allowed || len(e.Name) > 300 {
		t.Errorf("the refused attempt was recorded as %.200v", e)
	}
	if grown := len(p.auditFile()) - size; grown > 10_000 {
		t.Errorf("the log grew by %d bytes", grown)
	}
}

// Sooner or later somebody types their password into the field for the
// user name.
func TestAuditLogHasNoMistypedPasswords(t *testing.T) {
	p := newPeople(t)
	p.add("olena", "", "")
	signIn := func(name, password string) {
		_ = p.post(client.New(p.base), "/api/auth/login", map[string]string{"username": name, "password": password}, nil)
	}
	signIn("hunter2-secret", "")
	if e := p.audited(audit.Query{Limit: 1})[0]; e.User != "unknown" || e.Action != "login" || e.Code != http.StatusUnauthorized {
		t.Errorf("unknown name: %+v", e)
	}
	signIn("olena", "wrong")
	if e := p.audited(audit.Query{Limit: 1})[0]; e.User != "olena" || e.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: %+v", e)
	}
	if strings.Contains(p.auditFile(), "hunter2") {
		t.Error("the log contains what was typed")
	}
}

// apply sends a manifest the way the YAML editor does.
func (p *people) apply(user, manifest string) int {
	p.t.Helper()
	req, err := http.NewRequest(http.MethodPost, p.base+"/api/v1/apply", strings.NewReader(manifest))
	p.must(err)
	bearer(p.token(user))(req)
	resp, err := http.DefaultClient.Do(req)
	p.must(err)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// A manifest can change many objects. Each has to be in the log, also if
// another part of the manifest fails: otherwise one invalid document at the
// end would hide all the changes before it.
func TestAuditRecordsEveryAppliedObject(t *testing.T) {
	p := newPeople(t)
	p.add("dev", api.RoleEdit, "shop")
	const (
		web = "kind: Deployment\nmetadata: {name: web, labels: {flotilla.io/project: shop}}\n" +
			"spec: {replicas: 1, template: {spec: {command: [sleep, '9']}}}\n---\n"
		same   = "kind: ConfigMap\nmetadata: {name: same, labels: {flotilla.io/project: shop}}\ndata: {a: b}\n---\n"
		secret = "kind: Secret\nmetadata: {name: db, labels: {flotilla.io/project: shop}}\ndata: {password: hunter2}\n---\n"
	)
	if code := p.apply("dev", web+same+secret); code != http.StatusOK {
		t.Fatalf("first apply: %d", code)
	}
	code := p.apply("dev", strings.Replace(web, "replicas: 1", "replicas: 3", 1)+same+
		strings.Replace(secret, "hunter2", "hunter3", 1)+
		"kind: ConfigMap\nmetadata: {name: other, labels: {flotilla.io/project: bank}}\ndata: {a: b}\n---\n"+
		"kind: Service\nmetadata: {name: broken, labels: {flotilla.io/project: shop}}\nspec: {ports: []}\n")
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("second apply: %d", code)
	}

	type line struct {
		what, project, detail string
		code                  int
	}
	want := []line{ // newest first
		{"configmaps/other", "bank", "", http.StatusForbidden},
		{"secrets/db", "shop", "password changed", http.StatusOK},
		{"deployments/web", "shop", "replicas: 1 → 3", http.StatusOK},
		{"secrets/db", "shop", "", http.StatusOK},
		{"configmaps/same", "shop", "", http.StatusOK},
		{"deployments/web", "shop", "", http.StatusOK},
	}
	var got []line
	for _, e := range p.audited(audit.Query{User: "dev"}) {
		if e.Action != "apply" {
			continue
		}
		if e.Allowed != (e.Code != http.StatusForbidden) || e.IP == "" || e.UserKind != auth.KindUser {
			t.Errorf("incomplete entry %+v", e)
		}
		got = append(got, line{e.Resource + "/" + e.Name, e.Project, e.Detail, e.Code})
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%v\nwant\n%v", got, want)
	}
	if strings.Contains(p.auditFile(), "hunter") {
		t.Error("the log contains the value of a secret")
	}
}

func TestAuditIsCompleteWhateverTheCallerSends(t *testing.T) {
	ctx := context.Background()
	p := newPeople(t)
	dev := p.add("dev", api.RoleEdit, "shop")
	app := func(name, project string) *api.Deployment {
		d := &api.Deployment{Metadata: api.ObjectMeta{Name: name, Labels: map[string]string{api.LabelProject: project}}}
		d.Spec.Template.Spec.Command = []string{"sleep", "9"}
		return d
	}
	last := func() audit.Entry {
		t.Helper()
		if list := p.audited(audit.Query{Limit: 1}); len(list) > 0 {
			return list[0]
		}
		return audit.Entry{}
	}

	// The cluster token belongs to agents, but not only to them.
	fake := client.New(p.base).WithStaticToken(p.cp.Token()).WithUserAgent(agent.AgentUserAgent + "pc")
	p.must(fake.Create(ctx, "deployments", app("web", "shop"), nil))
	if e := last(); e.Action != "create" || e.Resource != "deployments" || e.Name != "web" {
		t.Errorf("a change by somebody who says to be an agent is missing: %+v", e)
	}
	before := last()
	p.must(fake.Create(ctx, "nodes", &api.Node{Metadata: api.ObjectMeta{Name: "pc"}}, nil))
	if e := last(); !e.Time.Equal(before.Time) {
		t.Errorf("an agent that starts is not worth an entry: %+v", e)
	}

	// The API also accepts short names. The app's page asks for "deployments".
	p.must(dev.Do(ctx, http.MethodDelete, "/api/v1/deploy/web", nil, nil))
	if e := last(); e.Action != "delete" || e.Resource != "deployments" || e.Project != "shop" {
		t.Errorf("deleted with a short name: %+v", e)
	}

	p.must(p.system.Create(ctx, "deployments", app("infra", "bank"), nil))
	if _, err := dev.Scale(ctx, "infra", 0); p.code(err) != http.StatusForbidden {
		t.Errorf("scale in another project: %v", err)
	}
	if e := last(); e.Allowed || e.Name != "infra" || e.Project != "bank" {
		t.Errorf("a refused attempt must say where: %+v", e)
	}
}
