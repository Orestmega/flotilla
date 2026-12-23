package e2e

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/agent"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/pki"
	"github.com/Orestmega/flotilla/pkg/server"
)

// TestAgentOverHTTPS joins an agent the way another computer would: over
// https:// with the CA fingerprint, and reads logs through the agent's own
// HTTPS API, whose certificate the control plane pins.
func TestAgentOverHTTPS(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test skipped in -short mode")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cp, err := server.New(server.Config{Listen: "127.0.0.1:0", DataDir: t.TempDir(), DisableProxy: true, IngressAddr: "off", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	if !cp.TLSEnabled() || !strings.HasPrefix(cp.CAFingerprint(), "sha256:") {
		t.Fatal("HTTPS must be on by default")
	}
	done := make(chan struct{}, 2)
	go func() { _ = cp.Run(ctx); done <- struct{}{} }()
	httpsURL := "https://" + cp.Addr()

	a, err := agent.New(agent.Config{
		Server: httpsURL, CAHash: cp.CAFingerprint(), NodeName: "remote-1", DataDir: t.TempDir(),
		CPU: 2000, Memory: 2 << 30, PortRangeStart: 34100, PortRangeEnd: 34199, ResyncInterval: time.Second,
		Token: cp.Token,
	}, log)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = a.Run(ctx); done <- struct{}{} }()
	t.Cleanup(func() {
		cancel()
		for i := 0; i < 2; i++ {
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Error("component did not shut down")
				return
			}
		}
	})

	cl := client.New(httpsURL).WithStaticToken(cp.Token()).WithTLS(pki.PinnedCA(cp.CAFingerprint()))
	eventually(t, 15*time.Second, "the agent to register over HTTPS", func() (bool, string) {
		var n api.Node
		if err := cl.Get(ctx, "nodes", "remote-1", &n); err != nil {
			return false, err.Error()
		}
		return n.IsReady() && strings.HasPrefix(n.Status.APICertSHA256, "sha256:"), string(n.Status.State)
	})

	one := 1
	d := &api.Deployment{
		Metadata: api.ObjectMeta{Name: "web"},
		Spec: api.DeploymentSpec{Replicas: &one, Template: api.PodTemplate{Spec: api.PodSpec{
			Command: []string{os.Args[0]},
			Env:     []api.EnvVar{{Name: "FLOTILLA_E2E_APP", Value: "1"}, {Name: "VERSION", Value: "v1"}},
			Ports:   []api.PortSpec{{Name: "http"}},
		}}},
	}
	if err := cl.Create(ctx, "deployments", d, nil); err != nil {
		t.Fatal(err)
	}
	var pod string
	eventually(t, 20*time.Second, "the app to run", func() (bool, string) {
		var pods api.List[api.Pod]
		_ = cl.List(ctx, "pods", client.ListOptions{LabelSelector: "app=web"}, &pods)
		for _, p := range pods.Items {
			if p.Status.Phase == api.PodRunning {
				pod = p.Metadata.Name
				return true, ""
			}
		}
		return false, "not running yet"
	})
	eventually(t, 10*time.Second, "logs through the agent's HTTPS API", func() (bool, string) {
		rc, err := cl.Logs(ctx, pod, false, -1)
		if err != nil {
			return false, err.Error()
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		return strings.Contains(string(b), "listening on"), string(b)
	})
	heard := false
	if err := cl.WorkloadLogs(ctx, "deployments", "web", false, -1, func(e api.LogEntry) error {
		heard = heard || (e.Pod == pod && e.Line != nil && strings.Contains(*e.Line, "listening on"))
		return nil
	}); err != nil || !heard {
		t.Fatalf("merged log through the agent's HTTPS API: %v, line found: %v", err, heard)
	}

	// A client with another CA's fingerprint must refuse to talk.
	other, _ := pki.LoadOrCreate(t.TempDir(), pki.Hosts())
	bad := client.New(httpsURL).WithStaticToken(cp.Token()).WithTLS(pki.PinnedCA(other.Fingerprint()))
	if err := bad.Get(ctx, "nodes", "remote-1", &api.Node{}); err == nil {
		t.Fatal("a server with another CA must be rejected")
	}
}
