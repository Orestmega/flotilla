package pki

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// flakyListener fails a few times before it accepts connections, like a
// real one does while the process has too many files open.
type flakyListener struct {
	net.Listener
	failures int
}

type temporaryError struct{}

func (temporaryError) Error() string   { return "accept: too many open files" }
func (temporaryError) Timeout() bool   { return false }
func (temporaryError) Temporary() bool { return true }

func (l *flakyListener) Accept() (net.Conn, error) {
	if l.failures > 0 {
		l.failures--
		return nil, temporaryError{}
	}
	return l.Listener.Accept()
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func testBundle(t *testing.T) *Bundle {
	t.Helper()
	b, err := LoadOrCreate(t.TempDir(), Hosts())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Anybody can make the server run out of file handles for a moment by
// opening many connections. It has to recover once they are gone.
func TestServerRecoversFromAcceptErrors(t *testing.T) {
	ln := listen(t)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })}
	served := make(chan error, 1)
	go func() {
		served <- srv.Serve(NewSniffListener(&flakyListener{Listener: ln, failures: 3}, testBundle(t).TLSConfig()))
	}()
	t.Cleanup(func() { _ = srv.Close() })

	body, err := get(t, &http.Client{Timeout: 3 * time.Second}, "http://"+ln.Addr().String()+"/")
	if err != nil || body != "ok" {
		t.Fatalf("after temporary accept errors: %q, %v", body, err)
	}
	select {
	case err := <-served:
		t.Fatalf("the server stopped: %v", err)
	default:
	}
}

func TestAcceptFailsAfterClose(t *testing.T) {
	l := NewSniffListener(listen(t), testBundle(t).TLSConfig())
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		done := make(chan error, 1)
		go func() {
			_, err := l.Accept()
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, net.ErrClosed) {
				t.Fatalf("Accept #%d after Close = %v, want net.ErrClosed", i+1, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("Accept #%d hangs after Close", i+1)
		}
	}
}

// The first byte decides between HTTPS and HTTP, and some clients never
// send one (a slow network, a port scanner, an attack). Everyone else must
// not have to wait for them.
func TestSilentClientsDoNotBlockOthers(t *testing.T) {
	addr := serve(t, testBundle(t))
	for range 50 {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
	}
	start := time.Now()
	if body, err := get(t, &http.Client{Timeout: 5 * time.Second}, "http://"+addr+"/"); err != nil || body != "plain" {
		t.Fatalf("%q, %v", body, err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("waited %v behind clients that sent nothing", d)
	}
}

// The server often answers before it has read the whole request ("not
// signed in", "too large"). It then has to say goodbye properly: closing
// the connection with unread data makes the system throw the answer away.
func TestEarlyAnswerIsNotLost(t *testing.T) {
	ln := listen(t)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})}
	go func() { _ = srv.Serve(NewSniffListener(ln, testBundle(t).TLSConfig())) }()
	t.Cleanup(func() { _ = srv.Close() })

	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// Little enough to fit into the buffers of every system. Otherwise the
	// client is still writing when the connection ends.
	fmt.Fprintf(c, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 10000000\r\n\r\n%s", strings.Repeat("x", 60<<10))
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	answer, err := io.ReadAll(c)
	if err != nil || !strings.HasPrefix(string(answer), "HTTP/1.1 401") {
		t.Fatalf("answer = %.40q, %v; want the 401 and a clean end", answer, err)
	}
}
