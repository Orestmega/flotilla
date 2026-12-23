package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

const (
	logPing = 15 * time.Second // keeps idle streams alive in proxies
	// logWriteTimeout ends streams whose client no longer reads but has not
	// closed the connection either (a laptop that went to sleep).
	logWriteTimeout = time.Minute
	// logQueue is how many lines wait for the writer. More lines are sent
	// per packet with a queue than one by one.
	logQueue = 64

	// The history of all instances is collected before it is sent, so that it
	// can be sorted by time. It is complete when nothing arrives for
	// historyQuiet; the other limits are for instances that do not answer,
	// for ones that never stop talking, and for the memory.
	historyQuiet = 100 * time.Millisecond
	historyTalk  = 400 * time.Millisecond
	historyWait  = 2 * time.Second
	historyBytes = 16 << 20
)

// oldTokenError is the answer of an agent that does not know the cluster
// token. Passed on as "unauthorized", it would tell the caller that their own
// session is over.
type oldTokenError struct{ node string }

func (e oldTokenError) Error() string {
	return fmt.Sprintf("the agent on computer %s has an old cluster token; restart it with the current one", e.node)
}

// agentLog asks the agent on node for the log of a pod, with the cluster
// token and, if the agent serves HTTPS, accepting only its own certificate.
func (s *Server) agentLog(ctx context.Context, node *api.Node, pod string, query url.Values) (*http.Response, error) {
	scheme, httpc := "http", s.client
	if fp := node.Status.APICertSHA256; fp != "" {
		scheme, httpc = "https", s.agentClient(fp)
	}
	target := fmt.Sprintf("%s://%s/pods/%s/log?%s", scheme, node.Status.Address, url.PathEscape(pod), query.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if s.opts.AgentToken != nil {
		req.Header.Set("Authorization", "Bearer "+s.opts.AgentToken())
	}
	resp, err := httpc.Do(req)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		_ = resp.Body.Close()
		return nil, oldTokenError{node.Metadata.Name}
	}
	return resp, err
}

// workloadLog returns the handler for the logs of all instances of a
// deployment, daemon set or job as one stream:
//
//	?follow=true  keep sending new lines; instances that appear later join in
//	?tail=N       begin with the last N lines of every instance (default: all)
//	?format=json  one api.LogEntry per line instead of "pod | line"
//
// One stream for all instances matters most for the dashboard: browsers open
// at most six connections to a server, and one is always taken by the watch.
func (s *Server) workloadLog(kind string) http.HandlerFunc {
	ri, _ := api.LookupResource(kind)
	return func(w http.ResponseWriter, r *http.Request) {
		name, obj := r.PathValue("name"), ri.New()
		if err := s.store.Get(kind, name, obj); err != nil {
			writeStoreError(w, err)
			return
		}
		project := api.ProjectOf(obj.GetObjectMeta())
		if !s.authorize(w, r, "get", "pods/log", project) {
			return
		}
		q := r.URL.Query()
		tail := -1
		if t := q.Get("tail"); t != "" {
			n, err := strconv.Atoi(t)
			if err != nil {
				writeError(w, http.StatusBadRequest, "BadRequest", "tail must be a number of lines")
				return
			}
			tail = max(n, -1)
		}
		out := &logWriter{w: w, ctl: http.NewResponseController(w)}
		contentType := "text/plain; charset=utf-8"
		switch q.Get("format") {
		case "", "text":
		case "json":
			out.json = json.NewEncoder(&out.buf)
			out.json.SetEscapeHTML(false)
			contentType = "application/x-ndjson; charset=utf-8"
		default:
			writeError(w, http.StatusBadRequest, "BadRequest", `format must be "text" or "json"`)
			return
		}

		h := w.Header()
		h.Set("Content-Type", contentType)
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		_ = out.ctl.Flush() // the client should know that it is connected even if there are no lines yet

		ctx, cancel := s.whileAllowed(r, "get", "pods/log", project)
		m := &logMerger{
			server: s, kind: kind, name: name, uid: obj.GetObjectMeta().UID,
			follow: q.Get("follow") == "true", tail: tail,
			out: make(chan api.LogEntry, logQueue), sources: map[string]*logSource{},
		}
		m.sync(ctx)
		instances := slices.Clone(m.started)
		go m.run(ctx)
		defer func() {
			cancel()
			for range m.out { // closed when the last goroutine of the merger is done
			}
		}()

		for _, e := range inTimeOrder(m.history(ctx, len(instances)), instances) {
			if out.add(e); out.buf.Len() > 64<<10 && out.flush() != nil {
				return
			}
		}
		ping := time.NewTicker(logPing)
		defer ping.Stop()
		for {
			if out.flush() != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ping.C:
				out.add(api.LogEntry{Event: api.LogPing})
			case e, ok := <-m.out:
				if !ok {
					if ctx.Err() == nil { // nothing is missing, so the client need not come back
						out.add(api.LogEntry{Event: api.LogEnd})
						_ = out.flush()
					}
					return
				}
				out.add(e)
				for range len(m.out) { // send everything that is ready at once
					out.add(<-m.out)
				}
			}
		}
	}
}

// history collects the lines that exist already from all instances. Without
// follow these are all lines there will ever be.
func (m *logMerger) history(ctx context.Context, instances int) []api.LogEntry {
	if instances == 0 {
		return nil
	}
	var past []api.LogEntry
	size, answered := 0, map[string]bool{}
	limit, quiet := time.NewTimer(historyWait), time.NewTimer(historyWait)
	defer limit.Stop()
	defer quiet.Stop()
	if !m.follow { // the end of the logs is the only limit
		limit.Stop()
		quiet.Stop()
	}
	for size < historyBytes {
		select {
		case <-ctx.Done():
			return nil
		case <-limit.C:
			return past
		case <-quiet.C:
			return past
		case e, ok := <-m.out:
			if !ok {
				return past
			}
			past = append(past, e)
			if e.Line != nil {
				size += len(*e.Line)
			}
			if !m.follow {
				continue
			}
			if !answered[e.Pod] {
				answered[e.Pod] = true
				if len(answered) == instances {
					limit.Reset(historyTalk)
				}
			}
			if len(answered) >= instances {
				quiet.Reset(historyQuiet)
			}
		}
	}
	return past
}

// logWriter formats log entries and sends them to the client in batches.
type logWriter struct {
	w    http.ResponseWriter
	ctl  *http.ResponseController
	json *json.Encoder // writes to buf; nil for plain text
	buf  bytes.Buffer
}

func (lw *logWriter) add(e api.LogEntry) {
	switch {
	case e.Line == nil && e.Event == "": // only for history: nothing was written yet
	case lw.json != nil:
		_ = lw.json.Encode(e)
	case e.Line != nil:
		fmt.Fprintf(&lw.buf, "%s | %s\n", e.Pod, *e.Line)
	case e.Event == api.LogError:
		fmt.Fprintf(&lw.buf, "%s | [flotilla] cannot read the log: %s\n", e.Pod, e.Message)
	}
}

func (lw *logWriter) flush() error {
	if lw.buf.Len() == 0 {
		return nil
	}
	_ = lw.ctl.SetWriteDeadline(time.Now().Add(logWriteTimeout))
	_, err := lw.w.Write(lw.buf.Bytes())
	lw.buf.Reset()
	if err == nil {
		err = lw.ctl.Flush()
	}
	_ = lw.ctl.SetWriteDeadline(time.Time{}) // waiting for the next line may take longer
	return err
}
