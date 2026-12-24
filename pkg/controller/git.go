package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/internal/proctree"
	"github.com/Orestmega/flotilla/internal/text"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// GitResolver returns the latest commit of a branch ("" = default branch).
type GitResolver func(ctx context.Context, url, branch string) (string, error)

// LsRemote resolves a branch with `git ls-remote`.
func LsRemote(ctx context.Context, repo, branch string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ref := "HEAD"
	if branch != "" {
		ref = "refs/heads/" + branch
	}
	var out, problem bytes.Buffer
	cmd := exec.Command("git", "ls-remote", "--", repo, ref)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0") // nobody is there to answer
	cmd.Stdout, cmd.Stderr = &out, &problem
	if err := proctree.Run(ctx, cmd); err != nil {
		var ee *exec.ExitError
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return "", errors.New("git ls-remote failed: the connection timed out")
		case errors.As(err, &ee):
			return "", fmt.Errorf("git ls-remote failed: %s", strings.TrimSpace(problem.String()))
		}
		return "", fmt.Errorf("cannot run git (is it installed?): %w", err)
	}
	fields := strings.Fields(out.String())
	if len(fields) == 0 {
		return "", fmt.Errorf("branch %q not found in %s", branch, text.HideCredentials(repo))
	}
	return fields[0], nil
}

// gitServer returns the part of a repository's address that names the server.
func gitServer(repo string) string {
	if u, err := url.Parse(repo); err == nil && u.Host != "" {
		return u.Hostname()
	}
	host, _, _ := strings.Cut(repo, ":") // git@example.com:me/app.git
	return host[strings.Index(host, "@")+1:]
}

// unpinnedRetry is how long to wait at least before looking again for a
// commit that could not be found.
const unpinnedRetry = 5 * time.Second

// waitsForCommit tells that the commit of a deployment is still to be looked
// up. Its instances are not started before that: they would fetch and build
// the code of the branch, and then do it all again for the commit. If the
// commit cannot be found they are started without it, because their computers
// may reach a Git server that this one does not.
func waitsForCommit(d *api.Deployment) bool {
	g, e := gitSource(&d.Spec.Template.Spec), d.Status.GitError
	return g != nil && g.Commit == "" && (e == nil || e.Generation != d.Metadata.Generation)
}

// GitController pins deployments built from Git to a commit and, if
// polling is enabled, rolls out new commits automatically.
type GitController struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
	Resolve  GitResolver

	checks sync.WaitGroup // one for every server that is being asked

	mu       sync.Mutex
	lastPoll map[string]time.Time
	asking   map[string]bool // by server
}

// Run starts the reconcile loop.
func (c *GitController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindDeployment}, 10*time.Second, c.startChecks)
	c.checks.Wait()
}

// ReconcileAll checks every Git-backed deployment and waits for the results.
func (c *GitController) ReconcileAll(ctx context.Context) {
	c.startChecks(ctx)
	c.checks.Wait()
}

// startChecks asks for the newest commits of all deployments whose turn it
// is. Different servers are asked at the same time, so that one that does
// not answer cannot hold up the apps from the others.
func (c *GitController) startChecks(ctx context.Context) {
	deps, err := store.List[api.Deployment](c.Store)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastPoll == nil {
		c.lastPoll, c.asking = map[string]time.Time{}, map[string]bool{}
	}
	due := map[string][]string{}
	for _, d := range deps {
		name, g := d.Metadata.Name, gitSource(&d.Spec.Template.Spec)
		if g == nil || c.asking[gitServer(g.URL)] {
			continue
		}
		every := time.Duration(g.PollIntervalSeconds) * time.Second
		if g.Commit == "" {
			every = unpinnedRetry
		}
		if waitsForCommit(d) || (every > 0 && time.Since(c.lastPoll[name]) >= every) {
			due[gitServer(g.URL)] = append(due[gitServer(g.URL)], name)
		}
	}
	for server, names := range due {
		c.asking[server] = true
		c.checks.Go(func() {
			for _, name := range names {
				c.check(ctx, name)
			}
			c.mu.Lock()
			delete(c.asking, server)
			c.mu.Unlock()
		})
	}
}

func (c *GitController) check(ctx context.Context, name string) {
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	c.lastPoll[name] = time.Now()
	c.mu.Unlock()
	_, _ = c.Pull(ctx, name, "automatic") // an error is in the status now
}

// setError keeps the result of a check in the status of the deployment, where
// the dashboard shows it. The same problem is reported only once.
func (c *GitController) setError(name string, e *api.GitError) {
	var news bool
	_, err := store.Mutate[api.Deployment](c.Store, name, func(cur *api.Deployment) error {
		news = false
		old := cur.Status.GitError
		if e == old || (e != nil && old != nil && *e == *old) {
			return store.ErrNoChange
		}
		news = e != nil && (old == nil || old.Message != e.Message)
		cur.Status.GitError = e
		return nil
	})
	if err == nil && news {
		c.Recorder.Eventf(api.KindDeployment, name, api.EventWarning, "GitError", "%s", e.Message)
	}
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
		if ctx.Err() == nil {
			c.setError(name, &api.GitError{Message: err.Error(), Generation: d.Metadata.Generation})
		}
		return "", err
	}
	c.setError(name, nil)
	if commit == g.Commit {
		return commit, nil
	}
	_, err = store.Mutate[api.Deployment](c.Store, name, func(cur *api.Deployment) error {
		cg := gitSource(&cur.Spec.Template.Spec)
		if cg == nil || cg.Commit == commit {
			return store.ErrNoChange
		}
		cur.Metadata.Annotations = api.CopyMap(cur.Metadata.Annotations)
		// The first commit belongs to a change that somebody has just made,
		// and maybe described.
		if note := cur.Metadata.Annotations[api.AnnotationChangeCause]; cg.Commit != "" || note == "" || strings.HasPrefix(note, "commit ") {
			cur.Metadata.Annotations[api.AnnotationChangeCause] = fmt.Sprintf("commit %s (%s)", short(commit), cause)
		}
		cg.Commit = commit
		cur.Metadata.Generation++
		return nil
	})
	if err != nil {
		return "", err
	}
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
