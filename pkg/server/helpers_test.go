package server

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/pki"
)

// newControlPlane creates a control plane that listens but does not run.
func newControlPlane(t *testing.T, change func(*Config)) *ControlPlane {
	t.Helper()
	cp := newForRun(t, change)
	t.Cleanup(func() {
		_ = cp.ln.Close()
		_ = cp.audit.Close()
		_ = cp.store.Close()
	})
	return cp
}

// startControlPlane runs a control plane. stop ends it and waits; it is
// called at the end of the test unless the test did so itself.
func startControlPlane(t *testing.T, change func(*Config), prepare ...func(*ControlPlane)) (cp *ControlPlane, stop func()) {
	t.Helper()
	cp = newForRun(t, change)
	for _, fn := range prepare {
		fn(cp)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- cp.Run(ctx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("control plane: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("control plane did not stop")
		}
	})
	t.Cleanup(stop)
	return cp, stop
}

func newForRun(t *testing.T, change func(*Config)) *ControlPlane {
	t.Helper()
	cfg := Config{
		Listen:       "127.0.0.1:0",
		DisableProxy: true,
		IngressAddr:  "off",
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if change != nil {
		change(&cfg)
	}
	if cfg.DataDir == "" {
		cfg.DataDir = t.TempDir()
	}
	cp, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cp.auth.HashIterations = 1000 // slow hashes took a third of the time of these tests
	return cp
}

// writeKeyPair saves the server certificate of b the way other tools
// (certbot, for example) hand over theirs: as two PEM files.
func writeKeyPair(t *testing.T, b *pki.Bundle, certFile, keyFile string) {
	t.Helper()
	var certPEM []byte
	for _, der := range b.Server().Certificate {
		certPEM = append(certPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	der, err := x509.MarshalPKCS8PrivateKey(b.Server().PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
}
