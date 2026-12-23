package agent

import (
	"os"
	"os/exec"
	"testing"

	"github.com/shirou/gopsutil/v4/process"
)

// Windows gives the number of an ended process to a new one. An app with
// such a number was charged for the programs that the old one had started.
func TestOlderProcessesAreNoChildren(t *testing.T) {
	ctx := t.Context()
	self, err := process.NewProcessWithContext(ctx, int32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "FLOTILLA_TEST_HELPER=sleep")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	child, err := process.NewProcessWithContext(ctx, int32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	if olderThan(ctx, child, self) {
		t.Error("a real child does not count")
	}
	if !olderThan(ctx, self, child) {
		t.Error("a process that was there first counts as a child")
	}
}
