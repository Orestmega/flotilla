package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/client"
)

// open starts reading a stream and returns a channel that is closed when the
// server ends it.
func (p *people) open(path string, credentials func(*http.Request)) <-chan struct{} {
	p.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	p.t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+path, nil)
	p.must(err)
	credentials(req)
	started, ended := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(ended)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			started <- err
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			started <- fmt.Errorf("%s: %s", path, resp.Status)
			return
		}
		started <- nil
		_, _ = io.Copy(io.Discard, resp.Body)
	}()
	p.must(<-started)
	return ended
}

func bearer(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

// Taking somebody's access away must also end what they are looking at right
// now: an open dashboard gets every change as it happens, and an open log
// goes on for as long as the app runs.
func TestStreamsEndWithTheAccess(t *testing.T) {
	t.Parallel() // open streams look at the rights every two seconds
	ctx := context.Background()
	p := newPeople(t)
	p.add("boss", api.RoleClusterAdmin, "")
	p.agentAt(func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil { // an app that never stops writing
			_, _ = io.WriteString(w, "still running\n")
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	})
	p.must(p.system.Create(ctx, "deployments", &api.Deployment{
		Metadata: api.ObjectMeta{Name: "web"},
		Spec:     api.DeploymentSpec{Replicas: new(int), Template: api.PodTemplate{Spec: api.PodSpec{Command: []string{"x"}}}},
	}, nil))

	account := func(name string) string {
		p.add(name, api.RoleView, "")
		return p.token(name)
	}
	change := func(method, path string, body any) func() error {
		return func() error { return p.system.Do(ctx, method, path, body, nil) }
	}
	var robot struct{ Token string }
	p.must(p.post(p.system, "/api/auth/serviceaccounts", map[string]string{"name": "robot", "role": api.RoleView}, &robot))
	signedOut := account("signed-out")
	p.add("browser", api.RoleView, "")
	session, _ := p.cp.auth.NewSession("browser")

	cases := map[string]struct {
		credentials func(*http.Request)
		remove      func() error
	}{
		"account turned off": {bearer(account("off")), change(http.MethodPut, "/api/auth/users/off", map[string]bool{"disabled": true})},
		"account deleted":    {bearer(account("gone")), change(http.MethodDelete, "/api/auth/users/gone", nil)},
		"new password":       {bearer(account("changed")), change(http.MethodPut, "/api/auth/users/changed", map[string]string{"password": "password2"})},
		"signed out in a terminal": {bearer(signedOut), func() error {
			return client.New(p.base).WithStaticToken(signedOut).Do(ctx, http.MethodDelete, "/api/auth/tokens/current", nil, nil)
		}},
		"service account deleted":   {bearer(robot.Token), change(http.MethodDelete, "/api/auth/serviceaccounts/robot", nil)},
		"turned off in the browser": {func(r *http.Request) { r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: session}) }, change(http.MethodPut, "/api/auth/users/browser", map[string]bool{"disabled": true})},
	}
	stays := bearer(account("stays"))
	demoted := bearer(account("demoted"))
	const watch, log, logs = "/api/v1/watch", "/api/v1/pods/app/log?follow=true", "/api/v1/deployments/web/log?follow=true"
	streams := map[string]<-chan struct{}{}
	for name, c := range cases {
		streams[name+": events"] = p.open(watch, c.credentials)
		streams[name+": log"] = p.open(log, c.credentials)
		streams[name+": logs of an app"] = p.open(logs, c.credentials)
	}
	streams["role taken away: log"] = p.open(log, demoted)
	streams["role taken away: logs of an app"] = p.open(logs, demoted)
	others := map[string]<-chan struct{}{"events": p.open(watch, stays), "log": p.open(log, stays), "logs of an app": p.open(logs, stays)}

	for name, c := range cases {
		if err := c.remove(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	p.must(p.system.Delete(ctx, "rolebindings", "user-demoted-view", false))
	timeout := time.After(6 * time.Second)
	for name, ended := range streams {
		select {
		case <-ended:
		case <-timeout:
			t.Errorf("%s: still open", name)
			timeout = time.After(0)
		}
	}
	for name, ended := range others {
		select {
		case <-ended:
			t.Errorf("the %s of somebody else ended too", name)
		default:
		}
	}
}

// agentAt registers a computer with this agent and the pod "app" on it.
func (p *people) agentAt(agent http.HandlerFunc) {
	p.t.Helper()
	srv := httptest.NewServer(agent)
	p.t.Cleanup(srv.Close)
	ctx := context.Background()
	p.must(p.system.Create(ctx, "nodes", &api.Node{
		Metadata: api.ObjectMeta{Name: "pc"},
		Status:   api.NodeStatus{State: api.NodeReady, Address: srv.Listener.Addr().String()},
	}, nil))
	p.must(p.system.Create(ctx, "pods", &api.Pod{
		Metadata: api.ObjectMeta{Name: "app"},
		Spec:     api.PodSpec{NodeName: "pc", Command: []string{"x"}},
	}, nil))
}

// When the cluster token is replaced, agents on other computers keep the
// old one until they are restarted. The dashboard signs the user out when it
// sees "unauthorized", so the answer of an agent must not look like that.
func TestAgentWithAnOldTokenDoesNotSignTheUserOut(t *testing.T) {
	p := newPeople(t)
	viewer := p.add("viewer", api.RoleView, "")
	p.agentAt(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "unauthorized", http.StatusUnauthorized) })
	err := viewer.Do(context.Background(), http.MethodGet, "/api/v1/pods/app/log", nil, nil)
	if code := p.code(err); code != http.StatusBadGateway || !strings.Contains(err.Error(), "pc") {
		t.Errorf("got %d %v, want 502 with the name of the computer", code, err)
	}
}
