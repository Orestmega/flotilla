//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// withoutEcho runs fn with typing hidden in the console (for passwords).
func withoutEcho(fn func() (string, error)) (string, error) {
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return fn() // not a console (piped input)
	}
	_ = windows.SetConsoleMode(h, mode&^windows.ENABLE_ECHO_INPUT)
	defer func() { _ = windows.SetConsoleMode(h, mode) }()
	return fn()
}
