package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Orestmega/flotilla/pkg/pki"
)

// certCheckInterval is how often the running server looks whether its
// HTTPS certificate has to be replaced.
const certCheckInterval = time.Minute

// httpsSetup is how the API and dashboard serve HTTPS.
type httpsSetup struct {
	config *tls.Config
	ca     *pki.Bundle // nil with a certificate from elsewhere
	// renew replaces the certificate of the running server if needed and
	// reports whether it did.
	renew func() (bool, error)
}

// setupTLS prepares HTTPS. By default flotilla uses its own CA (see package
// pki); --tls-cert/--tls-key use a certificate from elsewhere (e.g. Let's
// Encrypt); DisableTLS turns HTTPS off (nil).
func setupTLS(cfg Config) (*httpsSetup, error) {
	if cfg.DisableTLS {
		return nil, nil
	}
	if cfg.TLSCertFile != "" || cfg.TLSKeyFile != "" {
		c := &fileCert{certFile: cfg.TLSCertFile, keyFile: cfg.TLSKeyFile}
		if _, err := c.reload(); err != nil {
			return nil, fmt.Errorf("load --tls-cert/--tls-key: %w", err)
		}
		return &httpsSetup{config: pki.ServerConfig(c.current.Load), renew: c.reload}, nil
	}
	b, err := pki.LoadOrCreate(cfg.DataDir, certHosts(cfg))
	if err != nil {
		return nil, fmt.Errorf("prepare HTTPS certificates: %w", err)
	}
	return &httpsSetup{config: b.TLSConfig(), ca: b, renew: func() (bool, error) { return b.Renew(certHosts(cfg)) }}, nil
}

// certHosts lists every name and address of this computer right now.
func certHosts(cfg Config) []string {
	addresses := LANAddresses()
	h, _, err := net.SplitHostPort(cfg.Listen)
	if ip := net.ParseIP(h); err == nil && ip != nil && !ip.IsUnspecified() {
		addresses = append(addresses, h)
	}
	hosts := pki.Hosts(addresses...)
	if err == nil && h != "" && net.ParseIP(h) == nil {
		hosts = append(hosts, h)
	}
	return hosts
}

// fileCert is a certificate from elsewhere. Tools like certbot replace the
// files every few weeks, so they are read again while the server runs.
type fileCert struct {
	certFile, keyFile string
	current           atomic.Pointer[tls.Certificate]
}

// reload keeps the current certificate if the files cannot be used, e.g.
// because only one of them has been replaced so far.
func (c *fileCert) reload() (bool, error) {
	cert, err := tls.LoadX509KeyPair(c.certFile, c.keyFile)
	if err != nil {
		return false, err
	}
	if old := c.current.Load(); old != nil && slices.EqualFunc(old.Certificate, cert.Certificate, bytes.Equal) {
		return false, nil
	}
	c.current.Store(&cert)
	return true, nil
}

// keepCertificateFresh replaces the HTTPS certificate while the server
// runs: before it expires, when this computer gets another address (a
// laptop in another network), or when the --tls-cert files change.
func (cp *ControlPlane) keepCertificateFresh(ctx context.Context) {
	t := time.NewTicker(cp.certInterval)
	defer t.Stop()
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		renewed, err := cp.https.renew()
		if renewed {
			cp.log.Info("the HTTPS certificate was replaced")
		}
		if err != nil && !failing {
			cp.log.Warn("cannot renew the HTTPS certificate, will keep trying", "error", err)
		}
		failing = err != nil
	}
}

// TLSEnabled reports whether the API is served over HTTPS (for the network).
func (cp *ControlPlane) TLSEnabled() bool { return cp.https != nil }

// CAFingerprint is the pin agents and the CLI use ("sha256:..."), or ""
// when flotilla does not use its own CA.
func (cp *ControlPlane) CAFingerprint() string {
	if cp.https == nil || cp.https.ca == nil {
		return ""
	}
	return cp.https.ca.Fingerprint()
}

// NetworkURL is the address other computers use for ip.
func (cp *ControlPlane) NetworkURL(ip string) string {
	_, port, _ := net.SplitHostPort(cp.Addr())
	scheme := "http"
	if cp.TLSEnabled() {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(ip, port)
}

// requireTLSFromNetwork keeps plain HTTP for this computer only: browsers
// on the network are redirected to https://, other plain requests refused,
// so passwords and tokens never cross the network unencrypted.
func (cp *ControlPlane) requireTLSFromNetwork(next http.Handler) http.Handler {
	if !cp.TLSEnabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil || isLoopback(r.RemoteAddr) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") {
			http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusPermanentRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"kind":"Status","code":403,"reason":"HTTPSRequired","message":"connect with https:// (plain HTTP is only accepted from this computer); agents and the CLI also need --ca-hash"}`))
	})
}

// serveCA lets people download the CA to trust it in their browser.
func (cp *ControlPlane) serveCA(w http.ResponseWriter, _ *http.Request) {
	if cp.CAFingerprint() == "" {
		http.NotFound(w, nil)
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="flotilla-ca.crt"`)
	_, _ = w.Write(cp.https.ca.CAPEM)
}

func isLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
