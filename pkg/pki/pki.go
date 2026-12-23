// Package pki gives flotilla HTTPS without any setup, the way k3s and
// kubeadm do: on first start the control plane creates its own certificate
// authority (CA) and signs a server certificate for every name and address
// it can be reached on. Agents and the CLI trust the server by pinning the
// CA's fingerprint ("sha256:..."), so nobody can impersonate it, and
// browsers can import the CA once to stop warning.
package pki

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Orestmega/flotilla/internal/atomicfile"
)

const (
	// Dir is the folder inside the data directory holding the certificates.
	Dir = "pki"

	caLifetime     = 10 * 365 * 24 * time.Hour
	serverLifetime = 397 * 24 * time.Hour
	renewBefore    = 30 * 24 * time.Hour
)

// Bundle is the control plane's CA and server certificate.
type Bundle struct {
	CA    *x509.Certificate
	CAPEM []byte
	caKey *ecdsa.PrivateKey
	dir   string
	now   func() time.Time

	renewing sync.Mutex                      // one Renew at a time
	server   atomic.Pointer[tls.Certificate] // leaf + CA, so clients can see the whole chain
}

// Fingerprint returns the pin of a DER certificate: "sha256:<hex>".
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Fingerprint returns the pin of the CA.
func (b *Bundle) Fingerprint() string { return Fingerprint(b.CA.Raw) }

// Server returns the current server certificate.
func (b *Bundle) Server() *tls.Certificate { return b.server.Load() }

// TLSConfig returns a server configuration using the bundle.
func (b *Bundle) TLSConfig() *tls.Config { return ServerConfig(b.Server) }

// ServerConfig returns the configuration of an HTTPS server. It asks for
// the certificate on every new connection, so the certificate can be
// renewed while the server is running.
//
// It offers HTTP/2, which net/http takes care of when a listener hands it a
// *tls.Conn. Browsers need it: they open at most six HTTP/1.1 connections
// per server, and every dashboard tab keeps one busy with live updates.
func ServerConfig(current func() *tls.Certificate) *tls.Config {
	return &tls.Config{
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return current(), nil },
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1"},
	}
}

// LoadOrCreate loads the CA and server certificate from dataDir/pki,
// creating them if needed. The server certificate is re-issued when it is
// about to expire or does not cover every host (addresses change).
func LoadOrCreate(dataDir string, hosts []string) (*Bundle, error) {
	b := &Bundle{dir: filepath.Join(dataDir, Dir), now: time.Now}
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return nil, err
	}
	if err := b.loadCA(); err != nil {
		return nil, err
	}
	b.loadServer()
	if _, err := b.Renew(hosts); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *Bundle) loadCA() error {
	certPath, keyPath := filepath.Join(b.dir, "ca.crt"), filepath.Join(b.dir, "ca.key")
	certPEM, err1 := os.ReadFile(certPath)
	keyPEM, err2 := os.ReadFile(keyPath)
	// Every agent and CLI trusts this CA by its fingerprint, so a new one is
	// only made when there is none, not when it cannot be read right now.
	for _, err := range []error{err1, err2} {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err1 == nil && err2 == nil {
		cert, key, err := parsePair(certPEM, keyPEM)
		if err != nil {
			return fmt.Errorf("read %s and %s: %w", certPath, keyPath, err)
		}
		b.CA, b.CAPEM, b.caKey = cert, certPEM, key
		return nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: "flotilla CA " + host, Organization: []string{"flotilla"}},
		NotBefore:             b.now().Add(-time.Hour),
		NotAfter:              b.now().Add(caLifetime),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	if b.CA, err = x509.ParseCertificate(der); err != nil {
		return err
	}
	b.CAPEM, b.caKey = certToPEM(der), key
	return savePair(certPath, b.CAPEM, keyPath, key)
}

// loadServer reuses the saved server certificate. If there is none, or it
// is damaged, Renew makes a new one.
func (b *Bundle) loadServer() {
	certPEM, err1 := os.ReadFile(filepath.Join(b.dir, "server.crt"))
	keyPEM, err2 := os.ReadFile(filepath.Join(b.dir, "server.key"))
	if err1 != nil || err2 != nil {
		return
	}
	if cert, key, err := parsePair(certPEM, keyPEM); err == nil {
		b.server.Store(&tls.Certificate{Certificate: [][]byte{cert.Raw, b.CA.Raw}, PrivateKey: key, Leaf: cert})
	}
}

// Renew issues a new server certificate if the current one is about to
// expire or does not cover every host, and reports whether it did. The CA
// stays the same, so nobody has to trust anything again, and connections
// that are already open go on.
func (b *Bundle) Renew(hosts []string) (bool, error) {
	b.renewing.Lock()
	defer b.renewing.Unlock()
	if cur := b.Server(); cur != nil && b.stillGood(cur.Leaf, hosts) {
		return false, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return false, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: "flotilla", Organization: []string{"flotilla"}},
		NotBefore:    b.now().Add(-time.Hour),
		NotAfter:     b.now().Add(serverLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	addHosts(tmpl, hosts)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, b.CA, &key.PublicKey, b.caKey)
	if err != nil {
		return false, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return false, err
	}
	b.server.Store(&tls.Certificate{Certificate: [][]byte{der, b.CA.Raw}, PrivateKey: key, Leaf: leaf})
	return true, savePair(filepath.Join(b.dir, "server.crt"), certToPEM(der), filepath.Join(b.dir, "server.key"), key)
}

// stillGood: signed by our CA, not about to expire, covers every host.
func (b *Bundle) stillGood(cert *x509.Certificate, hosts []string) bool {
	if cert.CheckSignatureFrom(b.CA) != nil || cert.NotAfter.Sub(b.now()) < renewBefore {
		return false
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			if !slices.ContainsFunc(cert.IPAddresses, ip.Equal) {
				return false
			}
		} else if !slices.Contains(cert.DNSNames, strings.ToLower(h)) {
			return false
		}
	}
	return true
}

