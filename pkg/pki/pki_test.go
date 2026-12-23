package pki

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestLoadOrCreateKeepsCAAndCoversHosts(t *testing.T) {
	dir := t.TempDir()
	b1, err := LoadOrCreate(dir, Hosts("10.0.0.5"))
	if err != nil {
		t.Fatal(err)
	}
	if !b1.CA.IsCA || b1.Server().Leaf.CheckSignatureFrom(b1.CA) != nil {
		t.Fatal("the server certificate must be signed by the CA")
	}
	b2, err := LoadOrCreate(dir, Hosts("10.0.0.5"))
	if err != nil {
		t.Fatal(err)
	}
	if b2.Fingerprint() != b1.Fingerprint() || string(b2.Server().Leaf.Raw) != string(b1.Server().Leaf.Raw) {
		t.Fatal("certificates must be reused across restarts")
	}
	// The address changed (DHCP): new server certificate, same CA, so the
	// pinned fingerprint of every agent stays valid.
	b3, err := LoadOrCreate(dir, Hosts("10.0.0.9"))
	if err != nil {
		t.Fatal(err)
	}
	if b3.Fingerprint() != b1.Fingerprint() {
		t.Fatal("the CA must not change")
	}
	if err := b3.Server().Leaf.VerifyHostname("10.0.0.9"); err != nil {
		t.Fatalf("new address not covered: %v", err)
	}
}

// serve starts an HTTP server behind a SniffListener (HTTPS + HTTP on one port).
func serve(t *testing.T, b *Bundle) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sl := NewSniffListener(ln, b.TLSConfig())
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			_, _ = io.WriteString(w, "tls")
		} else {
			_, _ = io.WriteString(w, "plain")
		}
	})}
	go func() { _ = srv.Serve(sl) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

func get(t *testing.T, c *http.Client, url string) (string, error) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), nil
}

func TestOnePortServesHTTPSAndHTTP(t *testing.T) {
	b, err := LoadOrCreate(t.TempDir(), Hosts())
	if err != nil {
		t.Fatal(err)
	}
	addr := serve(t, b)

	pinned := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: PinnedCA(b.Fingerprint())}}
	if body, err := get(t, pinned, "https://"+addr+"/"); err != nil || body != "tls" {
		t.Fatalf("https with the right pin: %q %v", body, err)
	}
	if body, err := get(t, &http.Client{Timeout: 5 * time.Second}, "http://"+addr+"/"); err != nil || body != "plain" {
		t.Fatalf("plain http on the same port: %q %v", body, err)
	}

	other, _ := LoadOrCreate(t.TempDir(), Hosts())
	wrong := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: PinnedCA(other.Fingerprint())}}
	if _, err := get(t, wrong, "https://"+addr+"/"); err == nil {
		t.Fatal("a server signed by another CA must be rejected")
	}
	if _, err := get(t, &http.Client{Timeout: 5 * time.Second}, "https://"+addr+"/"); err == nil {
		t.Fatal("without the pin the self-made certificate must not be trusted")
	}
}

func TestFetchCAAndPinnedConfig(t *testing.T) {
	b, _ := LoadOrCreate(t.TempDir(), Hosts())
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(b.CAPEM) })}
	go func() { _ = srv.Serve(tls.NewListener(ln, b.TLSConfig())) }()
	defer srv.Close()
	ca, err := FetchCA(context.Background(), "https://"+ln.Addr().String())
	if err != nil || Fingerprint(ca.Raw) != b.Fingerprint() {
		t.Fatalf("FetchCA: %v", err)
	}

	cert, fp, err := SelfSigned(Hosts())
	if err != nil {
		t.Fatal(err)
	}
	ln2, _ := net.Listen("tcp", "127.0.0.1:0")
	srv2 := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "agent") })}
	go func() { _ = srv2.Serve(tls.NewListener(ln2, &tls.Config{Certificates: []tls.Certificate{cert}})) }()
	defer srv2.Close()
	ok := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: PinnedConfig(fp)}}
	if body, err := get(t, ok, "https://"+ln2.Addr().String()+"/"); err != nil || body != "agent" {
		t.Fatalf("pinned agent certificate: %q %v", body, err)
	}
	bad := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: PinnedConfig("sha256:00")}}
	if _, err := get(t, bad, "https://"+ln2.Addr().String()+"/"); err == nil {
		t.Fatal("a different agent certificate must be rejected")
	}
}
