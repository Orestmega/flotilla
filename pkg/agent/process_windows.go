//go:build windows

package agent

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// setProcAttrs starts the process in a new process group so that Ctrl+C in
// the agent's console does not reach the workload.
func setProcAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// terminate kills the process tree. Windows has no SIGTERM equivalent for
// console processes in another group, so termination is immediate; the
// grace period only bounds how long we wait for the exit to be observed.
func terminate(p *os.Process, grace time.Duration, exited <-chan struct{}) {
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid)).Run()
	select {
	case <-exited:
	case <-time.After(grace):
		_ = p.Kill()
	}
}
