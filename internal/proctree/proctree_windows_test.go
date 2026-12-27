package proctree

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func init() {
	programs["console"] = func() {
		_, err := windows.GetConsoleCP()
		window, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow").Call()
		fmt.Printf("console: %t, window: %t", err == nil, window != 0)
	}
	programs["background"] = func() {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "PROCTREE_TEST=console")
		cmd.Stdout = os.Stdout
		if err := Run(context.Background(), cmd); err != nil {
			fmt.Println(err)
		}
	}
}

// If flotilla itself runs without a console, a program still gets one to
// write to, but no window opens for it.
func TestNoWindowFromTheBackground(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "PROCTREE_TEST=background")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
	out, err := cmd.CombinedOutput()
	if got := strings.TrimSpace(string(out)); err != nil || got != "console: true, window: false" {
		t.Errorf("a program started without a console says %q (%v)", got, err)
	}
}
