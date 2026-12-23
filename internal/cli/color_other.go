//go:build !windows

package cli

import "os"

// enableColors reports whether f is a terminal; all of them know escape codes.
func enableColors(f *os.File) (ok bool, restore func()) {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0, func() {}
}
