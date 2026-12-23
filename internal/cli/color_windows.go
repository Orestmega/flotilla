//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableColors asks the console to understand escape codes. Windows Terminal
// always does, the classic console only on request.
func enableColors(f *os.File) (ok bool, restore func()) {
	h := windows.Handle(f.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return false, func() {} // not a console (redirected output)
	}
	if err := windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		return false, func() {}
	}
	return true, func() { _ = windows.SetConsoleMode(h, mode) }
}
