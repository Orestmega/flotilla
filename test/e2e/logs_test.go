package e2e

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

// appLogs is the merged log stream of a deployment, read in the background.
type appLogs struct {
	mu    sync.Mutex
	lines map[string][]string // by pod
	ended map[string]string   // pod -> why
}

func followApp(t *testing.T, ctx context.Context, cl *client.Client, name string) *appLogs {
	t.Helper()
	l := &appLogs{lines: map[string][]string{}, ended: map[string]string{}}
	go func() {
		err := cl.WorkloadLogs(ctx, "deployments", name, true, -1, func(e api.LogEntry) error {
			l.mu.Lock()
			defer l.mu.Unlock()
			switch {
			case e.Line != nil:
				l.lines[e.Pod] = append(l.lines[e.Pod], *e.Line)
			case e.Event == api.LogEnd:
				l.ended[e.Pod] = e.Message
			}
			return nil
		})
		if ctx.Err() == nil {
			t.Errorf("the merged log ended while the app was running: %v", err)
		}
	}()
	return l
}

// complete reports whether the lines of the running pods are exactly those of
// their own logs, and the stopped pod was heard until its last line.
func (l *appLogs) complete(ctx context.Context, cl *client.Client, running []api.Pod, stopped string) (bool, string) {
	for _, p := range running {
		pod := p.Metadata.Name
		rc, err := cl.Logs(ctx, pod, false, -1)
		if err != nil {
			return false, err.Error()
		}
		own, _ := io.ReadAll(rc)
		rc.Close()
		l.mu.Lock()
		merged := strings.Join(l.lines[pod], "\n") + "\n"
		l.mu.Unlock()
		if merged != string(own) {
			return false, fmt.Sprintf("the merged log of %s is %q, its own is %q", pod, merged, own)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	lines := l.lines[stopped]
	if l.ended[stopped] != api.LogDeleted || len(lines) == 0 || !strings.HasSuffix(lines[len(lines)-1], "process stopped") {
		return false, fmt.Sprintf("%s ended with %q after %q", stopped, l.ended[stopped], lines)
	}
	return true, ""
}
