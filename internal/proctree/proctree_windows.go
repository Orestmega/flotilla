//go:build windows

package proctree

import (
	"cmp"
	"fmt"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var ntResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// Tree is a running program and everything it has started: a job object.
// Windows also ends the job when flotilla itself crashes, so no app goes on
// without supervision, next to the copy that the next flotilla starts.
type Tree struct {
	pid int

	mu  sync.Mutex
	job windows.Handle // 0 = closed, or not possible here
}

// Start starts cmd like cmd.Start. The caller has to call cmd.Wait, and Close
// after that. Ctrl+C in the console of flotilla does not reach the tree.
func Start(cmd *exec.Cmd) (*Tree, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// Suspended, so that it cannot start a child before it belongs to the job.
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_SUSPENDED
	if _, err := windows.GetConsoleCP(); err != nil {
		// flotilla runs in the background and has no console to share with the
		// program. Without this flag Windows would open a window for it.
		cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	t := &Tree{pid: cmd.Process.Pid}
	var resumeErr error
	err := cmd.Process.WithHandle(func(h uintptr) {
		t.job, _ = newJob(windows.Handle(h)) // Kill has another way without it
		if status, _, _ := ntResumeProcess.Call(h); status != 0 {
			resumeErr = windows.NTStatus(status)
		}
	})
	if err := cmp.Or(err, resumeErr); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Close()
		return nil, fmt.Errorf("resume the new process: %w", err)
	}
	return t, nil
}

// newJob creates a job that ends all its processes when it is closed, and
// puts the process into it. Children of the process join by themselves.
func newJob(process windows.Handle) (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
	}
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

// Stop ends all processes at once: Windows has no signal that asks a program
// without a window to end.
func (t *Tree) Stop(time.Duration) { t.Kill() }

// Kill ends all processes at once.
func (t *Tree) Kill() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, 1)
		return
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(t.pid))
	kill.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	_ = kill.Run()
}

// Close ends what is left after the program itself has ended.
func (t *Tree) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.CloseHandle(t.job)
		t.job = 0
	}
}
