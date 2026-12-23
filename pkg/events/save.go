package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/Orestmega/flotilla/internal/atomicfile"
	"github.com/Orestmega/flotilla/pkg/api"
)

const (
	// FileName is the saved event log inside the data directory.
	FileName = "events.json"

	// saveEvery is how much of the log a crash can lose.
	saveEvery = 5 * time.Second
)

// savedLog is the content of the file.
type savedLog struct {
	// Seq is the number of the newest event. Names of events contain it, so
	// counting continues where it stopped.
	Seq    uint64       `json:"seq"`
	Events []*api.Event `json:"events"`
}

// Open returns a recorder that continues with the events saved in dataDir.
// Hooks are not called for them: whoever wanted to know was told when they
// happened. Run and Save write new events back.
//
// Old events are never worth refusing to start the cluster for, so a file
// that cannot be read is only logged, and replaced by the next save.
func Open(dataDir string, capacity int, log *slog.Logger) *Recorder {
	r := NewRecorder(capacity)
	r.path, r.log = filepath.Join(dataDir, FileName), log
	if err := r.load(); err != nil {
		log.Warn("cannot read the saved events, starting with an empty event log", "error", err)
	}
	return r
}

func (r *Recorder) load() error {
	b, err := os.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // first start
	}
	if err != nil {
		return err
	}
	var saved savedLog
	if err := json.Unmarshal(b, &saved); err != nil {
		return fmt.Errorf("parse %s: %w", r.path, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq = saved.Seq
	for _, e := range saved.Events {
		if e != nil {
			r.items = append(r.items, e)
		}
	}
	r.trim() // the capacity may have been larger before
	return nil
}

// Run saves the events every few seconds until ctx is done. Call Save
// afterwards to keep what was recorded while everything was stopping.
func (r *Recorder) Run(ctx context.Context) {
	t := time.NewTicker(saveEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Save()
		}
	}
}

// Save writes the events to disk if there is anything new. A failure (say,
// a full disk) is logged once and the next call tries again.
//
// It rewrites the whole file instead of appending to it like the audit log
// does: recording an event often only raises the count of an older one, and
// the log is bounded, so the file stays small.
func (r *Recorder) Save() {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	if r.path == "" {
		return
	}
	saved, changed := r.snapshot()
	if !changed {
		return
	}
	b, err := json.Marshal(saved)
	if err == nil {
		err = atomicfile.Write(r.path, b, 0o600)
	}
	if err != nil {
		r.mu.Lock()
		r.changed = true
		r.mu.Unlock()
		if !r.saveFailed {
			r.log.Warn("cannot save the event log, will keep trying", "error", err)
		}
	}
	r.saveFailed = err != nil
}

// snapshot copies the events, so that encoding and writing them does not
// hold up anyone who records an event.
func (r *Recorder) snapshot() (saved savedLog, changed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.changed {
		return savedLog{}, false
	}
	r.changed = false
	copies := make([]api.Event, len(r.items))
	saved = savedLog{Seq: r.seq, Events: make([]*api.Event, len(r.items))}
	for i, e := range r.items {
		copies[i] = *e
		saved.Events[i] = &copies[i]
	}
	return saved, true
}
