package apiserver_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/apiserver"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/pki"
	"github.com/Orestmega/flotilla/pkg/store"
)

const agentToken = "agent-token"

// fakeAgent serves logs the way a real agent does: they only grow, one that
// does not exist yet is a 404, and following never ends by itself.
type fakeAgent struct {
	*httptest.Server
	fingerprint string // of the certificate, if it serves HTTPS
	chunk       int    // bytes per write (0 = everything at once)

	mu     sync.Mutex
	logs   map[string][]byte
	grown  chan struct{} // closed and replaced when a log grows
	active atomic.Int32  // requests being served
}

func newFakeAgent(t *testing.T, https bool) *fakeAgent {
	a := &fakeAgent{logs: map[string][]byte{}, grown: make(chan struct{})}
	a.Server = httptest.NewUnstartedServer(http.HandlerFunc(a.serveLog))
	if https {
		a.StartTLS()
		a.fingerprint = pki.Fingerprint(a.Certificate().Raw)
	} else {
		a.Start()
	}
	t.Cleanup(a.Close)
	return a
}

func (a *fakeAgent) write(pod, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logs[pod] = append(a.logs[pod], text...)
	close(a.grown)
	a.grown = make(chan struct{})
}

// state returns the log of a pod from offset on and a channel that is closed
// when there is more.
func (a *fakeAgent) state(pod string, offset int) (data []byte, exists bool, grown <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	log, ok := a.logs[pod]
	return slices.Clone(log[min(offset, len(log)):]), ok, a.grown
}

