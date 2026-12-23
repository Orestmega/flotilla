//go:build !windows

package proctree

import (
	"os/exec"
	"syscall"
	"time"
)

// Tree is a running program and everything it has started: a process group.
type Tree struct{ pgid int }

// Start starts cmd like cmd.Start. The caller has to call cmd.Wait, and Close
// after that. Signals sent to flotilla, such as Ctrl+C, do not reach the tree.
func Start(cmd *exec.Cmd) (*Tree, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &Tree{pgid: cmd.Process.Pid}, nil
}

// Stop asks all processes to end, and ends those that still run after the
// grace period. A shell stops at once, but the program that it runs may
// need the time to finish its work.
func (t *Tree) Stop(grace time.Duration) {
	_ = syscall.Kill(-t.pgid, syscall.SIGTERM)
	for end := time.Now().Add(grace); time.Now().Before(end) && syscall.Kill(-t.pgid, 0) == nil; {
		time.Sleep(20 * time.Millisecond)
	}
	t.Kill()
}

// Kill ends all processes at once.
func (t *Tree) Kill() { _ = syscall.Kill(-t.pgid, syscall.SIGKILL) }

// Close ends what is left after the program itself has ended.
func (t *Tree) Close() { t.Kill() }
