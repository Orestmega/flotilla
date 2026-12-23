package events

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// clock makes a recorder's time move by one second per event.
func clock(r *Recorder) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	r.now = func() time.Time { now = now.Add(time.Second); return now }
}

func names(r *Recorder) []string {
	var out []string
	for _, e := range r.List("", "") {
		out = append(out, e.Metadata.Name)
	}
	return out
}

func TestRepeatedEventsAreFolded(t *testing.T) {
	r := NewRecorder(10)
	clock(r)
	r.Eventf(api.KindPod, "web-1", api.EventWarning, "Unhealthy", "probe failed")
	r.Eventf(api.KindPod, "web-1", api.EventNormal, "Started", "started")
	r.Eventf(api.KindPod, "web-1", api.EventWarning, "Unhealthy", "probe failed")
	// Events posted without a type are "Normal" and fold as well.
	untyped := api.Event{InvolvedObject: api.ObjectReference{Kind: api.KindPod, Name: "web-1"}, Reason: "Started", Message: "started"}
	r.Add(untyped)

	list := r.List(api.KindPod, "web-1")
	if len(list) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(list), list)
	}
	for _, e := range list {
		if e.Count != 2 || !e.LastTimestamp.After(e.FirstTimestamp) {
			t.Errorf("%s: count %d, first %v, last %v; want a repeated event", e.Reason, e.Count, e.FirstTimestamp, e.LastTimestamp)
		}
	}
	if list[1].Reason != "Started" {
		t.Errorf("the event that repeated last must be the newest, got %s", list[1].Reason)
	}
}

// An app that keeps crashing used to fill the list with its starts, because
// each of them has another process id.
func TestStartsOfAnInstanceAreFolded(t *testing.T) {
	r := NewRecorder(10)
	clock(r)
	for pid := 1; pid <= 3; pid++ {
		r.Eventf(api.KindPod, "web-1", api.EventNormal, "Started", "Started process (pid %d)", pid)
		r.Eventf(api.KindPod, "web-1", api.EventWarning, "BackOff", "Process exited, restarting in %ds", pid)
	}
	r.Eventf(api.KindPod, "web-2", api.EventNormal, "Started", "Started process (pid 4)")

	list := r.List("", "")
	if len(list) != 5 { // the pause gets longer each time, so those are different news
		t.Fatalf("got %d events, want 5: %+v", len(list), list)
	}
	if e := list[2]; e.Reason != "Started" || e.Count != 3 || e.Message != "Started process (pid 3)" {
		t.Errorf("got %s ×%d %q, want one entry that names the newest process", e.Reason, e.Count, e.Message)
	}
}

func TestEventsSurviveARestart(t *testing.T) {
	dir := t.TempDir()
	r := Open(dir, 100, quiet)
	clock(r)
	r.Eventf(api.KindPod, "web-1", api.EventNormal, "Scheduled", "assigned to %s", "ноутбук")
	r.Eventf(api.KindPod, "web-1", api.EventWarning, "Unhealthy", "probe failed")
	r.Eventf(api.KindPod, "web-1", api.EventWarning, "Unhealthy", "probe failed")
	want := r.List("", "")
	r.Save()

	r2 := Open(dir, 100, quiet)
	if got := r2.List("", ""); !reflect.DeepEqual(got, want) {
		t.Fatalf("after a restart:\n%+v\nwant\n%+v", got, want)
	}

	// Numbering continues, so names stay unique, and a repeat still folds
	// into the event from before the restart.
	r2.Eventf(api.KindPod, "web-1", api.EventNormal, "Killing", "stopping")
	r2.Eventf(api.KindPod, "web-1", api.EventWarning, "Unhealthy", "probe failed")
	seen := map[string]bool{}
	for _, e := range r2.List("", "") {
		if seen[e.Metadata.Name] {
			t.Errorf("two events are called %s", e.Metadata.Name)
		}
		seen[e.Metadata.Name] = true
		if e.Reason == "Unhealthy" && e.Count != 3 {
			t.Errorf("count = %d, want 3", e.Count)
		}
	}
	if len(seen) != 3 {
		t.Errorf("got %d events, want 3", len(seen))
	}
}

