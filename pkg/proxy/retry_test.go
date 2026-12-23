package proxy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// A service whose port was taken by another program never got it, even long
// after that program had ended.
func TestBusyPortIsTriedAgain(t *testing.T) {
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	port := other.Addr().(*net.TCPAddr).Port
	_ = s.Create(&api.Service{Metadata: api.ObjectMeta{Name: "web"}, Spec: api.ServiceSpec{Ports: []api.ServicePort{{Name: "http", Port: port}}}})
	rec := events.NewRecorder(10)
	p := &Proxy{Store: s, Recorder: rec, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), BindAddress: "127.0.0.1",
		listeners: map[string]*listener{}, failed: map[string]int{}}
	defer func() {
		for _, l := range p.listeners {
			_ = l.ln.Close()
		}
	}()
	for range 3 {
		p.Sync(context.Background())
	}
	// It is said once, not every ten seconds.
	if evs := rec.List(api.KindService, "web"); len(evs) != 1 || evs[0].Count != 1 {
		t.Errorf("events = %+v, want one", evs)
	}
	_ = other.Close()
	p.Sync(context.Background())
	if p.Addr("web", "http") == "" {
		t.Error("the port is free again, but the service does not use it")
	}
}

// failing is a listener that fails a few times, as if the computer had run
// out of file handles, before it accepts connections again.
type failing struct {
	net.Listener
	mu   sync.Mutex
	left int
}

func (f *failing) Accept() (net.Conn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.left > 0 {
		f.left--
		return nil, errors.New("too many open files")
	}
	return f.Listener.Accept()
}

func TestPortSurvivesATemporaryError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &listener{ln: &failing{Listener: ln, left: 3}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	l.endpoints.Store(&[]string{backend(t, "a")})
	ended := make(chan struct{})
	go func() {
		l.serve()
		close(ended)
	}()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Errorf("the port is dead after a temporary error: %v", err)
	} else {
		resp.Body.Close()
	}
	_ = ln.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("closing the port did not end its loop")
	}
}
