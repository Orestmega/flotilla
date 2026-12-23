package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// People send the output of --help to each other when something does not
// work, and it ends up in screenshots and logs.
func TestHelpDoesNotShowTheToken(t *testing.T) {
	t.Setenv("FLOTILLA_TOKEN", "flt_secret")
	for _, args := range [][]string{{"--help"}, {"get", "--help"}, {"agent", "--help"}} {
		out, err := run(t, args...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "--token") || strings.Contains(out, "flt_secret") {
			t.Errorf("flotilla %s:\n%s", strings.Join(args, " "), out)
		}
	}
}

func TestTokenFromTheEnvironment(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"items": []}`))
	}))
	defer srv.Close()
	t.Setenv("FLOTILLA_TOKEN", "flt_env")
	for want, args := range map[string][]string{
		"Bearer flt_env":  {"--server", srv.URL, "get", "nodes"},
		"Bearer flt_flag": {"--server", srv.URL, "--token", "flt_flag", "get", "nodes"},
	} {
		if _, err := run(t, args...); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("sent %q, want %q", got, want)
		}
	}
}
