package controller_test

import (
	"context"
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
