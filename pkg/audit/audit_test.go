package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRecordListAndReload(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	l.Record(Entry{User: "olena", Action: "update", Resource: "deployments", Name: "web", Allowed: true})
	l.Record(Entry{User: "dev", Action: "delete", Resource: "nodes", Name: "pc", Allowed: false})
	l.Record(Entry{User: "olena", Action: "scale", Resource: "deployments", Name: "web-2", Allowed: true})

	if got := l.List(Query{}); len(got) != 3 || got[0].Name != "web-2" {
		t.Fatalf("newest first: %+v", got)
	}
	if got := l.List(Query{User: "dev"}); len(got) != 1 || got[0].Allowed {
		t.Fatalf("by user: %+v", got)
	}
	if got := l.List(Query{Resource: "deployments", Name: "web"}); len(got) != 1 {
		t.Fatalf("by object: %+v", got)
	}
	if got := l.List(Query{Limit: 1}); len(got) != 1 {
		t.Fatalf("limit: %d", len(got))
	}
	_ = l.Close()

	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got := again.List(Query{}); len(got) != 3 || got[2].Time.IsZero() {
		t.Fatalf("entries must survive a restart: %+v", got)
	}
}

func TestTrim(t *testing.T) {
	dir := t.TempDir()
	l, _ := Open(dir)
	defer l.Close()
	detail := strings.Repeat("x", 1000)
	for range maxFileSize/len(detail) + 50 {
		l.Record(Entry{User: "u", Action: "update", Detail: detail, Time: time.Now()})
	}
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > maxFileSize || len(b) < maxFileSize/3 {
		t.Errorf("the file has %d bytes", len(b))
	}
	for line := range strings.Lines(string(b)) {
		if !json.Valid([]byte(line)) {
			t.Fatalf("broken line %.80q", line)
		}
	}
}

// On Windows a file cannot be replaced while another program has it open.
func TestTrimWaitsForOtherPrograms(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat(`{"name":"old"}`+"\n", maxFileSize/15)
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	l := reopened(t, dir)
	other, err := os.Open(l.path)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		l.Record(Entry{Name: "new"})
	}
	_ = other.Close()
	if runtime.GOOS == "windows" && l.trimAt <= l.size {
		t.Errorf("tries again at %d bytes, the file has %d", l.trimAt, l.size)
	}
	if got := names(l); !strings.HasPrefix(got, "new new ") {
		t.Errorf("newest entries: %.40q", got)
	}
	if b, err := os.ReadFile(l.path); err != nil || strings.Count(string(b), "new") != 20 {
		t.Errorf("entries were lost while the file was open: %v", err)
	}
}

func reopened(t *testing.T, dir string) *Log {
	t.Helper()
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func names(l *Log) string {
	var out []string
	for _, e := range l.List(Query{}) {
		out = append(out, e.Name)
	}
	return strings.Join(out, " ")
}

// A crash or a full disk can cut the last line in half. The next entry must
// not become part of it.
func TestEntryAfterATornLineSurvives(t *testing.T) {
	dir := t.TempDir()
	const torn = `{"time":"2026-12-24T10:00:00Z","name":"one"}` + "\n" + `{"time":"2026-12-24T10:00:01Z","na`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(torn), 0o600); err != nil {
		t.Fatal(err)
	}
	l := reopened(t, dir)
	l.Record(Entry{Name: "two"})
	_ = l.Close()
	if got := names(reopened(t, dir)); got != "two one" {
		t.Errorf("after a restart: %q", got)
	}
}

// Version 0.1.0 did not limit the length of an entry.
func TestLongLineDoesNotHideWhatFollows(t *testing.T) {
	dir := t.TempDir()
	content := `{"name":"one"}` + "\n" + `{"name":"` + strings.Repeat("x", 2<<20) + `"}` + "\n" + `{"name":"three"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := names(reopened(t, dir)); !strings.HasPrefix(got, "three ") || !strings.HasSuffix(got, " one") || len(got) > 300 {
		t.Errorf("got %.100q", got)
	}
}

// flotilla reads the log when it starts, so a full one must not take long.
func TestFullLogLoadsQuickly(t *testing.T) {
	dir := t.TempDir()
	line := `{"time":"2026-12-24T10:00:00Z","userKind":"User","user":"olena","action":"scale","resource":"deployments","name":"web","detail":"replicas: 2 → 3","code":200,"allowed":true,"ip":"127.0.0.1"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(strings.Repeat(line, maxFileSize/len(line))), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	l := reopened(t, dir)
	// A tenth of a second is normal. The limit leaves room for a slow
	// computer that also looks for data races.
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("opening took %v", d)
	}
	if n := len(l.List(Query{Limit: keepInMemory})); n != keepInMemory {
		t.Errorf("%d entries in memory", n)
	}
}
