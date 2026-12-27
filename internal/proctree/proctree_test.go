package proctree

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// The test binary doubles as the programs: "parent-<what>" starts a child
// that shares its output, prints the child's process id and then exits,
// waits, or stays for the child.
func TestMain(m *testing.M) {
	mode := os.Getenv("PROCTREE_TEST")
	switch what, isParent := strings.CutPrefix(mode, "parent-"); {
	case mode == "":
		os.Exit(m.Run())
	case programs[mode] != nil:
		programs[mode]()
	case mode == "child":
		time.Sleep(20 * time.Second) // ends by itself if a test fails
	case isParent:
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "PROCTREE_TEST=child")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			fmt.Println(err)
			os.Exit(9)
		}
		fmt.Println(child.Process.Pid)
		if what == "stays" {
			_ = child.Wait()
		}
		code, _ := strconv.Atoi(what)
		os.Exit(code)
	}
}

// programs are more of them, for the tests of a single system.
var programs = map[string]func(){}

func parent(what string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "PROCTREE_TEST=parent-"+what)
	return cmd
}

// childOf reads the process id that the parent has printed.
func childOf(t *testing.T, r io.Reader) int32 {
	t.Helper()
	line, err := bufio.NewReader(r).ReadString('\n')
	pid, convErr := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || convErr != nil {
		t.Fatalf("the parent printed %q (%v)", line, err)
	}
	return int32(pid)
}

func wantGone(t *testing.T, pid int32) {
	t.Helper()
	for range 100 {
		p, err := process.NewProcess(pid)
		if err != nil {
			return
		}
		// Ended, but its new parent has not asked for the result yet (Unix).
		if state, err := p.Status(); err == nil && slices.Contains(state, process.Zombie) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("the child %d still runs", pid)
}

func TestStopEndsTheChildren(t *testing.T) {
	cmd := parent("stays")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	child := childOf(t, out)
	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ended)
	}()
	start := time.Now()
	tree.Stop(5 * time.Second)
	<-ended
	wantGone(t, child)
	tree.Close()
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("stopping took %s", took)
	}
}

func TestChildrenDoNotOutliveTheProgram(t *testing.T) {
	for _, code := range []int{0, 3} {
		var out bytes.Buffer
		cmd := parent(strconv.Itoa(code))
		cmd.Stdout = &out
		start := time.Now()
		err := Run(t.Context(), cmd)
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("exit %d: waited %s for the output of a child", code, took)
		}
		if cmd.ProcessState.ExitCode() != code || (err == nil) != (code == 0) {
			t.Errorf("exit %d: got %v (%v)", code, cmd.ProcessState, err)
		}
		wantGone(t, childOf(t, &out))
	}
}

func TestRunEndsEverythingAtTheTimeout(t *testing.T) {
	var out bytes.Buffer
	cmd := parent("stays")
	cmd.Stdout = &out
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	start := time.Now()
	if err := Run(ctx, cmd); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want the timeout", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("a timeout of one second took %s", took)
	}
	wantGone(t, childOf(t, &out))
}

func TestRunReportsMissingPrograms(t *testing.T) {
	if err := Run(t.Context(), exec.Command("flotilla-no-such-program")); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("error = %v, want not found", err)
	}
}
