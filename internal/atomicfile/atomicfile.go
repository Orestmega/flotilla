// Package atomicfile replaces files in one step, so that nobody (another
// process, or flotilla itself after a crash) ever sees half of the new
// content.
package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Write replaces the content of path with data. The data first goes to a
// temporary file in the same directory, which is then renamed over path.
func Write(path string, data []byte, perm os.FileMode) error {
	// A random name, because two processes may write the same file at once
	// (e.g. the server and "flotilla reset-password").
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		// Without this a power cut right after the rename can leave an
		// empty file: the new name reaches the disk before the content.
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// rename is os.Rename that waits for readers: Windows refuses to replace a
// file while another program (a flotilla command, a virus scanner, a
// backup) has it open, which usually lasts only milliseconds.
func rename(from, to string) error {
	err := os.Rename(from, to)
	for wait := 5 * time.Millisecond; err != nil && runtime.GOOS == "windows" && wait < time.Second; wait *= 2 {
		time.Sleep(wait)
		err = os.Rename(from, to)
	}
	return err
}
