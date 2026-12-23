package cli

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const remoteHost = "192.0.2.10:7070" // reserved for documentation, belongs to nobody

// remoteServer answers all requests to other computers during the test. It
// returns everything it was sent.
func remoteServer(t *testing.T, h http.HandlerFunc) (received *strings.Builder) {
	t.Helper()
	received = &strings.Builder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received.WriteString(r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization") + " " + string(body) + "\n")
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	tr := http.DefaultTransport.(*http.Transport)
	dial := tr.DialContext
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dial(ctx, network, srv.Listener.Addr().String())
	}
	t.Cleanup(func() {
		tr.CloseIdleConnections()
		tr.DialContext = dial
	})
	return received
}

// A flotilla server accepts plain http:// only from its own computer. It
// can say so only after it has received the request, and by then everybody
// on the network could have read the password or the token in it.
func TestNoSecretsOverPlainHTTP(t *testing.T) {
	refuse := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"kind":"Status","code":403,"reason":"HTTPSRequired","message":"connect with https://"}`)
	}
	for name, args := range map[string][]string{
		"login": {"login", "--server", "http://" + remoteHost, "--username", "olena", "--password", "hunter2"},
		"agent": {"agent", "--server", "http://" + remoteHost, "--token", "flt_hunter2", "--data-dir", t.TempDir(), "--listen", "127.0.0.1:0"},
	} {
		t.Run(name, func(t *testing.T) {
			received := remoteServer(t, refuse)
			out, err := run(t, args...)
			if strings.Contains(received.String(), "hunter2") {
				t.Errorf("the server received:\n%s", received)
			}
			if err == nil || !strings.Contains(err.Error(), "https://"+remoteHost) {
				t.Errorf("the error must show the right address: %v\n%s", err, out)
			}
		})
	}
}

// With --no-tls, or an older version, there is only plain http://.
func TestLoginToAPlainHTTPServerWarns(t *testing.T) {
	remoteServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"token":"flu_x","username":"olena"}`)
	})
	out, err := run(t, "login", "--server", "http://"+remoteHost, "--username", "olena", "--password", "hunter2")
	if err != nil || !strings.Contains(out, "warning") || !strings.Contains(out, "Signed in") {
		t.Errorf("%v\n%s", err, out)
	}
}
