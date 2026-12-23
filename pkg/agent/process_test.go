package agent

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/Orestmega/flotilla/pkg/api"
)

// childIn waits until the log names the child process and returns its id.
func childIn(t *testing.T, logPath string) int32 {
	t.Helper()
	var pid int
	waitFor(t, 20*time.Second, "the app to start its child", func() bool {
		log, _ := os.ReadFile(logPath)
		if m := regexp.MustCompile(`child=(\d+)`).FindSubmatch(log); m != nil {
			pid, _ = strconv.Atoi(string(m[1]))
		}
		return pid > 0
	})
	return int32(pid)
}

func isRunning(pid int32) bool {
	p, err := process.NewProcess(pid)
	if err != nil {
		return false
	}
	state, err := p.Status() // not known on Windows
	return err != nil || !slices.Contains(state, process.Zombie)
}

// The first process of an app is often only a wrapper ("npm start", "cmd /C",
// a shell script). The program behind it kept running after the app was
// stopped, or was still using the port when a crashed app started again.
func TestAppsLeaveNoProcessesBehind(t *testing.T) {
	t.Run("stopped", func(t *testing.T) {
		w, logPath := testWorker(t, "family", api.RestartAlways, nil)
		child := childIn(t, logPath)
		w.stop()
		waitFor(t, 5*time.Second, "the child to end", func() bool { return !isRunning(child) })
	})
	t.Run("ended by itself", func(t *testing.T) {
		w, logPath := testWorker(t, "orphan", api.RestartNever, nil)
		child := childIn(t, logPath)
		waitFor(t, 20*time.Second, "the app to fail", func() bool { return w.podStatus().Phase == api.PodFailed })
		waitFor(t, 5*time.Second, "the child to end", func() bool { return !isRunning(child) })
	})
}

// A health check that hangs is a failed one. It used to go on for as long as
// one of its processes had the output open, and the app was not restarted.
func TestHangingHealthCheckFails(t *testing.T) {
	p := &api.Probe{Exec: &api.ExecAction{Command: []string{os.Args[0]}}, TimeoutSeconds: 1}
	app := &runningApp{env: append(os.Environ(), "FLOTILLA_TEST_HELPER=family")}
	start := time.Now()
	err := runProbe(context.Background(), p, app)
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("a timeout of one second took %s", took)
	}
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Errorf("error = %v, want a timeout", err)
	}
}

// Apps get a random port, so a health check has to be told which one.
func TestHealthCheckKnowsTheAppsVariables(t *testing.T) {
	w, _ := testWorker(t, "http", api.RestartAlways, func(s *api.PodSpec) {
		s.ReadinessProbe = &api.Probe{Exec: &api.ExecAction{Command: []string{os.Args[0], "as:ask", "$(PORT)"}}, PeriodSeconds: 1, TimeoutSeconds: 5}
	})
	waitFor(t, 20*time.Second, "the app to become ready", func() bool { return w.podStatus().Ready })
}
