package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

func TestControlPlaneWithAuth(t *testing.T) {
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

	// Without credentials the API is closed, but the UI is public.
	if err := client.New(base).Get(ctx, "nodes", "x", &api.Node{}); !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("expected auth error, got %v", err)
	}
	resp, err := http.Get(base + "/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("UI not served: %v", err)
	}
	resp.Body.Close()

	// The cluster token works for machines.
	c := client.New(base).WithStaticToken(cp.Token())
	var list api.List[api.Node]
	if err := c.List(ctx, "nodes", client.ListOptions{}, &list); err != nil {
		t.Fatalf("token auth: %v", err)
	}

	// A person sets a password and then uses the session cookie.
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	post := func(path, body string, header bool) int {
		req, _ := http.NewRequest("POST", base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if header {
			req.Header.Set("X-Flotilla-Request", "1")
		}
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post("/api/auth/setup", `{"username":"admin","password":"correct horse"}`, true); code != 200 {
		t.Fatalf("setup: %d", code)
	}
	if !cp.PasswordConfigured() {
		t.Fatal("password not stored")
	}
	resp, err = browser.Get(base + "/api/v1/info")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("cookie auth: %v %d", err, resp.StatusCode)
	}
	resp.Body.Close()
	if code := post("/api/v1/apply", "kind: Service\nmetadata: {name: s}\nspec: {selector: {a: b}, ports: [{port: 9999}]}\n", false); code != http.StatusForbidden {
		t.Fatalf("cookie write without CSRF header must be rejected, got %d", code)
	}
}

func TestSecondInstanceReportsAddressInUse(t *testing.T) {
	cp, err := New(Config{Listen: "127.0.0.1:0", DataDir: t.TempDir(), DisableProxy: true, IngressAddr: "off"})
	if err != nil {
		t.Fatal(err)
	}
	defer cp.store.Close()
	defer cp.audit.Close()
	defer cp.ln.Close()
	_, err = New(Config{Listen: cp.Addr(), DataDir: t.TempDir(), DisableProxy: true, IngressAddr: "off"})
	if err == nil || !strings.Contains(err.Error(), ErrAddressInUse.Error()) {
		t.Fatalf("expected address-in-use error, got %v", err)
	}
}

func TestInsecureModeTellsDashboardNoLoginNeeded(t *testing.T) {
	cp, err := New(Config{Listen: "127.0.0.1:0", DataDir: t.TempDir(), DisableProxy: true, DisableAuth: true, IngressAddr: "off"})
	if err != nil {
		t.Fatal(err)
	}
	defer cp.store.Close()
	defer cp.audit.Close()
	defer cp.ln.Close()
	srv := httptest.NewServer(cp.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/auth/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st struct{ Configured, Authenticated bool }
	_ = json.NewDecoder(resp.Body).Decode(&st)
	if resp.StatusCode != 200 || !st.Configured || !st.Authenticated {
		t.Fatalf("status: %d %+v", resp.StatusCode, st)
	}
}

func TestPlainHTTPFromTheNetworkIsRefused(t *testing.T) {
	cp, err := New(Config{Listen: "127.0.0.1:0", DataDir: t.TempDir(), DisableProxy: true, IngressAddr: "off"})
	if err != nil {
		t.Fatal(err)
	}
	defer cp.store.Close()
	defer cp.audit.Close()
	defer cp.ln.Close()
	h := cp.Handler()
	do := func(method, path, remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := do("GET", "/api/auth/status", "127.0.0.1:5000"); rec.Code != http.StatusOK {
		t.Fatalf("plain HTTP from this computer must keep working: %d", rec.Code)
	}
	if rec := do("GET", "/", "192.168.1.20:5000"); rec.Code != http.StatusPermanentRedirect || !strings.HasPrefix(rec.Header().Get("Location"), "https://") {
		t.Fatalf("browsers on the network must be sent to https: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do("POST", "/api/auth/login", "192.168.1.20:5000"); rec.Code != http.StatusForbidden {
		t.Fatalf("a password over plain HTTP from the network must be refused: %d", rec.Code)
	}
	if rec := do("GET", "/ca.crt", "127.0.0.1:5000"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "BEGIN CERTIFICATE") {
		t.Fatalf("the CA must be downloadable: %d", rec.Code)
	}
}
