package proxy

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func backend(t *testing.T, name string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, name)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func TestProxyRoundRobin(t *testing.T) {
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	port := freePort(t)
	svc := &api.Service{
		Metadata: api.ObjectMeta{Name: "web"},
		Spec:     api.ServiceSpec{Selector: map[string]string{"app": "web"}, Ports: []api.ServicePort{{Name: "http", Port: port}}},
		Status: api.ServiceStatus{Endpoints: []api.Endpoint{
			{Pod: "a", Addresses: map[string]string{"http": backend(t, "a")}},
			{Pod: "b", Addresses: map[string]string{"http": backend(t, "b")}},
			// an endpoint that refuses connections must be skipped
			{Pod: "dead", Addresses: map[string]string{"http": fmt.Sprintf("127.0.0.1:%d", freePort(t))}},
		}},
	}
	if err := s.Create(svc); err != nil {
		t.Fatal(err)
	}

	p := &Proxy{Store: s, Recorder: events.NewRecorder(10), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), BindAddress: "127.0.0.1"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.listeners, p.failed = map[string]*listener{}, map[string]int{}
	p.Sync(ctx)
	addr := p.Addr("web", "http")
	if addr == "" {
		t.Fatal("proxy is not listening")
	}

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	seen := map[string]int{}
	for i := 0; i < 9; i++ {
		resp, err := client.Get("http://" + addr)
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		seen[string(b)]++
	}
	if seen["a"] == 0 || seen["b"] == 0 || len(seen) != 2 {
		t.Fatalf("traffic not balanced across backends: %v", seen)
	}

	// Removing the service closes its port.
	if err := s.Delete(api.KindService, "web"); err != nil {
		t.Fatal(err)
	}
	p.Sync(ctx)
	if p.Addr("web", "http") != "" {
		t.Fatal("listener not closed after service deletion")
	}
}
