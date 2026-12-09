package server

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/Orestmega/flotilla/pkg/pki"
)

// setupTLS prepares HTTPS for the API and dashboard. By default flotilla
// uses its own CA (see package pki); --tls-cert/--tls-key use a certificate
// from elsewhere (e.g. Let's Encrypt); DisableTLS turns HTTPS off.
func setupTLS(cfg Config) (*tls.Config, *pki.Bundle, error) {
	if cfg.DisableTLS {
		return nil, nil, nil
	}
	if cfg.TLSCertFile != "" || cfg.TLSKeyFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return nil, nil, fmt.Errorf("load --tls-cert/--tls-key: %w", err)
		}
		return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}, nil, nil
	}
	hosts := pki.Hosts(LANAddresses()...)
	if h, _, err := net.SplitHostPort(cfg.Listen); err == nil {
		if ip := net.ParseIP(h); ip != nil && !ip.IsUnspecified() {
			hosts = pki.Hosts(append(LANAddresses(), h)...)
		} else if ip == nil && h != "" {
			hosts = append(hosts, h)
		}
	}
	b, err := pki.LoadOrCreate(cfg.DataDir, hosts)
	if err != nil {
		return nil, nil, fmt.Errorf("prepare HTTPS certificates: %w", err)
	}
	return b.TLSConfig(), b, nil
}

// TLSEnabled reports whether the API is served over HTTPS (for the network).
func (cp *ControlPlane) TLSEnabled() bool { return cp.tls != nil }

// CAFingerprint is the pin agents and the CLI use ("sha256:..."), or ""
// when flotilla does not use its own CA.
func (cp *ControlPlane) CAFingerprint() string {
	if cp.pki == nil {
		return ""
	}
	return cp.pki.Fingerprint()
}

// NetworkURL is the address other computers use for ip.
func (cp *ControlPlane) NetworkURL(ip string) string {
	_, port, _ := net.SplitHostPort(cp.Addr())
	scheme := "http"
	if cp.tls != nil {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(ip, port)
}

// requireTLSFromNetwork keeps plain HTTP for this computer only: browsers
// on the network are redirected to https://, other plain requests refused,
// so passwords and tokens never cross the network unencrypted.
func (cp *ControlPlane) requireTLSFromNetwork(next http.Handler) http.Handler {
	if cp.tls == nil {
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
	if cp.pki == nil {
		http.NotFound(w, nil)
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="flotilla-ca.crt"`)
	_, _ = w.Write(cp.pki.CAPEM)
}

func isLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
