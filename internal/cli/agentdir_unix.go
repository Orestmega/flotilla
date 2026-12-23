//go:build !windows

package cli

import (
	"os"
	"syscall"
)

// isOwnDir reports whether path is a directory of the current user. All
// users of a computer share the temporary directory, and what is in the
// agent's directory gets run.
func isOwnDir(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
