//go:build !windows

package agent

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// setProcAttrs starts the process in its own process group so that signals
// sent to the agent do not reach it and the whole group can be stopped.
func setProcAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// terminate sends SIGTERM to the process group, waits up to grace for it to
// exit and then sends SIGKILL.
func terminate(p *os.Process, grace time.Duration, exited <-chan struct{}) {
	_ = syscall.Kill(-p.Pid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(grace):
		_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
	}
}
