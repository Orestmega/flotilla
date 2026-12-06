package ingress

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

func backend(t *testing.T, name string) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s %s %s", name, r.URL.Path, r.Header.Get("X-Forwarded-Host"))
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func service(name string, addrs ...string) *api.Service {
	svc := &api.Service{
		Metadata: api.ObjectMeta{Name: name},
		Spec:     api.ServiceSpec{Selector: map[string]string{"app": name}, Ports: []api.ServicePort{{Name: "http", Port: 9000}}},
	}
	for i, a := range addrs {
		svc.Status.Endpoints = append(svc.Status.Endpoints, api.Endpoint{Pod: fmt.Sprintf("%s-%d", name, i), Addresses: map[string]string{"http": a}})
	}
	return svc
}

func TestRouting(t *testing.T) {
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_ = s.Create(service("web", backend(t, "web")))
	_ = s.Create(service("api", backend(t, "api-a"), backend(t, "api-b")))
	_ = s.Create(service("blog", backend(t, "blog")))
	_ = s.Create(service("empty"))
	ing := &api.Ingress{Metadata: api.ObjectMeta{Name: "main"}, Spec: api.IngressSpec{Rules: []api.IngressRule{
		{Paths: []api.IngressPath{{Path: "/", Service: "web"}, {Path: "/api", Service: "api", StripPrefix: true}, {Path: "/down", Service: "empty"}}},
		{Host: "blog.local", Paths: []api.IngressPath{{Service: "blog"}}},
	}}}
	api.SetDefaults(ing)
	if err := api.Validate(ing); err != nil {
		t.Fatal(err)
	}
	_ = s.Create(ing)

	g := New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	g.Rebuild()
	front := httptest.NewServer(g)
	defer front.Close()

	get := func(host, path string) (int, string) {
		req, _ := http.NewRequest("GET", front.URL+path, nil)
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	if code, body := get("localhost", "/index.html"); code != 200 || !strings.HasPrefix(body, "web /index.html") {
		t.Fatalf("default route: %d %q", code, body)
	}
	if _, body := get("localhost", "/api/users"); !strings.Contains(body, " /users") || !strings.HasPrefix(body, "api-") {
		t.Fatalf("prefix route with strip: %q", body)
	}
	if _, body := get("localhost", "/apix"); !strings.HasPrefix(body, "web ") {
		t.Fatalf("/apix must not match /api: %q", body)
	}
	if _, body := get("blog.local:80", "/post/1"); !strings.HasPrefix(body, "blog /post/1 blog.local") {
		t.Fatalf("host route: %q", body)
	}
	if code, _ := get("localhost", "/down/x"); code != http.StatusServiceUnavailable {
		t.Fatalf("service without endpoints: %d", code)
	}

	// Requests are balanced across endpoints.
	seen := map[string]bool{}
	for i := 0; i < 6; i++ {
		_, body := get("localhost", "/api/x")
		seen[strings.Fields(body)[0]] = true
	}
	if !seen["api-a"] || !seen["api-b"] {
		t.Fatalf("not balanced: %v", seen)
	}
}

func TestNoRoute(t *testing.T) {
	s, _ := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	defer s.Close()
	g := New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	g.Rebuild()
	rec := httptest.NewRecorder()
	g.ServeHTTP(rec, httptest.NewRequest("GET", "http://x/y", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "No route") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}
