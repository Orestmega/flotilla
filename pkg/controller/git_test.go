package controller_test

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// silentServer accepts connections and never says a word.
func silentServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			time.AfterFunc(20*time.Second, func() { _ = c.Close() }) // so that a failing test ends
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().String()
}

// Git starts a child for the connection. The timeout ended only git itself,
// and then waited for the child for as long as the server kept it waiting.
func TestSilentGitServerTimesOut(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	addr := silentServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	start := time.Now()
	_, err := controller.LsRemote(ctx, "http://me:s3cret@"+addr+"/app.git", "main")
	if took := time.Since(start); took > 12*time.Second {
		t.Errorf("a timeout of two seconds took %s", took)
	}
	if err == nil || !strings.Contains(err.Error(), "timed out") || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v, want that it timed out", err)
	}
}

// Apps from a Git server that does not answer used to hold up the updates of
// all other apps.
func TestSlowGitServerHoldsUpNobodyElse(t *testing.T) {
	h := newHarness(t, "n1")
	const commit = "1111111111111111111111111111111111111111"
	asked := make(chan string, 100)
	gc := &controller.GitController{Store: h.s, Recorder: events.NewRecorder(50), Log: quiet,
		Resolve: func(ctx context.Context, url, _ string) (string, error) {
			asked <- url
			if strings.Contains(url, "slow") {
				<-ctx.Done()
				return "", ctx.Err()
			}
			return commit, nil
		}}
	add := func(name, url string) {
		h.createDeployment(name, 1, func(d *api.Deployment) {
			d.Spec.Template.Spec.Source = &api.SourceSpec{Git: &api.GitSource{URL: url}}
		})
	}
	for _, name := range []string{"a", "b", "c"} {
		add(name, "https://slow.example/"+name+".git")
	}
	add("site", "https://fast.example/site.git")
	add("ssh", "git@fast.example:me/ssh.git")

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		gc.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the controller did not stop")
		}
		slow := 0
		for range len(asked) {
			if strings.Contains(<-asked, "slow") {
				slow++
			}
		}
		if slow != 1 {
			t.Errorf("the slow server was asked %d times at once, want one after the other", slow)
		}
	}()
	pinned := func(name string) bool {
		d, err := store.Get[api.Deployment](h.s, name)
		return err == nil && d.Spec.Template.Spec.Source.Git.Commit == commit
	}
	for range 100 {
		if pinned("site") && pinned("ssh") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("after five seconds: site has its commit: %v, ssh: %v", pinned("site"), pinned("ssh"))
}

// gitApp creates an app from a repository whose newest commit is *commit, or
// cannot be found if that is empty.
func gitApp(h *harness, commit *string) *controller.GitController {
	h.t.Helper()
	h.createDeployment("site", 1, func(d *api.Deployment) {
		d.Metadata.Annotations = map[string]string{api.AnnotationChangeCause: "my first app"}
		d.Spec.Template.Spec.Source = &api.SourceSpec{Git: &api.GitSource{URL: "https://example.com/site.git"}}
	})
	return &controller.GitController{Store: h.s, Recorder: h.rec, Log: quiet,
		Resolve: func(context.Context, string, string) (string, error) {
			if *commit == "" {
				return "", errors.New("no such repository")
			}
			return *commit, nil
		}}
}

func (h *harness) commitOf(rs *api.ReplicaSet) string { return rs.Spec.Template.Spec.Source.Git.Commit }

// A new app was started at once, from the branch, and replaced a moment later
// by a second version with the commit: the code was built twice.
func TestGitAppIsStartedOnce(t *testing.T) {
	h := newHarness(t, "n1")
	commit := "1111111111111111111111111111111111111111"
	gc := gitApp(h, &commit)
	for range 3 {
		h.step()
	}
	if rss := h.replicaSets("site"); len(rss) != 0 {
		t.Fatalf("started before its commit is known: %+v", rss[0].Spec.Template.Spec.Source.Git)
	}
	gc.ReconcileAll(t.Context())
	d := h.converge("site", nil)
	rss := h.replicaSets("site")
	if len(rss) != 1 || d.Status.Revision != 1 || h.commitOf(rss[0]) != commit {
		t.Fatalf("%d versions, the newest is %d with commit %q", len(rss), d.Status.Revision, h.commitOf(rss[0]))
	}
	if note := rss[0].Metadata.Annotations[api.AnnotationChangeCause]; note != "my first app" {
		t.Errorf("the note of the version is now %q", note)
	}

	// "flotilla apply" with a file that names no commit changes nothing either.
	h.updateDeployment("site", func(d *api.Deployment) { d.Spec.Template.Spec.Source.Git.Commit = "" })
	h.step()
	gc.ReconcileAll(t.Context())
	d = h.converge("site", nil)
	if n := len(h.replicaSets("site")); n != 1 || d.Status.Revision != 1 {
		t.Errorf("applying the same file again made %d versions, the newest is %d", n, d.Status.Revision)
	}
}

// The computers of an app may reach a Git server that the control plane does
// not, so the app is started all the same. Its status says what is wrong.
func TestGitAppWithoutItsCommit(t *testing.T) {
	h := newHarness(t, "n1")
	commit := ""
	gc := gitApp(h, &commit)
	h.step()
	for range 3 {
		gc.ReconcileAll(t.Context())
	}
	d := h.converge("site", nil)
	if e := d.Status.GitError; e == nil || e.Message != "no such repository" {
		t.Errorf("git error = %+v", e)
	}
	if rss := h.replicaSets("site"); len(rss) != 1 || h.commitOf(rss[0]) != "" {
		t.Errorf("versions: %+v", rss)
	}
	reported := func() (n int) {
		for _, ev := range h.rec.List(api.KindDeployment, "site") {
			if ev.Reason == "GitError" {
				n += ev.Count
			}
		}
		return n
	}
	if n := reported(); n != 1 {
		t.Errorf("the problem was reported %d times", n)
	}

	// After a change of the address it is worth waiting again.
	commit = "1111111111111111111111111111111111111111"
	h.updateDeployment("site", func(d *api.Deployment) { d.Spec.Template.Spec.Source.Git.URL = "https://example.com/new.git" })
	h.step()
	if n := len(h.replicaSets("site")); n != 1 {
		t.Errorf("%d versions before the new commit is known", n)
	}
	gc.ReconcileAll(t.Context())
	d = h.converge("site", nil)
	if d.Status.GitError != nil || d.Status.Revision != 2 || reported() != 1 {
		t.Errorf("status %+v, error %+v", d.Status, d.Status.GitError)
	}

	// A look for updates that fails later leaves the app alone.
	commit = ""
	if _, err := gc.Pull(t.Context(), "site", "manual"); err == nil {
		t.Error("no error")
	}
	if d = h.converge("site", nil); d.Status.GitError == nil || d.Status.Revision != 2 || reported() != 2 {
		t.Errorf("status %+v, error %+v", d.Status, d.Status.GitError)
	}
}