// SelfSigned makes an in-memory certificate for hosts (used by agents for
// their own API; the control plane pins its fingerprint).
func SelfSigned(hosts []string) (tls.Certificate, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: "flotilla agent"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(serverLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	addHosts(tmpl, hosts)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, Fingerprint(der), nil
}

// PinnedConfig returns a client configuration that accepts exactly the
// certificate with the given fingerprint (for agent APIs).
func PinnedConfig(fingerprint string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // replaced by the fingerprint check below
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) > 0 && Fingerprint(raw[0]) == fingerprint {
				return nil
			}
			return errors.New("certificate does not match the pinned fingerprint")
		},
	}
}

// Hosts lists the names and addresses a server on this computer is
// reachable on: localhost, the host name and the given IPs.
func Hosts(ips ...string) []string {
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	if h, err := os.Hostname(); err == nil && h != "" {
		hosts = append(hosts, strings.ToLower(h))
	}
	for _, ip := range ips {
		if ip != "" && !slices.Contains(hosts, ip) {
			hosts = append(hosts, ip)
		}
	}
	return hosts
}

func addHosts(tmpl *x509.Certificate, hosts []string) {
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, strings.ToLower(h))
		}
	}
}

func parsePair(certPEM, keyPEM []byte) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, _ := pem.Decode(certPEM)
	kb, _ := pem.Decode(keyPEM)
	if cb == nil || kb == nil {
		return nil, nil, errors.New("not a PEM certificate and key")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	if !key.PublicKey.Equal(cert.PublicKey) {
		return nil, nil, errors.New("the key does not belong to the certificate")
	}
	return cert, key, nil
}

func certToPEM(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// savePair writes the key first: a certificate without its key would be
// useless, and parsePair notices a key that is newer than the certificate.
func savePair(certPath string, certPEM []byte, keyPath string, key *ecdsa.PrivateKey) error {
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return err
	}
	return atomicfile.Write(certPath, certPEM, 0o644)
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	return n
}

// PinnedCA returns a client configuration that trusts only servers whose
// certificate was issued by the CA with the given fingerprint. The server
// sends its CA along with its certificate, so no download is needed.
func PinnedCA(fingerprint string) *tls.Config {
	fingerprint = strings.ToLower(strings.TrimSpace(fingerprint))
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // replaced by VerifyConnection
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the server sent no certificate")
			}
			var ca *x509.Certificate
			for _, c := range cs.PeerCertificates {
				if Fingerprint(c.Raw) == fingerprint {
					ca = c
				}
			}
			if ca == nil {
				return fmt.Errorf("the server's certificate authority does not match %s: wrong --ca-hash, or someone is impersonating the server", fingerprint)
			}
			roots := x509.NewCertPool()
			roots.AddCert(ca)
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots})
			return err
		},
	}
}

// FetchCA downloads a server's CA certificate without checking it, for a
// trust-on-first-use prompt: the caller must show the fingerprint to the
// person and let them compare it before trusting it.
func FetchCA(ctx context.Context, base string) (*x509.Certificate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/ca.crt", nil)
	if err != nil {
		return nil, err
	}
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // the fingerprint is confirmed by a person
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server has no certificate authority to download (%s)", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	return ParseCertPEM(b)
}

// ParseCertPEM parses one PEM certificate.
func ParseCertPEM(b []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("not a PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}
