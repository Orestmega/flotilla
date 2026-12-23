package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/audit"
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