func (a *fakeAgent) serveLog(w http.ResponseWriter, r *http.Request) {
	a.active.Add(1)
	defer a.active.Add(-1)
	if r.Header.Get("Authorization") != "Bearer "+agentToken {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	pod := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/pods/"), "/log")
	all, exists, _ := a.state(pod, 0)
	if !exists {
		http.Error(w, "no logs for pod "+pod, http.StatusNotFound)
		return
	}
	offset := 0
	if n, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil {
		lines := bytes.SplitAfter(all, []byte("\n"))
		if len(lines[len(lines)-1]) == 0 {
			lines = lines[:len(lines)-1]
		}
		for _, l := range lines[:max(len(lines)-n, 0)] {
			offset += len(l)
		}
	}
	if r.URL.Query().Get("follow") == "true" {
		w.(http.Flusher).Flush() // like the real one: the answer does not wait for the first line
	}
	for {
		data, _, grown := a.state(pod, offset)
		offset += len(data)
		for len(data) > 0 {
			n := len(data)
			if a.chunk > 0 {
				n = min(n, a.chunk)
			}
			if _, err := w.Write(data[:n]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			data = data[n:]
		}
		if r.URL.Query().Get("follow") != "true" {
			return
		}
		select {
		case <-grown:
		case <-r.Context().Done():
			return
		}
	}
}

// logCluster is an API server whose pods are only objects in the store.
type logCluster struct {
	t      *testing.T
	store  *store.BoltStore
	server *httptest.Server
	client *client.Client
	pods   int
}

func newLogCluster(t *testing.T, access func(*http.Request) apiserver.Checker) *logCluster {
	t.Helper()
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(apiserver.New(s, events.NewRecorder(100), slog.New(slog.NewTextHandler(io.Discard, nil)), apiserver.Options{
		AgentToken: func() string { return agentToken },
		Access:     access,
	}))
	t.Cleanup(func() {
		srv.Close()
		_ = s.Close()
	})
	return &logCluster{t: t, store: s, server: srv, client: client.New(srv.URL)}
}

func (c *logCluster) create(obj api.Object) {
	c.t.Helper()
	if err := c.store.Create(obj); err != nil {
		c.t.Fatal(err)
	}
}

// node registers a computer that runs agent.
func (c *logCluster) node(name string, a *fakeAgent) {
	c.t.Helper()
	c.create(&api.Node{Metadata: api.ObjectMeta{Name: name}, Status: api.NodeStatus{
		State: api.NodeReady, Address: a.Listener.Addr().String(), APICertSHA256: a.fingerprint,
	}})
}

// app creates a deployment and returns the owner reference of its pods.
func (c *logCluster) app(name, project string) api.OwnerReference {
	c.t.Helper()
	d := deployment(name, 1)
	d.Metadata.Labels[api.LabelProject] = project
	c.create(d)
	rs := &api.ReplicaSet{Metadata: api.ObjectMeta{Name: name + "-7d9f", OwnerReferences: []api.OwnerReference{
		{Kind: api.KindDeployment, Name: name, UID: d.Metadata.UID},
	}}}
	c.create(rs)
	return api.OwnerReference{Kind: api.KindReplicaSet, Name: rs.Metadata.Name, UID: rs.Metadata.UID}
}

// pod creates a running pod. The names sort in the order of creation.
func (c *logCluster) pod(name string, owner api.OwnerReference, node string) {
	c.t.Helper()
	c.pods++
	c.create(&api.Pod{
		Metadata: api.ObjectMeta{Name: name, OwnerReferences: []api.OwnerReference{owner},
			CreationTimestamp: time.Date(2026, 1, 1, 0, 0, c.pods, 0, time.UTC)},
		Spec:   api.PodSpec{NodeName: node},
		Status: api.PodStatus{Phase: api.PodRunning},
	})
}

func (c *logCluster) finish(pod string, phase api.PodPhase) {
	c.t.Helper()
	if _, err := store.Mutate[api.Pod](c.store, pod, func(p *api.Pod) error { p.Status.Phase = phase; return nil }); err != nil {
		c.t.Fatal(err)
	}
}

// text reads the plain text form of a stream that ends by itself.
func (c *logCluster) text(path string) string {
	c.t.Helper()
	resp, err := http.Get(c.server.URL + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		c.t.Fatalf("GET %s: %s %v %s", path, resp.Status, err, b)
	}
	return string(b)
}

// followed is a followed stream that is read in the background.
type followed struct {
	t       *testing.T
	entries chan string
	stop    context.CancelFunc
	done    chan error
}

func (c *logCluster) follow(resource, name string, tail int) *followed {
	ctx, cancel := context.WithCancel(context.Background())
	f := &followed{t: c.t, entries: make(chan string, 10000), stop: cancel, done: make(chan error, 1)}
	go func() {
		err := c.client.WorkloadLogs(ctx, resource, name, true, tail, func(e api.LogEntry) error {
			f.entries <- show(e)
			return nil
		})
		close(f.entries)
		f.done <- err
	}()
	c.t.Cleanup(cancel)
	return f
}

// show formats an entry for comparisons: "pod: line", "pod event (message)",
// or just "event" if it is not about an instance.
func show(e api.LogEntry) string {
	if e.Line != nil {
		return e.Pod + ": " + *e.Line
	}
	return strings.TrimSpace(strings.TrimSuffix(fmt.Sprintf("%s %s (%s)", e.Pod, e.Event, e.Message), " ()"))
}

// expect waits for exactly these entries, in this order.
func (f *followed) expect(want ...string) {
	f.t.Helper()
	for i, w := range want {
		select {
		case got, ok := <-f.entries:
			if !ok {
				f.t.Fatalf("the stream ended, still waiting for %q", w)
			}
			if got != w {
				f.t.Fatalf("entry %d is %q, want %q", i, got, w)
			}
		case <-time.After(10 * time.Second):
			f.t.Fatalf("timed out waiting for %q", w)
		}
	}
}

// expectAll waits for exactly these entries, in any order.
func (f *followed) expectAll(want ...string) {
	f.t.Helper()
	var got []string
	for range want {
		select {
		case e, ok := <-f.entries:
			if !ok {
				f.t.Fatalf("the stream ended after %q", got)
			}
			got = append(got, e)
		case <-time.After(10 * time.Second):
			f.t.Fatalf("timed out after %q", got)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.t.Fatalf("got %q, want %q", got, want)
	}
}

// silent checks that nothing arrives for a moment.
func (f *followed) silent(d time.Duration) {
	f.t.Helper()
	select {
	case got, ok := <-f.entries:
		if ok {
			f.t.Fatalf("unexpected entry %q", got)
		}
		f.t.Fatal("the stream ended")
	case <-time.After(d):
	}
}

// ended waits for the announced end of the stream.
func (f *followed) ended() {
	f.t.Helper()
	f.expect("end")
	select {
	case e, ok := <-f.entries:
		if ok {
			f.t.Fatalf("unexpected entry %q", e)
		}
		if err := <-f.done; err != nil {
			f.t.Fatalf("the stream must end cleanly, got %v", err)
		}
	case <-time.After(10 * time.Second):
		f.t.Fatal("the stream did not end")
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting until %s", what)
}

func TestWorkloadLogMergesInstances(t *testing.T) {
	c := newLogCluster(t, nil)
	plain, secure := newFakeAgent(t, false), newFakeAgent(t, true)
	c.node("n1", plain)
	c.node("n2", secure) // reached over HTTPS with a pinned certificate
	web, other := c.app("web", ""), c.app("other", "")
	c.pod("web-a", web, "n1")
	c.pod("web-b", web, "n2")
	c.pod("other-x", other, "n1")

	plain.write("other-x", "not for you\n")
	// Windows line breaks, an empty line, and a last line without a break.
	plain.write("web-a", "10:00:01 one\r\n\r\n10:00:03 three\nno end yet")
	// The colours of the second one must not hide its time.
	secure.write("web-b", "10:00:00 zero\n\x1b[2m10:00:02\x1b[0m two\n"+strings.Repeat("x", 200_000)+"\n")

	want := "web-b | 10:00:00 zero\n" +
		"web-a | 10:00:01 one\n" +
		"web-a | \n" +
		"web-b | \x1b[2m10:00:02\x1b[0m two\n" +
		"web-b | " + strings.Repeat("x", 200_000) + "\n" +
		"web-a | 10:00:03 three\n" +
		"web-a | no end yet\n"
	if got := c.text("/api/v1/deployments/web/log"); got != want {
		t.Errorf("merged log:\n%.600s\nwant:\n%.600s", got, want)
	}
	// tail counts the lines of every instance.
	if got, want := c.text("/api/v1/deployments/web/log?tail=1"), "web-a | no end yet\nweb-b | "+strings.Repeat("x", 200_000)+"\n"; got != want {
		t.Errorf("tail=1:\n%.300s\nwant:\n%.300s", got, want)
	}

	var got []string
	err := c.client.WorkloadLogs(context.Background(), "deployments", "web", false, 2, func(e api.LogEntry) error {
		if s := show(e); len(s) < 1000 {
			got = append(got, s)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if last := got[len(got)-1]; last != "end" {
		t.Errorf("a complete log must say so at the end, but the last entry is %q", last)
	}
	slices.Sort(got)
	if want := []string{"end", "web-a end", "web-a start", "web-a: 10:00:03 three", "web-a: no end yet",
		"web-b end", "web-b start", "web-b: \x1b[2m10:00:02\x1b[0m two"}; !slices.Equal(got, want) {
		t.Errorf("as JSON: %q\nwant %q", got, want)
	}
}

func TestWorkloadLogReportsUnreachableNodes(t *testing.T) {
	c := newLogCluster(t, nil)
	a, gone := newFakeAgent(t, false), newFakeAgent(t, false)
	c.node("n1", a)
	c.node("n2", gone)
	gone.Close()
	web := c.app("web", "")
	c.pod("web-a", web, "n1")
	c.pod("web-b", web, "n2")
	a.write("web-a", "hello\n")

	got := c.text("/api/v1/deployments/web/log")
	if !strings.Contains(got, "web-a | hello\n") || !strings.Contains(got, "web-b | [flotilla] cannot read the log: node n2 is not reachable") {
		t.Errorf("one computer that is off must not hide the others:\n%s", got)
	}
}

func TestWorkloadLogNeverTearsLines(t *testing.T) {
	c := newLogCluster(t, nil)
	web := c.app("web", "")
	pods := []string{"web-a", "web-b", "web-c"}
	agents := map[string]*fakeAgent{}
	for i, pod := range pods {
		a := newFakeAgent(t, false)
		a.chunk = 7 // splits lines and the two bytes of Ukrainian letters
		node := fmt.Sprintf("n%d", i)
		c.node(node, a)
		c.pod(pod, web, node)
		a.write(pod, "")
		agents[pod] = a
	}
	f := c.follow("deployments", "web", -1)
	const lines = 300
	for _, pod := range pods {
		go func() {
			for i := range lines {
				agents[pod].write(pod, fmt.Sprintf("рядок %d із %s\n", i, pod))
			}
		}()
	}
	next := map[string]int{}
	for total := 0; total < lines*len(pods); {
		select {
		case got := <-f.entries:
			pod, text, isLine := strings.Cut(got, ": ")
			if !isLine {
				continue // start
			}
			if want := fmt.Sprintf("рядок %d із %s", next[pod], pod); text != want {
				t.Fatalf("line %q of %s, want %q", text, pod, want)
			}
			next[pod]++
			total++
		case <-time.After(10 * time.Second):
			t.Fatalf("lines are missing: %v", next)
		}
	}
}

func TestWorkloadLogFollowsNewInstances(t *testing.T) {
	c := newLogCluster(t, nil)
	a := newFakeAgent(t, false)
	c.node("n1", a)
	web := c.app("web", "")
	c.pod("web-a", web, "n1")
	a.write("web-a", "old\nlast\n")

	f := c.follow("deployments", "web", 1)
	f.expect("web-a start", "web-a: last")
	a.write("web-a", "live\n")
	f.expect("web-a: live")

	// A new instance has no computer at first, then no log, then more lines
	// than the tail that was asked for. All of them are new to the reader.
	c.pod("web-b", web, "")
	f.silent(200 * time.Millisecond)
	if _, err := store.Mutate[api.Pod](c.store, "web-b", func(p *api.Pod) error { p.Spec.NodeName = "n1"; return nil }); err != nil {
		t.Fatal(err)
	}
	f.silent(200 * time.Millisecond)
	a.write("web-b", "b1\nb2\nb3\n")
	f.expect("web-b start", "web-b: b1", "web-b: b2", "web-b: b3")

	// Its last words arrive although it is already reported as finished.
	c.finish("web-b", api.PodFailed)
	a.write("web-b", "fatal: out of coffee")
	f.expect("web-b: fatal: out of coffee", "web-b end (Failed)")

	// The other one goes on until it is deleted. Then the app may still get
	// new instances, so the stream stays open, until the app is gone too.
	a.write("web-a", "still here\n")
	f.expect("web-a: still here")
	if err := c.store.Delete(api.KindPod, "web-a"); err != nil {
		t.Fatal(err)
	}
	f.expect("web-a end (Deleted)")
	f.silent(200 * time.Millisecond)
	if err := c.store.Delete(api.KindDeployment, "web"); err != nil {
		t.Fatal(err)
	}
	f.ended()
}

func TestWorkloadLogOfJobEnds(t *testing.T) {
	c := newLogCluster(t, nil)
	a := newFakeAgent(t, false)
	c.node("n1", a)
	job := &api.Job{Metadata: api.ObjectMeta{Name: "backup"}, Status: api.JobStatus{Phase: api.JobRunning}}
	c.create(job)
	owner := api.OwnerReference{Kind: api.KindJob, Name: "backup", UID: job.Metadata.UID}
	c.pod("backup-1", owner, "n1")
	c.finish("backup-1", api.PodFailed)
	c.pod("backup-2", owner, "n1")
	a.write("backup-1", "no space left\n")
	a.write("backup-2", "copying\n")

	f := c.follow("jobs", "backup", -1)
	f.expectAll("backup-1 start", "backup-1: no space left", "backup-1 end (Failed)", "backup-2 start", "backup-2: copying")
	a.write("backup-2", "done\n")
	f.expect("backup-2: done")
	c.finish("backup-2", api.PodSucceeded)
	if _, err := store.Mutate[api.Job](c.store, "backup", func(j *api.Job) error { j.Status.Phase = api.JobComplete; return nil }); err != nil {
		t.Fatal(err)
	}
	f.expect("backup-2 end (Succeeded)")
	f.ended()
}

func TestWorkloadLogOfDaemonSet(t *testing.T) {
	c := newLogCluster(t, nil)
	a := newFakeAgent(t, false)
	c.node("n1", a)
	ds := &api.DaemonSet{Metadata: api.ObjectMeta{Name: "exporter"}}
	c.create(ds)
	c.pod("exporter-1", api.OwnerReference{Kind: api.KindDaemonSet, Name: "exporter", UID: ds.Metadata.UID}, "n1")
	a.write("exporter-1", "ready\n")
	if got := c.text("/api/v1/daemonsets/exporter/log"); got != "exporter-1 | ready\n" {
		t.Errorf("got %q", got)
	}
}

func TestWorkloadLogSurvivesLostAgentConnection(t *testing.T) {
	c := newLogCluster(t, nil)
	a := newFakeAgent(t, false)
	c.node("n1", a)
	web := c.app("web", "")
	c.pod("web-a", web, "n1")
	a.write("web-a", "one\ntwo\nthree\nfour\n")
	f := c.follow("deployments", "web", 3)
	f.expect("web-a start", "web-a: two", "web-a: three", "web-a: four")
	a.write("web-a", "five\nsi") // the connection breaks in the middle of a line
	f.expect("web-a: five")
	time.Sleep(50 * time.Millisecond)
	a.CloseClientConnections()
	a.write("web-a", "x\nseven\n")
	f.expect("web-a: six", "web-a: seven") // nothing twice, nothing missing, nothing torn
	a.write("web-a", "eight\n")
	f.expect("web-a: eight")
}

// An app that has not printed anything yet must not look like a server that
// does not answer.
func TestPodLogAnswersBeforeTheFirstLine(t *testing.T) {
	c := newLogCluster(t, nil)
	a := newFakeAgent(t, false)
	c.node("n1", a)
	c.pod("web-a", c.app("web", ""), "n1")
	a.write("web-a", "")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.server.URL+"/api/v1/pods/web-a/log?follow=true", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("no answer while the log is empty: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("got %s", resp.Status)
	}
}

func TestWorkloadLogPermissions(t *testing.T) {
	c := newLogCluster(t, func(r *http.Request) apiserver.Checker {
		return onlyRule(r.Header.Get("Authorization"))
	})
	a := newFakeAgent(t, false)
	c.node("n1", a)
	web := c.app("web", "shop")
	c.pod("web-a", web, "n1")
	a.write("web-a", "secret order\n")

	for _, tc := range []struct {
		allowed string // verb, resource and project
		path    string
		code    int
	}{
		{"get pods/log shop", "/api/v1/deployments/web/log", http.StatusOK},
		{"get pods/log bank", "/api/v1/deployments/web/log", http.StatusForbidden},
		{"get deployments shop", "/api/v1/deployments/web/log", http.StatusForbidden},
		{"list pods shop", "/api/v1/deployments/web/log?follow=true&format=json", http.StatusForbidden},
		{"get pods/log shop", "/api/v1/deployments/nope/log", http.StatusNotFound},
		{"get pods/log shop", "/api/v1/jobs/web/log", http.StatusNotFound},
		{"get pods/log shop", "/api/v1/deployments/web/log?tail=many", http.StatusBadRequest},
		{"get pods/log shop", "/api/v1/deployments/web/log?format=xml", http.StatusBadRequest},
	} {
		req, _ := http.NewRequest(http.MethodGet, c.server.URL+tc.path, nil)
		req.Header.Set("Authorization", tc.allowed)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.code {
			t.Errorf("with %q, %s answered %d, want %d", tc.allowed, tc.path, resp.StatusCode, tc.code)
		}
		if leaked := bytes.Contains(body, []byte("secret order")); leaked != (tc.code == http.StatusOK) {
			t.Errorf("with %q, %s answered %q", tc.allowed, tc.path, body)
		}
	}
}

// onlyRule allows one "verb resource project".
type onlyRule string

func (o onlyRule) Allowed(verb, resource, project string) bool {
	return string(o) == verb+" "+resource+" "+project
}
func (o onlyRule) AllowedSomewhere(verb, resource string) bool {
	return strings.HasPrefix(string(o), verb+" "+resource+" ")
}
func (o onlyRule) Covers([]api.PolicyRule, string) bool { return false }

func TestWorkloadLogStopsWithTheClient(t *testing.T) {
	c := newLogCluster(t, nil)
	a := newFakeAgent(t, true)
	c.node("n1", a)
	web := c.app("web", "")
	for _, pod := range []string{"web-a", "web-b", "web-c"} {
		c.pod(pod, web, "n1")
		a.write(pod, "hi\n")
	}
	c.pod("web-d", web, "n1") // has no log yet, so its reader is waiting to try again
	before := runtime.NumGoroutine()

	// One client that reads, and one that stopped reading although the
	// instances print far more than fits into the buffers in between.
	f := c.follow("deployments", "web", -1)
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.server.URL+"/api/v1/deployments/web/log?follow=true", nil)
	stuck, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stuck.Body.Close()
	if line, err := bufio.NewReader(stuck.Body).ReadString('\n'); err != nil || !strings.HasSuffix(line, "| hi\n") {
		t.Fatalf("first line %q %v", line, err)
	}
	waitUntil(t, "both clients follow all instances", func() bool { return a.active.Load() == 6 })
	flood := strings.Repeat(strings.Repeat("x", 999)+"\n", 16_000)
	a.write("web-a", flood)
	waitUntil(t, "the reading client got everything", func() bool { return len(f.entries) >= 1000 })
	go func() { // keeps reading, so that only the other one is stuck
		for range f.entries {
		}
	}()

	disconnect()
	waitUntil(t, "the streams of the stuck client are closed", func() bool { return a.active.Load() == 3 })
	f.stop()
	if err := <-f.done; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled stream returned %v", err)
	}
	waitUntil(t, "all streams are closed", func() bool { return a.active.Load() == 0 })
	http.DefaultClient.CloseIdleConnections()
	a.CloseClientConnections() // idle ones that the server keeps for the next request
	waitUntil(t, "no goroutine is left behind", func() bool { return runtime.NumGoroutine() <= before })
}
