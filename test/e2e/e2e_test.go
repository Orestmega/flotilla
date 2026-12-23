// Package e2e runs a complete flotilla cluster in-process (API server,
// controllers, scheduler, proxy and two agents) and deploys real processes.
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/agent"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/server"
)

// When FLOTILLA_E2E_APP is set, the test binary acts as the deployed app.
func TestMain(m *testing.M) {
	switch os.Getenv("FLOTILLA_E2E_APP") {
	case "":
		os.Exit(m.Run())
	case "exit":
		fmt.Println("job done")
		os.Exit(0)
	}
	pod, version := os.Getenv("FLOTILLA_POD_NAME"), os.Getenv("VERSION")
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"pod": pod, "version": version})
	})
	fmt.Printf("app %s %s listening on %s\n", pod, version, os.Getenv("PORT"))
	_ = http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil)
	os.Exit(1)
}

type cluster struct {
	client  *client.Client
	proxyIP string
	ingress string
}

// startCluster runs a real control plane (with authentication) and agents
// that authenticate with the cluster token.
func startCluster(t *testing.T, ctx context.Context, agents int) *cluster {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if testing.Verbose() {
		log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	cp, err := server.New(server.Config{
		Listen:             "127.0.0.1:0",
		DataDir:            t.TempDir(),
		ProxyBind:          "127.0.0.1",
		NodeGracePeriod:    15 * time.Second,
		PodEvictionTimeout: 15 * time.Second,
		IngressAddr:        "127.0.0.1:0",
		Log:                log,
	})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{}, 1+agents)
	run := func(fn func(context.Context)) {
		go func() { fn(ctx); done <- struct{}{} }()
	}
	run(func(ctx context.Context) { _ = cp.Run(ctx) })

	for i := 1; i <= agents; i++ {
		a, err := agent.New(agent.Config{
			Server:         cp.LocalURL(),
			NodeName:       fmt.Sprintf("node-%d", i),
			DataDir:        t.TempDir(),
			CPU:            4000,
			Memory:         4 << 30,
			PortRangeStart: 33000 + i*100,
			PortRangeEnd:   33099 + i*100,
			ResyncInterval: time.Second,
			Token:          cp.Token,
		}, log.With("node", i))
		if err != nil {
			t.Fatal(err)
		}
		run(func(ctx context.Context) { _ = a.Run(ctx) })
	}

	t.Cleanup(func() {
		// wait for agents to stop their processes before removing temp dirs
		for i := 0; i < 1+agents; i++ {
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Error("component did not shut down")
				return
			}
		}
	})
	return &cluster{client: client.New(cp.LocalURL()).WithStaticToken(cp.Token()), proxyIP: "127.0.0.1", ingress: cp.IngressAddr()}
}
func eventually(t *testing.T, timeout time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last := ""
	for time.Now().Before(deadline) {
		ok, state := cond()
		if ok {
			return
		}
		last = state
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s (last state: %s)", what, last)
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestClusterEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test skipped in -short mode")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCluster(t, ctx, 2)
	cl := c.client

	eventually(t, 15*time.Second, "two ready nodes", func() (bool, string) {
		var nodes api.List[api.Node]
		if err := cl.List(ctx, "nodes", client.ListOptions{}, &nodes); err != nil {
			return false, err.Error()
		}
		ready := 0
		for _, n := range nodes.Items {
			if n.IsReady() {
				ready++
			}
		}
		return ready == 2, fmt.Sprintf("%d ready", ready)
	})

	replicas := 3
	svcPort := freePort(t)
	d := &api.Deployment{
		Metadata: api.ObjectMeta{Name: "app"},
		Spec: api.DeploymentSpec{
			Replicas: &replicas,
			Template: api.PodTemplate{Spec: api.PodSpec{
				Command: []string{os.Args[0]},
				Env:     []api.EnvVar{{Name: "FLOTILLA_E2E_APP", Value: "1"}, {Name: "VERSION", Value: "v1"}},
				Ports:   []api.PortSpec{{Name: "http"}},
				ReadinessProbe: &api.Probe{
					HTTPGet: &api.HTTPGetAction{Path: "/", Port: "http"}, PeriodSeconds: 1,
				},
				Resources: api.ResourceRequirements{Requests: api.ResourceList{CPU: 100, Memory: 16 << 20}},
			}},
			Strategy: api.DeploymentStrategy{RollingUpdate: &api.RollingUpdate{MaxSurge: "1", MaxUnavailable: "0"}},
		},
	}
	if err := cl.Create(ctx, "deployments", d, nil); err != nil {
		t.Fatal(err)
	}
	svc := &api.Service{
		Metadata: api.ObjectMeta{Name: "app"},
		Spec:     api.ServiceSpec{Selector: map[string]string{"app": "app"}, Ports: []api.ServicePort{{Name: "http", Port: svcPort}}},
	}
	if err := cl.Create(ctx, "services", svc, nil); err != nil {
		t.Fatal(err)
	}

	waitRollout := func(revision int64) {
		t.Helper()
		eventually(t, 60*time.Second, fmt.Sprintf("rollout of revision %d", revision), func() (bool, string) {
			var got api.Deployment
			if err := cl.Get(ctx, "deployments", "app", &got); err != nil {
				return false, err.Error()
			}
			return got.RolloutComplete() && got.Status.Revision == revision, fmt.Sprintf("%+v", got.Status)
		})
	}
	waitRollout(1)

	// Pods are spread across both nodes.
	var pods api.List[api.Pod]
	_ = cl.List(ctx, "pods", client.ListOptions{LabelSelector: "app=app"}, &pods)
	nodes := map[string]bool{}
	for _, p := range pods.Items {
		nodes[p.Spec.NodeName] = true
	}
	if len(nodes) != 2 {
		t.Errorf("pods not spread across nodes: %v", nodes)
	}

	// The service load-balances across pods.
	httpc := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	query := func() (map[string]string, error) {
		resp, err := httpc.Get(fmt.Sprintf("http://%s:%d/", c.proxyIP, svcPort))
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		var body map[string]string
		return body, json.NewDecoder(resp.Body).Decode(&body)
	}
	eventually(t, 20*time.Second, "service to reach every pod", func() (bool, string) {
		seen := map[string]bool{}
		for i := 0; i < 12; i++ {
			body, err := query()
			if err != nil {
				return false, err.Error()
			}
			seen[body["pod"]] = true
		}
		return len(seen) == replicas, fmt.Sprintf("reached %v", seen)
	})

	// Logs are served through the API server from the agent.
	rc, err := cl.Logs(ctx, pods.Items[0].Metadata.Name, false, -1)
	if err != nil {
		t.Fatal(err)
	}
	logs, _ := io.ReadAll(rc)
	rc.Close()
	if !strings.Contains(string(logs), "listening on") {
		t.Errorf("unexpected logs: %q", logs)
	}
	// The merged log goes along with everything that happens from here on.
	merged := followApp(t, ctx, cl, "app")

	// Rolling update to v2 keeps the service available.
	var cur api.Deployment
	_ = cl.Get(ctx, "deployments", "app", &cur)
	cur.Spec.Template.Spec.Env[1].Value = "v2"
	if err := cl.Update(ctx, "deployments", "app", &cur, nil); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	failures := make(chan error, 100)
	go func() {
		for {
			select {
			case <-stop:
				close(failures)
				return
			default:
			}
			if _, err := query(); err != nil {
				failures <- err
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	waitRollout(2)
	close(stop)
	n := 0
	for err := range failures {
		n++
		t.Logf("request failed during rollout: %v", err)
	}
	if n > 0 {
		t.Errorf("%d requests failed during the rolling update", n)
	}
	eventually(t, 20*time.Second, "service to serve only v2", func() (bool, string) {
		for i := 0; i < 6; i++ {
			body, err := query()
			if err != nil || body["version"] != "v2" {
				return false, fmt.Sprintf("%v %v", body, err)
			}
		}
		return true, ""
	})

	// The ingress gateway routes /app/* to the service, stripping the prefix.
	ing := &api.Ingress{Metadata: api.ObjectMeta{Name: "web"}, Spec: api.IngressSpec{Rules: []api.IngressRule{
		{Paths: []api.IngressPath{{Path: "/app", Service: "app", StripPrefix: true}}}}}}
	if err := cl.Create(ctx, "ingresses", ing, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, 15*time.Second, "ingress route", func() (bool, string) {
		resp, err := httpc.Get("http://" + c.ingress + "/app/")
		if err != nil {
			return false, err.Error()
		}
		defer resp.Body.Close()
		var body map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode == 200 && body["version"] == "v2", fmt.Sprintf("%d %v", resp.StatusCode, body)
	})

	// Agents report resource usage.
	eventually(t, 20*time.Second, "metrics", func() (bool, string) {
		var m struct {
			Pods map[string]api.Usage `json:"pods"`
		}
		if err := cl.Do(ctx, "GET", "/api/v1/metrics", nil, &m); err != nil {
			return false, err.Error()
		}
		return len(m.Pods) >= replicas, fmt.Sprintf("%d pods with metrics", len(m.Pods))
	})

	// A job runs a process to completion.
	job := &api.Job{Metadata: api.ObjectMeta{Name: "once"}, Spec: api.JobSpec{Template: api.PodTemplate{Spec: api.PodSpec{
		Command: []string{os.Args[0]}, Env: []api.EnvVar{{Name: "FLOTILLA_E2E_APP", Value: "exit"}}}}}}
	if err := cl.Create(ctx, "jobs", job, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, 30*time.Second, "job completion", func() (bool, string) {
		var j api.Job
		_ = cl.Get(ctx, "jobs", "once", &j)
		return j.Status.Phase == api.JobComplete, fmt.Sprintf("%+v", j.Status)
	})

	// A deleted pod is replaced.
	_ = cl.List(ctx, "pods", client.ListOptions{LabelSelector: "app=app"}, &pods)
	victim := pods.Items[0].Metadata.Name
	if err := cl.Delete(ctx, "pods", victim, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, 30*time.Second, "pod replacement", func() (bool, string) {
		var list api.List[api.Pod]
		_ = cl.List(ctx, "pods", client.ListOptions{LabelSelector: "app=app"}, &list)
		ready := 0
		for _, p := range list.Items {
			if p.Metadata.Name == victim {
				return false, "victim still present"
			}
			if p.IsReady() {
				ready++
			}
		}
		return ready == replicas, fmt.Sprintf("%d ready", ready)
	})
	eventually(t, 15*time.Second, "the merged log to have it all", func() (bool, string) {
		_ = cl.List(ctx, "pods", client.ListOptions{LabelSelector: "app=app"}, &pods)
		return merged.complete(ctx, cl, pods.Items, victim)
	})
}
