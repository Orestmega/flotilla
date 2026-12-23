// Package audit keeps the record of who did what through the API, like the
// Kubernetes audit log. Events (package events) describe what happened to
// objects; the audit log describes the people and tokens behind changes,
// including attempts their role did not allow.
//
// Entries are appended to audit.log (one JSON object per line) in the data
// directory, so they survive restarts. The newest entries are also kept in
// memory for fast queries; the file is trimmed when it grows too large.
package audit

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/internal/text"
)

const (
	// FileName is the audit log inside the data directory.
	FileName = "audit.log"

	keepInMemory = 5000
	maxFileSize  = 8 << 20 // trimmed to the newest entries beyond this
)

// Entry is one recorded action.
type Entry struct {
	Time     time.Time `json:"time"`
	UserKind string    `json:"userKind"` // User, ServiceAccount, System or "" (not signed in)
	User     string    `json:"user"`
	Action   string    `json:"action"` // create, update, delete, scale, rollback, restart, login, ...
	Resource string    `json:"resource"`
	Name     string    `json:"name,omitempty"`
	Project  string    `json:"project,omitempty"`
	Detail   string    `json:"detail,omitempty"` // e.g. "replicas: 2 → 3"
	Code     int       `json:"code"`             // HTTP status of the request
	Allowed  bool      `json:"allowed"`          // false when the role did not allow it
	IP       string    `json:"ip,omitempty"`

	parts []Entry
}

// AddPart notes what a request that changes many objects did to one of
// them. It does nothing if the request is not being recorded (e is nil).
func (e *Entry) AddPart(p Entry) {
	if e != nil {
		e.parts = append(e.parts, p)
	}
}

// Parts returns an entry for every object noted with AddPart.
func (e *Entry) Parts() []Entry {
	out := make([]Entry, len(e.parts))
	for i, p := range e.parts {
		p.UserKind, p.User, p.Action, p.IP = e.UserKind, e.User, e.Action, e.IP
		out[i] = p
	}
	return out
}

// limit shortens the texts callers can choose. The log has a maximum size,
// so a few requests with huge names could push everything else out of it.
func (e *Entry) limit() {
	for _, s := range []*string{&e.User, &e.Action, &e.Resource, &e.Name, &e.Project} {
		*s = text.Shorten(*s, 253) // the longest valid name
	}
	e.Detail = text.Shorten(e.Detail, 1000)
}

// Log is the audit log.
type Log struct {
	path   string
	mu     sync.Mutex
	recent []Entry
	file   *os.File
	size   int64
}

// Open loads the newest entries of dataDir/audit.log and opens it for appending.
func Open(dataDir string) (*Log, error) {
	l := &Log{path: filepath.Join(dataDir, FileName)}
	if f, err := os.Open(l.path); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			var e Entry
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				l.remember(e)
			}
		}
		_ = f.Close()
	}
	if err := l.reopen(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Log) reopen() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	l.file, l.size = f, st.Size()
	return nil
}

func (l *Log) remember(e Entry) {
	l.recent = append(l.recent, e)
	if len(l.recent) > keepInMemory {
		l.recent = append(l.recent[:0:0], l.recent[len(l.recent)-keepInMemory:]...)
	}
}

// Record appends an entry.
func (l *Log) Record(e Entry) {
	if l == nil {
		return
	}
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	e.limit()
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.remember(e)
	if l.file == nil {
		return
	}
	n, _ := l.file.Write(append(b, '\n'))
	l.size += int64(n)
	if l.size > maxFileSize {
		l.trim()
	}
}

// trim rewrites the file with the newest entries that fit in half the
// size limit. Must hold l.mu.
func (l *Log) trim() {
	_ = l.file.Close()
	var lines [][]byte
	size := 0
	for i := len(l.recent) - 1; i >= 0; i-- {
		b, _ := json.Marshal(l.recent[i])
		if size+len(b)+1 > maxFileSize/2 {
			break
		}
		size += len(b) + 1
		lines = append(lines, b)
	}
	tmp := l.path + ".tmp"
	if f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
		w := bufio.NewWriter(f)
		for i := len(lines) - 1; i >= 0; i-- {
			_, _ = w.Write(append(lines[i], '\n'))
		}
		_ = w.Flush()
		_ = f.Close()
		_ = os.Rename(tmp, l.path)
	}
	if err := l.reopen(); err != nil {
		l.file = nil
	}
}

// Close closes the file.
func (l *Log) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

// Query selects entries; empty fields match everything.
type Query struct {
	User     string
	Resource string
	Name     string
	Limit    int
	// Visible decides whether the caller may see an entry (nil = all).
	Visible func(Entry) bool
}

// List returns matching entries, newest first.
func (l *Log) List(q Query) []Entry {
	if l == nil {
		return []Entry{}
	}
	if q.Limit <= 0 || q.Limit > keepInMemory {
		q.Limit = 500
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Entry{}
	for i := len(l.recent) - 1; i >= 0 && len(out) < q.Limit; i-- {
		e := l.recent[i]
		if (q.User != "" && e.User != q.User) || (q.Resource != "" && e.Resource != q.Resource) ||
			(q.Name != "" && e.Name != q.Name) {
			continue
		}
		if q.Visible != nil && !q.Visible(e) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ---------------------------------------------------------------- request notes

type ctxKey struct{}

// WithEntry returns a context in which handlers can add to the entry that
// will be recorded for the request.
func WithEntry(ctx context.Context, e *Entry) context.Context {
	return context.WithValue(ctx, ctxKey{}, e)
}

// From returns the entry being recorded for a request (nil if none), so a
// handler can fill in details such as what changed.
func From(ctx context.Context) *Entry {
	e, _ := ctx.Value(ctxKey{}).(*Entry)
	return e
}
