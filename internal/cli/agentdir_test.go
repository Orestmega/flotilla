package cli

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/server"
)

// ownHome gives the test its own settings and temporary directories.
func ownHome(t *testing.T) (data, temp string) {
	t.Helper()
	home := t.TempDir()
	temp = filepath.Join(home, "temp")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"APPDATA", "HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(name, filepath.Join(home, "settings"))
	}
	for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(name, temp)
	}
	data = server.DefaultDataDir()
	if !strings.HasPrefix(data, home) || os.TempDir() != temp {
		t.Fatalf("the test would use the real directories %s and %s", data, os.TempDir())
	}
	return data, temp
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func wantFile(t *testing.T, path, text string) {
	t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != text {
		t.Errorf("%s: %q (%v), want %q", path, b, err, text)
	}
}

// The persistent folders of apps on a joined computer were in the temporary
// directory, which Linux empties at every start.
func TestAgentKeepsItsDataInAPermanentPlace(t *testing.T) {
	inVolume := filepath.Join("volumes", "shop", "data", "orders.db")

	t.Run("new computer", func(t *testing.T) {
		data, _ := ownHome(t)
		var log bytes.Buffer
		first, second := agentDataDir("pc1", testLog(&log)), agentDataDir("pc2", testLog(&log))
		if filepath.Dir(first) != data || first == second || filepath.Base(first) == "node" { // "node" belongs to "flotilla up"
			t.Errorf("directories %s and %s, want two of their own in %s", first, second, data)
		}
		if log.Len() > 0 {
			t.Errorf("unexpected log: %s", &log)
		}
	})
	t.Run("from version 0.1.0", func(t *testing.T) {
		_, temp := ownHome(t)
		old := filepath.Join(temp, "flotilla-agent-pc1")
		write(t, filepath.Join(old, inVolume), "42 orders")
		dir := agentDataDir("pc1", testLog(&bytes.Buffer{}))
		if dir == old {
			t.Error("the data stays in the temporary directory")
		}
		wantFile(t, filepath.Join(dir, inVolume), "42 orders")
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Errorf("the old directory is still there (%v)", err)
		}
		if again := agentDataDir("pc1", testLog(&bytes.Buffer{})); again != dir {
			t.Errorf("the next start uses %s, not %s", again, dir)
		}
	})
	t.Run("already moved", func(t *testing.T) {
		data, temp := ownHome(t)
		write(t, filepath.Join(temp, "flotilla-agent-pc1", inVolume), "old")
		write(t, filepath.Join(data, "node-pc1", inVolume), "new")
		wantFile(t, filepath.Join(agentDataDir("pc1", testLog(&bytes.Buffer{})), inVolume), "new")
		wantFile(t, filepath.Join(temp, "flotilla-agent-pc1", inVolume), "old")
	})
	t.Run("cannot be moved", func(t *testing.T) {
		data, temp := ownHome(t)
		old := filepath.Join(temp, "flotilla-agent-pc1")
		write(t, filepath.Join(old, inVolume), "42 orders")
		write(t, data, "a file is in the way")
		var log bytes.Buffer
		if dir := agentDataDir("pc1", testLog(&log)); dir != old {
			t.Errorf("uses %s, want the old directory with the data", dir)
		}
		wantFile(t, filepath.Join(old, inVolume), "42 orders")
		if !strings.Contains(log.String(), "temporary directory") {
			t.Errorf("the log does not warn about it: %q", &log)
		}
	})
}

func testLog(to *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(to, &slog.HandlerOptions{Level: slog.LevelWarn}))
}
