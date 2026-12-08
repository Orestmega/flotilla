//go:build !windows

package cli

import (
	"os"
	"os/exec"
)

// withoutEcho runs fn with typing hidden in the terminal (for passwords).
func withoutEcho(fn func() (string, error)) (string, error) {
	off := exec.Command("stty", "-echo")
	off.Stdin = os.Stdin
	if off.Run() != nil {
		return fn() // not a terminal (piped input)
	}
	defer func() {
		on := exec.Command("stty", "echo")
		on.Stdin = os.Stdin
		_ = on.Run()
	}()
	return fn()
}
