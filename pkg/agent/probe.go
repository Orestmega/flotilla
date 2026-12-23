package agent

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"time"

	"github.com/Orestmega/flotilla/internal/proctree"
	"github.com/Orestmega/flotilla/internal/text"
	"github.com/Orestmega/flotilla/pkg/api"
)

var probeClient = &http.Client{
	// Probes must not follow redirects to other hosts; 3xx counts as success.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// runningApp is what probes know about the app's process. Commands of exec
// probes get the same directory, environment and $(NAME) as the app itself:
// without PORT they could not even ask it.
type runningApp struct {
	ports map[string]int
	vars  map[string]string
	env   []string
	dir   string
}

// startProbes runs the liveness and readiness probes of the current process.
// A liveness failure is reported on unhealthy.
func (w *podWorker) startProbes(ctx context.Context, app *runningApp, unhealthy chan<- string) {
	if p := w.pod.Spec.ReadinessProbe; p != nil {
		go probeLoop(ctx, p, app, func(ok bool, msg string) {
			w.mu.Lock()
			changed := w.status.Ready != ok
			w.status.Ready = ok
			w.mu.Unlock()
			if changed {
				w.env.onChange()
				if !ok {
					w.env.event(api.EventWarning, "Unhealthy", "Readiness probe failed: "+msg)
				}
			}
		})
	}
	if p := w.pod.Spec.LivenessProbe; p != nil {
		go probeLoop(ctx, p, app, func(ok bool, msg string) {
			if !ok {
				select {
				case unhealthy <- msg:
				default:
				}
			}
		})
	}
}

// probeLoop runs a probe periodically and calls report when the result
// crosses the success or failure threshold.
func probeLoop(ctx context.Context, p *api.Probe, app *runningApp, report func(ok bool, msg string)) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Duration(p.InitialDelaySeconds) * time.Second):
	}
	ticker := time.NewTicker(time.Duration(p.PeriodSeconds) * time.Second)
	defer ticker.Stop()
	successes, failures := 0, 0
	for {
		err := runProbe(ctx, p, app)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			successes, failures = successes+1, 0
			if successes == p.SuccessThreshold {
				report(true, "")
			}
		} else {
			successes, failures = 0, failures+1
			if failures == p.FailureThreshold {
				report(false, err.Error())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// runProbe executes a probe once.
func runProbe(ctx context.Context, p *api.Probe, app *runningApp) error {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutSeconds)*time.Second)
	defer cancel()
	switch {
	case p.HTTPGet != nil:
		port, err := resolvePort(p.HTTPGet.Port, app.ports)
		if err != nil {
			return err
		}
		url := fmt.Sprintf("http://127.0.0.1:%d%s", port, p.HTTPGet.Path)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "flotilla-probe")
		resp, err := probeClient.Do(req)
		if err != nil {
			return fmt.Errorf("GET %s: %w", p.HTTPGet.Path, err)
		}
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 400 {
			return fmt.Errorf("GET %s returned %d", p.HTTPGet.Path, resp.StatusCode)
		}
		return nil
	case p.TCPSocket != nil:
		port, err := resolvePort(p.TCPSocket.Port, app.ports)
		if err != nil {
			return err
		}
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return fmt.Errorf("tcp connect: %w", err)
		}
		return conn.Close()
	case p.Exec != nil:
		argv := expandAll(p.Exec.Command, app.vars)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir, cmd.Env = app.dir, app.env
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := proctree.Run(ctx, cmd); err != nil {
			// The command as it was written: values may come from a secret.
			return fmt.Errorf("exec %v: %w: %s", p.Exec.Command, err, text.Shorten(out.String(), 200))
		}
		return nil
	}
	return fmt.Errorf("probe has no handler")
}

func resolvePort(port string, ports map[string]int) (int, error) {
	if n, err := strconv.Atoi(port); err == nil {
		return n, nil
	}
	if n, ok := ports[port]; ok {
		return n, nil
	}
	return 0, fmt.Errorf("unknown port %q", port)
}
