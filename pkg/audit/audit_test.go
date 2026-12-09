package audit

import (
	"os"
	"path/filepath"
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
	big := make([]byte, 4096)
	for i := range big {
		big[i] = 'x'
	}
	for i := 0; i < maxFileSize/4096+50; i++ {
		l.Record(Entry{User: "u", Action: "update", Detail: string(big), Time: time.Now()})
	}
	st, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() > maxFileSize {
		t.Fatalf("file not trimmed: %d bytes", st.Size())
	}
}
