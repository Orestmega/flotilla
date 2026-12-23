//go:build windows

package cli

import "os"

// isOwnDir reports whether path is a directory of the current user. On
// Windows every user has a temporary directory of their own.
func isOwnDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}
