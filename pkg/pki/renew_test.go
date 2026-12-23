package pki

import (
	"crypto/tls"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err == nil {
		err = os.WriteFile(to, b, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// A power cut between writing the new key and the new certificate must not
// break HTTPS for good.
func TestServerKeyOfAnotherCertificateIsReplaced(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	for _, d := range []string{dir, other} {
		if _, err := LoadOrCreate(d, Hosts()); err != nil {
			t.Fatal(err)
		}
	}
	copyFile(t, filepath.Join(other, Dir, "server.key"), filepath.Join(dir, Dir, "server.key"))

	b, err := LoadOrCreate(dir, Hosts())
	if err != nil {
		t.Fatal(err)
	}
	addr := serve(t, b)
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: PinnedCA(b.Fingerprint())}}
	if body, err := get(t, c, "https://"+addr+"/"); err != nil || body != "tls" {
		t.Fatalf("HTTPS is broken: %q, %v", body, err)
	}
}

// Quietly starting over with a new CA would make every agent and CLI
// refuse the server, so that must never happen because of a mix-up.
func TestCAKeyOfAnotherCAIsRefused(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	for _, d := range []string{dir, other} {
		if _, err := LoadOrCreate(d, Hosts()); err != nil {
			t.Fatal(err)
		}
	}
	copyFile(t, filepath.Join(other, Dir, "ca.key"), filepath.Join(dir, Dir, "ca.key"))
	if _, err := LoadOrCreate(dir, Hosts()); err == nil || !strings.Contains(err.Error(), "ca.crt") {
		t.Fatalf("err = %v, want one that names the file", err)
	}
}

func TestUnreadableCAKeyIsAnError(t *testing.T) {
	dir := t.TempDir()
	before, err := LoadOrCreate(dir, Hosts())
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, Dir, "ca.key")
	if err := os.Chmod(key, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(key); err == nil {
		t.Skip("this user can read every file (Windows, root)")
	}
	if b, err := LoadOrCreate(dir, Hosts()); err == nil {
		t.Fatalf("made a new CA (%v) because the key of %s could not be read", b.Fingerprint(), before.Fingerprint())
	}
}

// servedCertificate returns the certificate a new connection gets.
func servedCertificate(t *testing.T, addr string) []byte {
	t.Helper()
	c, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.ConnectionState().PeerCertificates[0].Raw
}

// flotilla runs for months. Its certificate must not expire on the way,
// and must follow the computer to another network.
func TestCertificateIsRenewedWhileRunning(t *testing.T) {
	dir := t.TempDir()
	b, err := LoadOrCreate(dir, Hosts("10.0.0.5"))
	if err != nil {
		t.Fatal(err)
	}
	addr := serve(t, b)
	first := b.Server().Leaf

	if renewed, err := b.Renew(Hosts("10.0.0.5")); renewed || err != nil {
		t.Fatalf("renewed a good certificate: %v, %v", renewed, err)
	}

	// Another network: another address.
	if renewed, err := b.Renew(Hosts("10.0.0.9")); !renewed || err != nil {
		t.Fatalf("Renew = %v, %v", renewed, err)
	}
	second := b.Server().Leaf
	if err := second.VerifyHostname("10.0.0.9"); err != nil {
		t.Fatal(err)
	}
	if got := servedCertificate(t, addr); string(got) != string(second.Raw) || string(got) == string(first.Raw) {
		t.Fatal("new connections still get the old certificate")
	}

	// A year later.
	b.now = func() time.Time { return second.NotAfter.Add(-renewBefore + time.Hour) }
	if renewed, err := b.Renew(Hosts("10.0.0.9")); !renewed || err != nil {
		t.Fatalf("Renew = %v, %v", renewed, err)
	}
	third := b.Server().Leaf
	if !third.NotAfter.After(second.NotAfter) || third.CheckSignatureFrom(b.CA) != nil {
		t.Fatalf("valid until %v, was %v", third.NotAfter, second.NotAfter)
	}
	if got := servedCertificate(t, addr); string(got) != string(third.Raw) {
		t.Fatal("new connections still get the old certificate")
	}

	// It is saved, so the next start uses it.
	again, err := LoadOrCreate(dir, Hosts("10.0.0.9"))
	if err != nil {
		t.Fatal(err)
	}
	if again.Fingerprint() != b.Fingerprint() || string(again.Server().Leaf.Raw) != string(third.Raw) {
		t.Fatal("the renewed certificate was not saved")
	}
	if _, err := os.Stat(filepath.Join(dir, Dir, "server.crt")); err != nil {
		t.Fatal(err)
	}
}
