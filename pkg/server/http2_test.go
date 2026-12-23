package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/pki"
)

// oneConnection returns an HTTPS client that may use a single connection,
// so requests that are open at the same time have to share it. That is only
// possible with HTTP/2.
func oneConnection(cp *ControlPlane) *http.Client {
	return &http.Client{Transport: &http.Transport{
		TLSClientConfig: pki.PinnedCA(cp.CAFingerprint()), ForceAttemptHTTP2: true, MaxConnsPerHost: 1,
	}}
}

// Browsers open at most six HTTP/1.1 connections per server, and every
// dashboard tab keeps one for live updates plus one per open log: with a few
// tabs the dashboard froze. HTTP/2 carries them all over one connection.
func TestManyStreamsShareOneConnection(t *testing.T) {
	cp, _ := startControlPlane(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	browser := oneConnection(cp)
	base := cp.NetworkURL("127.0.0.1")
	open := func(path string) *bufio.Reader {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		req.Header.Set("Authorization", "Bearer "+cp.Token())
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		if resp.StatusCode != http.StatusOK || resp.ProtoMajor != 2 {
			t.Fatalf("GET %s: %s over %s, want 200 over HTTP/2.0", path, resp.Status, resp.Proto)
		}
		return bufio.NewReader(resp.Body)
	}

	var streams []*bufio.Reader
	for range 8 {
		streams = append(streams, open("/api/v1/watch?kind=Project"))
	}

	// A log stream: a stand-in for an agent sends one line and keeps the
	// connection open. The line must arrive while the stream is running.
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello from the app\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer agent.Close()
	defer cancel() // ends the log stream, which agent.Close waits for
	system := client.New(cp.LocalURL()).WithStaticToken(cp.Token())
	node := &api.Node{Metadata: api.ObjectMeta{Name: "n1"}, Status: api.NodeStatus{Address: strings.TrimPrefix(agent.URL, "http://")}}
	pod := &api.Pod{Metadata: api.ObjectMeta{Name: "web-1"}, Spec: api.PodSpec{NodeName: "n1", Command: []string{"./web"}}}
	if err := system.Create(ctx, "nodes", node, nil); err != nil {
		t.Fatal(err)
	}
	if err := system.UpdateStatus(ctx, "nodes", "n1", node, nil); err != nil {
		t.Fatal(err)
	}
	if err := system.Create(ctx, "pods", pod, nil); err != nil {
		t.Fatal(err)
	}
	line, err := open("/api/v1/pods/web-1/log?follow=true").ReadString('\n')
	if err != nil || line != "hello from the app\n" {
		t.Fatalf("log line = %q, %v", line, err)
	}

	// Everything above is still open, and a normal request gets through.
	project := &api.Project{Metadata: api.ObjectMeta{Name: "shop"}}
	if err := system.Create(ctx, "projects", project, nil); err != nil {
		t.Fatal(err)
	}
	open("/api/v1/projects/shop")
	for i, s := range streams {
		if err := waitForLine(s, `"name":"shop"`); err != nil {
			t.Errorf("stream %d did not deliver the new project: %v", i, err)
		}
	}
}

// waitForLine reads until a line contains want. The caller's request
// context limits the wait.
func waitForLine(r *bufio.Reader, want string) error {
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		if strings.Contains(line, want) {
			return nil
		}
	}
}

// People can bring their own certificate; it gets HTTP/2 as well, and old
// clients that only speak HTTP/1.1 keep working.
func TestOwnCertificateServesBothHTTPVersions(t *testing.T) {
	b, err := pki.LoadOrCreate(t.TempDir(), pki.Hosts())
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := writeKeyPair(t, b)
	cp, _ := startControlPlane(t, func(c *Config) { c.TLSCertFile, c.TLSKeyFile = certFile, keyFile })
	for proto, http2 := range map[string]bool{"HTTP/2.0": true, "HTTP/1.1": false} {
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: pki.PinnedConfig(pki.Fingerprint(b.Server.Certificate[0])), ForceAttemptHTTP2: http2}}
		resp, err := c.Get(cp.NetworkURL("127.0.0.1") + "/healthz")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.Proto != proto {
			t.Errorf("answered over %s, want %s", resp.Proto, proto)
		}
	}
}

// writeKeyPair saves the server certificate of b the way other tools
// (certbot, for example) hand over theirs: two PEM files.
func writeKeyPair(t *testing.T, b *pki.Bundle) (certFile, keyFile string) {
	t.Helper()
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "own.crt"), filepath.Join(dir, "own.key")
	certPEM, keyPEM, err := encodeKeyPair(&b.Server)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string][]byte{certFile: certPEM, keyFile: keyPEM} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(fmt.Errorf("write %s: %w", path, err))
		}
	}
	return certFile, keyFile
}
