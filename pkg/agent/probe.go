package agent

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

var probeClient = &http.Client{
	// Probes must not follow redirects to other hosts; 3xx counts as success.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// startProbes runs the liveness and readiness probes of the current process.
// A liveness failure is reported on unhealthy.
func (w *podWorker) startProbes(ctx context.Context, unhealthy chan<- string) {
	if p := w.pod.Spec.ReadinessProbe; p != nil {
		go w.probeLoop(ctx, p, func(ok bool, msg string) {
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
		go w.probeLoop(ctx, p, func(ok bool, msg string) {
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
func (w *podWorker) probeLoop(ctx context.Context, p *api.Probe, report func(ok bool, msg string)) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Duration(p.InitialDelaySeconds) * time.Second):
	}
	ticker := time.NewTicker(time.Duration(p.PeriodSeconds) * time.Second)
	defer ticker.Stop()
	successes, failures := 0, 0
	for {
		err := runProbe(ctx, p, w.env.ports, w.pod.Spec.WorkingDir)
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
func runProbe(ctx context.Context, p *api.Probe, ports map[string]int, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutSeconds)*time.Second)
	defer cancel()
	switch {
	case p.HTTPGet != nil:
		port, err := resolvePort(p.HTTPGet.Port, ports)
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
		port, err := resolvePort(p.TCPSocket.Port, ports)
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
		cmd := exec.CommandContext(ctx, p.Exec.Command[0], p.Exec.Command[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("exec %v: %v: %s", p.Exec.Command, err, truncate(string(out), 200))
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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
