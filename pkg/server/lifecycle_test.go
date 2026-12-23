package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/pki"
	"github.com/Orestmega/flotilla/pkg/store"
)

// openWatch opens an event stream the way a dashboard tab does.
func openWatch(t *testing.T, cp *ControlPlane) *bufio.Reader {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, cp.LocalURL()+"/api/v1/watch", nil)
	req.Header.Set("Authorization", "Bearer "+cp.Token())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("watch: %s", resp.Status)
	}
	return bufio.NewReader(resp.Body)
}

// Windows gives a program five seconds when its window is closed. Waiting
// for dashboards that will never hang up would waste most of them.
func TestStopDoesNotWaitForOpenDashboards(t *testing.T) {
	cp, stop := startControlPlane(t, nil)
	stream := openWatch(t, cp)
	start := time.Now()
	stop()
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("stopping took %v with a dashboard open", d)
	}
	if err := waitForLine(stream, "never sent"); err == nil {
		t.Error("the stream is still open")
	}
}

// If the API cannot go on, Run has to say so instead of leaving a program
// behind that looks alive but answers nobody.
func TestRunEndsWhenTheListenerDies(t *testing.T) {
	cp := newForRun(t, nil)
	done := make(chan error, 1)
	go func() { done <- cp.Run(context.Background()) }()
	openWatch(t, cp) // it is up
	_ = cp.ln.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Run returned no error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run hangs after the API stopped")
	}
}

// Starting flotilla twice must not replace the certificates (and with them
// the fingerprint every agent trusts) under the running one.
func TestSecondInstanceLeavesTheCertificatesAlone(t *testing.T) {
	t.Parallel() // the second instance waits two seconds for the first one
	dir := t.TempDir()
	first, err := store.OpenBolt(filepath.Join(dir, "state.db")) // the first one is just starting
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err := New(Config{Listen: "127.0.0.1:0", DataDir: dir, DisableProxy: true, IngressAddr: "off"}); err == nil {
		t.Fatal("two control planes share a data directory")
	}
	if _, err := os.Stat(filepath.Join(dir, pki.Dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the second instance wrote certificates (%v)", err)
	}
}

// servedCertificate returns the fingerprint of the certificate that new
// connections get.
func servedCertificate(t *testing.T, cp *ControlPlane) string {
	t.Helper()
	c, err := tls.Dial("tcp", cp.Addr(), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return pki.Fingerprint(c.ConnectionState().PeerCertificates[0].Raw)
}

// certbot replaces the files of a Let's Encrypt certificate every two
// months. The running server has to pick them up before the old one expires.
func TestReplacedCertificateFilesAreUsed(t *testing.T) {
	first, second := otherBundle(t), otherBundle(t)
	certFile, keyFile := filepath.Join(t.TempDir(), "own.crt"), filepath.Join(t.TempDir(), "own.key")
	writeKeyPair(t, first, certFile, keyFile)
	cp, _ := startControlPlane(t, func(c *Config) { c.TLSCertFile, c.TLSKeyFile = certFile, keyFile }, checkCertificateOften)
	want := func(what string, b *pki.Bundle) {
		t.Helper()
		if got := servedCertificate(t, cp); got != pki.Fingerprint(b.Server().Certificate[0]) {
			t.Fatalf("%s: the wrong certificate is served", what)
		}
	}
	want("at the start", first)

	// Half replaced: the certificate and key do not match. Keep the old one.
	if err := os.WriteFile(certFile, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * certTestInterval)
	want("while the files are being replaced", first)

	writeKeyPair(t, second, certFile, keyFile)
	deadline := time.Now().Add(5 * time.Second)
	for servedCertificate(t, cp) == pki.Fingerprint(first.Server().Certificate[0]) && time.Now().Before(deadline) {
		time.Sleep(certTestInterval)
	}
	want("after the files were replaced", second)
}

const certTestInterval = 20 * time.Millisecond

func checkCertificateOften(cp *ControlPlane) { cp.certInterval = certTestInterval }

func otherBundle(t *testing.T) *pki.Bundle {
	t.Helper()
	b, err := pki.LoadOrCreate(t.TempDir(), pki.Hosts())
	if err != nil {
		t.Fatal(err)
	}
	return b
}
