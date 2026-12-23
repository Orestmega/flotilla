// Package events keeps a bounded log of cluster events such as "Scheduled",
// "Started" or "Unhealthy" – the equivalent of `kubectl get events`.
//
// Events live in memory, where they are recorded and queried, and are saved
// to a file every few seconds (see Open), so the log survives a restart.
package events

import (
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

// Recorder stores the most recent events. Repeated events are folded into
// one entry with an increasing count.
type Recorder struct {
	mu       sync.Mutex
	items    []*api.Event
	capacity int
	seq      uint64
	now      func() time.Time
	source   string
	hooks    []func(api.Event)
	changed  bool // something was recorded since the last save

	// Keeping the events on disk, see Open.
	path       string // empty: memory only
	log        *slog.Logger
	saveMu     sync.Mutex // one save at a time, so an older state never wins
	saveFailed bool       // guarded by saveMu
}

// OnEvent registers a function called (in the recorder's goroutine, so it
// must not block) for every recorded or repeated event.
func (r *Recorder) OnEvent(fn func(api.Event)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hooks = append(r.hooks, fn)
}

// NewRecorder creates a recorder keeping at most capacity events in memory
// only. Open returns one that also saves them.
func NewRecorder(capacity int) *Recorder {
	if capacity <= 0 {
		capacity = 1000
	}
	return &Recorder{capacity: capacity, now: time.Now, source: "control-plane"}
}

// Eventf records an event about an object.
func (r *Recorder) Eventf(kind, name, typ, reason, format string, args ...any) {
	r.Add(api.Event{
		InvolvedObject: api.ObjectReference{Kind: kind, Name: name},
		Type:           typ,
		Reason:         reason,
		Message:        fmt.Sprintf(format, args...),
		Source:         r.source,
	})
}

// Add records an event (e.g. one posted by an agent).
func (r *Recorder) Add(ev api.Event) {
	if r == nil {
		return
	}
	r.mu.Lock()
	var fired api.Event
	defer func() {
		hooks := r.hooks
		r.mu.Unlock()
		for _, h := range hooks {
			h(fired)
		}
	}()
	now := r.now().UTC()
	r.changed = true
	if ev.Type == "" {
		ev.Type = api.EventNormal
	}

	// Fold into a recent event that said the same.
	for i := len(r.items) - 1; i >= 0 && i >= len(r.items)-50; i-- {
		e := r.items[i]
		if isRepeat(e, &ev) {
			e.Count++
			e.LastTimestamp = now
			e.Message = ev.Message
			// move to the end so the list stays ordered by last timestamp
			r.items = append(append(r.items[:i:i], r.items[i+1:]...), e)
			fired = *e
			return
		}
	}

	r.seq++
	ev.TypeMeta = api.TypeMeta{Kind: api.KindEvent, APIVersion: api.APIVersion}
	ev.Metadata = api.ObjectMeta{
		Name:              fmt.Sprintf("%s.%d", ev.InvolvedObject.Name, r.seq),
		CreationTimestamp: now,
	}
	ev.Count = 1
	ev.FirstTimestamp, ev.LastTimestamp = now, now
	r.items = append(r.items, &ev)
	fired = ev
	r.trim()
}

// isRepeat reports whether b is the same news as a.
func isRepeat(a, b *api.Event) bool {
	if a.InvolvedObject != b.InvolvedObject || a.Reason != b.Reason || a.Type != b.Type {
		return false
	}
	// Every start of an instance names another process. One entry for each
	// would let an app that keeps crashing push all other events out.
	return a.Message == b.Message || a.Reason == "Started"
}

// trim drops the oldest events beyond the capacity. Must hold r.mu.
func (r *Recorder) trim() {
	if len(r.items) > r.capacity {
		r.items = append([]*api.Event(nil), r.items[len(r.items)-r.capacity:]...)
	}
}

// List returns events, optionally filtered by object kind and name, oldest first.
func (r *Recorder) List(kind, name string) []api.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]api.Event, 0, len(r.items))
	for _, e := range r.items {
		if kind != "" && e.InvolvedObject.Kind != kind {
			continue
		}
		if name != "" && e.InvolvedObject.Name != name {
			continue
		}
		out = append(out, *e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastTimestamp.Before(out[j].LastTimestamp) })
	return out
}