func TestLoadedEventsDoNotCallHooks(t *testing.T) {
	dir := t.TempDir()
	r := Open(dir, 100, quiet)
	r.Eventf(api.KindPod, "web-1", api.EventWarning, "BackOff", "crashed")
	r.Save()

	r2 := Open(dir, 100, quiet)
	var calls []string
	r2.OnEvent(func(e api.Event) { calls = append(calls, e.Reason) })
	r2.Eventf(api.KindPod, "web-2", api.EventNormal, "Started", "started")
	if !reflect.DeepEqual(calls, []string{"Started"}) {
		t.Fatalf("hooks called for %v; an old crash must not be notified again", calls)
	}
}

func TestDamagedFileStartsEmpty(t *testing.T) {
	for name, content := range map[string]string{
		"cut off":  `{"seq":2,"events":[{"kind":"Event","metadata":{"na`,
		"garbage":  "\x00\x00\x00\x00",
		"empty":    "",
		"not ours": `[1,2,3]`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, FileName)
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			var logged bytes.Buffer
			r := Open(dir, 100, slog.New(slog.NewTextHandler(&logged, nil)))
			if n := len(r.List("", "")); n != 0 {
				t.Fatalf("%d events from a damaged file", n)
			}
			if !strings.Contains(logged.String(), "level=WARN") || !strings.Contains(logged.String(), FileName) {
				t.Errorf("want a warning naming the file, got %q", logged.String())
			}
			// It keeps working and repairs the file.
			r.Eventf(api.KindPod, "web-1", api.EventNormal, "Started", "started")
			r.Save()
			if n := len(Open(dir, 100, quiet).List("", "")); n != 1 {
				t.Errorf("%d events after the next save, want 1", n)
			}
		})
	}
}

func TestFirstStartIsSilent(t *testing.T) {
	var logged bytes.Buffer
	dir := t.TempDir()
	r := Open(dir, 100, slog.New(slog.NewTextHandler(&logged, nil)))
	r.Save()
	if logged.Len() > 0 {
		t.Errorf("logged %q", logged.String())
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); err == nil {
		t.Error("nothing was recorded, so nothing should have been written")
	}
}

func TestOldestEventsAreTrimmed(t *testing.T) {
	dir := t.TempDir()
	r := Open(dir, 5, quiet)
	for i := range 8 {
		r.Eventf(api.KindPod, fmt.Sprintf("p%d", i), api.EventNormal, "Started", "started")
	}
	want := []string{"p3.4", "p4.5", "p5.6", "p6.7", "p7.8"}
	if got := names(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	r.Save()

	// A smaller log keeps the newest of the saved events.
	if got := names(Open(dir, 2, quiet)); !reflect.DeepEqual(got, want[3:]) {
		t.Fatalf("events = %v, want %v", got, want[3:])
	}
}

func TestSaveWritesOnlyChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	r := Open(dir, 100, quiet)
	r.Eventf(api.KindPod, "web-1", api.EventNormal, "Started", "started")
	r.Save()
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, %v; events may name private things, want 0600", st.Mode(), err)
		}
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	r.Save()
	if _, err := os.Stat(path); err == nil {
		t.Error("saved again although nothing changed")
	}
	r.Eventf(api.KindPod, "web-1", api.EventNormal, "Started", "started") // only a count changes
	r.Save()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("a repeated event was not saved: %v", err)
	}
}

func TestFailedSaveIsRetried(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	var logged bytes.Buffer
	r := Open(dir, 100, slog.New(slog.NewTextHandler(&logged, nil))) // the directory does not exist
	r.Eventf(api.KindPod, "web-1", api.EventNormal, "Started", "started")
	r.Save()
	r.Save()
	if n := strings.Count(logged.String(), "cannot save"); n != 1 {
		t.Errorf("a failing disk was logged %d times, want once: %s", n, logged.String())
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r.Save()
	if n := len(Open(dir, 100, quiet).List("", "")); n != 1 {
		t.Errorf("%d events saved after the disk came back, want 1", n)
	}
}

// Saving happens while agents and controllers keep recording.
func TestSaveWhileRecording(t *testing.T) {
	dir := t.TempDir()
	r := Open(dir, 50, quiet)
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				r.Eventf(api.KindPod, fmt.Sprintf("p%d", w), api.EventNormal, "Tick", "tick %d", i%60)
			}
		}()
	}
	for range 5 {
		r.Save()
	}
	wg.Wait()
	r.Save()
	if got, want := names(Open(dir, 50, quiet)), names(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %v\nwant  %v", got, want)
	}
}
