package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestWriteReplacesContentAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	for _, content := range []string{"first version, the longer one", "second"} {
		if err := Write(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != content {
			t.Fatalf("read back %q, %v; want %q", got, err, content)
		}
	}
	if runtime.GOOS != "windows" { // Windows only knows "read-only"
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, %v; want 0600", st.Mode(), err)
		}
	}
	assertNoLeftovers(t, path)
}

func TestWriteFailureKeepsTheOldFile(t *testing.T) {
	// A directory in the way makes the final rename fail.
	path := filepath.Join(t.TempDir(), "taken")
	if err := os.MkdirAll(filepath.Join(path, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("x"), 0o600); err == nil {
		t.Fatal("replacing a directory must fail")
	}
	if _, err := os.Stat(filepath.Join(path, "child")); err != nil {
		t.Fatalf("the old content is gone: %v", err)
	}
	assertNoLeftovers(t, path)
}

// A program that has the file open for a moment must not make the write
// fail (on Windows a plain os.Rename does).
func TestWriteWaitsForReaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := Write(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(60*time.Millisecond, func() { _ = reader.Close() })
	if err := Write(path, []byte("new"), 0o600); err != nil {
		t.Fatalf("write while the file is being read: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "new" {
		t.Fatalf("content = %q", got)
	}
}

func assertNoLeftovers(t *testing.T, path string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp")); len(left) > 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}
