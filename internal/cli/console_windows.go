//go:build windows

package cli

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// pauseIfDoubleClicked keeps the console window open after an error when
// flotilla was started by double-clicking it (the console belongs to us
// alone), so the user can read the message.
func pauseIfDoubleClicked() {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")
	var pids [4]uint32
	n, _, _ := proc.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n == 1 {
		fmt.Fprint(os.Stderr, "\nPress Enter to close this window...")
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
	}
}
