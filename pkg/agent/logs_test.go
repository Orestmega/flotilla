package agent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// openLog opens a log the way it is opened for an app.
func openLog(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// Somebody who follows a log must not notice that its older half is removed.
func TestFollowALogThatIsShortened(t *testing.T) {
	const limit = 20_000
	a, _ := testAgent(t)
	log := openLog(t, a.logPath("app-1"))
	_, _ = io.WriteString(log, "line 0\nline 1\n")
	srv := httptest.NewServer(a.httpHandler())
	defer srv.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/pods/app-1/log?follow=true&tail=1", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)

	next := 1 // the first line that the reader gets
	for written := 2; written < 6000; {
		var more strings.Builder
		for range 1000 {
			fmt.Fprintf(&more, "line %d\n", written)
			written++
		}
		_, _ = io.WriteString(log, more.String())
		for ; next < written; next++ {
			if !lines.Scan() {
				t.Fatalf("the stream ended before line %d: %v", next, lines.Err())
			}
			if want := fmt.Sprintf("line %d", next); lines.Text() != want {
				t.Fatalf("got %q, want %q", lines.Text(), want)
			}
		}
		if err := a.trimLog("app-1", limit); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(a.logPath("app-1"))
		if len(b) > limit || !strings.HasPrefix(string(b), "line ") || !strings.HasSuffix(string(b), fmt.Sprintf("\nline %d\n", written-1)) {
			t.Fatalf("after line %d and a cut the log has %d bytes: %.40q...", written-1, len(b), b)
		}
	}
	if a.logCut["app-1"] == 0 {
		t.Error("nothing was removed, so this test shows nothing")
	}
}

// The app keeps the file open and does not know that it became shorter.
func TestShortenALogWhileTheAppWrites(t *testing.T) {
	const limit, cuts = 200_000, 5
	a, _ := testAgent(t)
	log := openLog(t, a.logPath("app-1"))
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "FLOTILLA_TEST_HELPER=chatty")
	cmd.Stdout = log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	defer stop()
	for range cuts {
		waitFor(t, 15*time.Second, "a long log", func() bool {
			info, err := os.Stat(a.logPath("app-1"))
			return err == nil && info.Size() > limit
		})
		if err := a.trimLog("app-1", limit); err != nil {
			t.Fatal(err)
		}
	}
	stop()
	b, err := os.ReadFile(a.logPath("app-1"))
	if err != nil {
		t.Fatal(err)
	}
	last, broken := -1, 0
	for i, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		var n int
		if _, err := fmt.Sscanf(line, "line %09d", &n); err != nil || len(line) != len("line 000000000") {
			// The end of the file may be in the middle of a write: the rest of
			// that line is what gets lost.
			if broken++; i == 0 || broken > cuts {
				t.Fatalf("after line %d comes %.40q", last, line)
			}
			continue
		}
		if n <= last {
			t.Fatalf("after line %d comes line %d", last, n)
		}
		last = n
	}
	if a.logCut["app-1"] < cuts*limit/2 {
		t.Errorf("only %d bytes were removed", a.logCut["app-1"])
	}
}
