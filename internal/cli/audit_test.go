package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
)

func TestAuditShowsWhatFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"items": [
			{"time": "2026-12-24T10:00:00Z", "user": "olena", "action": "login", "resource": "session", "code": 200, "allowed": true},
			{"time": "2026-12-24T10:00:01Z", "user": "unknown", "action": "login", "resource": "session", "code": 401, "allowed": true},
			{"time": "2026-12-24T10:00:02Z", "user": "dev", "action": "delete", "resource": "nodes", "name": "pc", "code": 403, "allowed": false}]}`)
	}))
	defer srv.Close()
	out, err := run(t, "--server", srv.URL, "audit")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`olena .*ok`, `unknown .*failed`, `dev .*nodes/pc .*forbidden`} {
		if !regexp.MustCompile(`(?m)` + want + `$`).MatchString(out) {
			t.Errorf("no line matches %q:\n%s", want, out)
		}
	}
}
