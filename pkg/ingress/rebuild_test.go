package ingress

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The routes change whenever an app starts or stops. A request that came in
// at that moment looked for its route in two different versions of the table
// and crashed.
func TestRequestsWhileRoutesChange(t *testing.T) {
	g := New(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	web := &Route{Path: "/", Service: "web", Endpoints: []string{backend(t, "web")}}
	long := &table{routes: []*Route{{Host: "blog.local", Path: "/"}, web}, next: make([]atomic.Uint64, 2)}
	short := &table{routes: []*Route{web}, next: make([]atomic.Uint64, 1)}
	g.table.Store(long)

	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				g.table.Store(short)
				g.table.Store(long)
			}
		}
	}()
	defer func() {
		close(stop)
		<-stopped
	}()
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); {
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://shop.local/", nil))
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "web") {
			t.Fatalf("got %d %q", rec.Code, rec.Body)
		}
	}
}
