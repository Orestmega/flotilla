package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// GitResolver returns the latest commit of a branch ("" = default branch).
type GitResolver func(ctx context.Context, url, branch string) (string, error)

// LsRemote resolves a branch with `git ls-remote`.
func LsRemote(ctx context.Context, url, branch string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ref := "HEAD"
	if branch != "" {
		ref = "refs/heads/" + branch
	}
	out, err := exec.CommandContext(ctx, "git", "ls-remote", "--", url, ref).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("git ls-remote failed: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("cannot run git (is it installed?): %w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", fmt.Errorf("branch %q not found in %s", branch, url)
	}
	return fields[0], nil
}

// GitController pins deployments built from Git to a commit and, if
// polling is enabled, rolls out new commits automatically.
type GitController struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
	Resolve  GitResolver

	mu       sync.Mutex
	lastPoll map[string]time.Time
	lastErr  map[string]string
}

// Run starts the reconcile loop.
func (c *GitController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindDeployment}, 10*time.Second, c.ReconcileAll)
}

// ReconcileAll checks every Git-backed deployment.
func (c *GitController) ReconcileAll(ctx context.Context) {
	deps, err := store.List[api.Deployment](c.Store)
	if err != nil {
		return
	}
	c.mu.Lock()
	if c.lastPoll == nil {
		c.lastPoll, c.lastErr = map[string]time.Time{}, map[string]string{}
	}
	c.mu.Unlock()
	for _, d := range deps {
		g := gitSource(&d.Spec.Template.Spec)
		if g == nil || ctx.Err() != nil {
			continue
		}
		c.mu.Lock()
		due := g.Commit == "" || (g.PollIntervalSeconds > 0 && time.Since(c.lastPoll[d.Metadata.Name]) >= time.Duration(g.PollIntervalSeconds)*time.Second)
		if due {
			c.lastPoll[d.Metadata.Name] = time.Now()
		}
		c.mu.Unlock()
		if due {
			if _, err := c.Pull(ctx, d.Metadata.Name, "automatic"); err != nil {
				c.reportErr(d.Metadata.Name, err)
			}
		}
	}
}

func (c *GitController) reportErr(name string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastErr[name] == err.Error() {
		return
	}
	c.lastErr[name] = err.Error()
	c.Recorder.Eventf(api.KindDeployment, name, api.EventWarning, "GitError", "%v", err)
}

// Pull resolves the newest commit of a deployment's branch and, if it
// changed, updates the deployment (which triggers a rolling update).
// It returns the commit now deployed.
func (c *GitController) Pull(ctx context.Context, name, cause string) (string, error) {
	d, err := store.Get[api.Deployment](c.Store, name)
	if err != nil {
		return "", err
	}
	g := gitSource(&d.Spec.Template.Spec)
	if g == nil {
		return "", errors.New("this app is not deployed from Git")
	}
	resolve := c.Resolve
	if resolve == nil {
		resolve = LsRemote
	}
	commit, err := resolve(ctx, g.URL, g.Branch)
	if err != nil {
		return "", err
	}
	if commit == g.Commit {
		return commit, nil
	}
	_, err = store.Mutate[api.Deployment](c.Store, name, func(cur *api.Deployment) error {
		cg := gitSource(&cur.Spec.Template.Spec)
		if cg == nil || cg.Commit == commit {
			return store.ErrNoChange
		}
		cg.Commit = commit
		cur.Metadata.Generation++
		cur.Metadata.Annotations = api.CopyMap(cur.Metadata.Annotations)
		cur.Metadata.Annotations[api.AnnotationChangeCause] = fmt.Sprintf("commit %s (%s)", short(commit), cause)
		return nil
	})
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	delete(c.lastErr, name)
	c.mu.Unlock()
	c.Recorder.Eventf(api.KindDeployment, name, api.EventNormal, "NewCommit", "Deploying commit %s", short(commit))
	return commit, nil
}

func gitSource(s *api.PodSpec) *api.GitSource {
	if s.Source == nil {
		return nil
	}
	return s.Source.Git
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
