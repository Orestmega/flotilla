package apiserver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/store"
)

const (
	// logResync is how often the set of instances is checked without a
	// change event, in case one was missed.
	logResync = 10 * time.Second
	// A log that cannot be read is tried again after logRetryMin, then less
	// and less often. The first retries are quick because the usual reason is
	// an instance that has not written its first line yet.
	logRetryMin = 500 * time.Millisecond
	logRetryMax = 5 * time.Second
	// logOpenTimeout limits connecting to an agent: a computer that is
	// switched off does not refuse connections, it just never answers.
	logOpenTimeout = 10 * time.Second
	// logDrain is how long an agent has to stay silent after its instance has
	// ended before we stop listening. Agents look for new output every 250 ms.
	logDrain = 750 * time.Millisecond
	// logResumeLines is how many lines are remembered per instance to find
	// the right place again after a lost connection.
	logResumeLines = 1000
	// maxLogLine cuts absurdly long lines (binary output without a line
	// break) so that they cannot fill the memory.
	maxLogLine = 256 << 10
)

// errNoLog means that an instance has not written anything yet.
var errNoLog = errors.New("no log yet")

// logMerger reads the logs of all instances of a workload and passes them on
// as one stream of whole lines:
//
//	agent ── logSource ──┐
//	agent ── logSource ──┼── out ── one writer ── client
//	agent ── logSource ──┘
//
// Every instance has goroutines of its own because reading from an agent
// blocks. They wait until the writer takes their line, so a slow client slows
// the agents down instead of filling the memory here. And they give up when
// the context of the request ends, so none of them outlives the client.
type logMerger struct {
	server *Server
	kind   string // the workload: deployment, daemon set or job
	name   string
	uid    string
	follow bool
	tail   int // lines of history per instance, -1 = all

	out     chan api.LogEntry
	sources map[string]*logSource // by pod UID, only used by sync
	started []string              // the names of all instances so far, the oldest first
	joined  bool                  // the instances that existed at the start are known
	wg      sync.WaitGroup
}

// run keeps the set of instances up to date and closes out when there is
// nothing left to read: after the end of all logs or, when following, once the
// workload cannot produce output any more.
func (m *logMerger) run(ctx context.Context) {
	if m.follow {
		loop, stop := context.WithCancel(ctx)
		controller.RunLoop(loop, m.server.store, []string{api.KindPod, m.kind}, logResync, func(context.Context) {
			// The sources get ctx and not loop: after stop they still have to
			// send the end of their logs.
			if !m.sync(ctx) {
				stop()
			}
		})
		stop()
	}
	m.wg.Wait()
	close(m.out)
}

// sync compares the instances in the store with the ones being read: new ones
// are started, finished and deleted ones are told that they are over. It
// reports whether the workload can still produce output.
func (m *logMerger) sync(ctx context.Context) bool {
	owns, open, err := m.membership()
	if err != nil {
		return true // e.g. the server is shutting down, which ends ctx as well
	}
	pods, err := store.List[api.Pod](m.server.store)
	if err != nil {
		return true
	}
	sort.Slice(pods, func(i, j int) bool {
		a, b := &pods[i].Metadata, &pods[j].Metadata
		if !a.CreationTimestamp.Equal(b.CreationTimestamp) {
			return a.CreationTimestamp.Before(b.CreationTimestamp)
		}
		return a.Name < b.Name
	})
	present := map[string]bool{}
	for _, p := range pods {
		src := m.sources[p.Metadata.UID]
		if src == nil {
			if !owns(p) {
				continue
			}
			if p.Spec.NodeName == "" { // no computer yet, so no log either
				open = open || !p.IsTerminal()
				continue
			}
			src = m.start(ctx, p)
		}
		present[p.Metadata.UID] = true
		if p.IsTerminal() {
			src.end(string(p.Status.Phase))
		} else {
			open = true
		}
	}
	for uid, src := range m.sources {
		if !present[uid] {
			src.end(api.LogDeleted)
			delete(m.sources, uid)
		}
	}
	m.joined = true
	return open
}

// membership returns a test for the pods of the workload and whether it can
// still create new ones.
func (m *logMerger) membership() (owns func(*api.Pod) bool, open bool, err error) {
	ri, _ := api.LookupResource(m.kind)
	obj := ri.New()
	switch err := m.server.store.Get(m.kind, m.name, obj); {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return nil, false, err
	case obj.GetObjectMeta().UID == m.uid: // not a new one with the same name
		job, isJob := obj.(*api.Job)
		open = !isJob || !job.Finished()
	}

	kind, owners := m.kind, map[string]bool{m.uid: true}
	if m.kind == api.KindDeployment { // owns its pods through replica sets
		sets, err := store.List[api.ReplicaSet](m.server.store)
		if err != nil {
			return nil, false, err
		}
		kind, owners = api.KindReplicaSet, map[string]bool{}
		for _, rs := range sets {
			if ref := rs.Metadata.Owner(api.KindDeployment); ref != nil && ref.UID == m.uid {
				owners[rs.Metadata.UID] = true
			}
		}
	}
	return func(p *api.Pod) bool {
		ref := p.Metadata.Owner(kind)
		return ref != nil && owners[ref.UID]
	}, open, nil
}

// start begins to read the log of an instance.
func (m *logMerger) start(ctx context.Context, p *api.Pod) *logSource {
	src := &logSource{m: m, pod: p.Metadata.Name, node: p.Spec.NodeName, tail: m.tail, over: make(chan struct{})}
	if m.joined {
		src.tail = -1 // it appeared while we were following: all its lines are new
	}
	m.sources[p.Metadata.UID] = src
	m.started = append(m.started, p.Metadata.Name)
	m.wg.Go(func() { src.run(ctx) })
	return src
}

// send hands an entry to the writer. It returns false when the client is gone.
func (m *logMerger) send(ctx context.Context, e api.LogEntry) bool {
	select {
	case m.out <- e:
		return true
	case <-ctx.Done():
		return false
	}
}

// logSource reads the log of one instance.
type logSource struct {
	m    *logMerger
	pod  string
	node string
	tail int // lines of history to begin with, -1 = all

	over chan struct{} // closed when the instance will not write any more
	why  string        // its final phase or LogDeleted; set before over is closed

	sent    sentLines
	started bool   // LogStart was sent
	problem string // the last LogError sent, until the log can be read again
}

// end tells the source that its instance is over. Only sync calls it.
func (l *logSource) end(why string) {
	if l.why == "" {
		l.why = why
		close(l.over)
	}
}

func (l *logSource) isOver() bool {
	select {
	case <-l.over:
		return true
	default:
		return false
	}
}

// run sends the log until the instance is over (or, without follow, once). It
// survives lost connections, agents that restart and logs that do not exist yet.
func (l *logSource) run(ctx context.Context) {
	wait := logRetryMin
	for {
		// The log of an instance that is over is complete, so it is read to
		// its end instead of being followed.
		last := !l.m.follow || l.isOver()
		opened, err := l.copy(ctx, !last)
		if ctx.Err() != nil {
			return
		}
		if err != nil && (last || !opened) {
			l.report(ctx, err)
		}
		if err == nil || last {
			end := api.LogEntry{Pod: l.pod, Event: api.LogEnd}
			if l.isOver() {
				end.Message = l.why
			}
			l.m.send(ctx, end)
			return
		}
		if opened {
			wait = logRetryMin
		}
		select {
		case <-ctx.Done():
			return
		case <-l.over:
		case <-time.After(wait):
			wait = min(wait*2, logRetryMax)
		}
	}
}

// report tells the client why there are no lines, once per reason.
func (l *logSource) report(ctx context.Context, err error) {
	if errors.Is(err, errNoLog) {
		l.tail = -1 // whatever it writes from now on is new
		if !l.started {
			// Not worth an event, but history must not wait for this one.
			l.m.send(ctx, api.LogEntry{Pod: l.pod})
		}
		return
	}
	if msg := err.Error(); msg != l.problem {
		l.problem = msg
		l.m.send(ctx, api.LogEntry{Pod: l.pod, Event: api.LogError, Message: msg})
	}
}

// copy opens the log once and sends its new lines. It returns nil at the end
// of the log, which with follow means that the instance is over. After any
// error there may be more to read.
func (l *logSource) copy(ctx context.Context, follow bool) (opened bool, err error) {
	conn, hangUp := context.WithCancelCause(ctx)
	defer hangUp(nil)
	impatient := time.AfterFunc(logOpenTimeout, func() { hangUp(errors.New("no answer")) })
	body, err := l.open(conn, follow)
	impatient.Stop()
	if err != nil {
		return false, err
	}
	defer body.Close()
	if !l.started || l.problem != "" {
		l.started, l.problem = true, ""
		l.m.send(ctx, api.LogEntry{Pod: l.pod, Event: api.LogStart})
	}
	l.sent.reopened()

	var (
		lines   = make(chan string)
		rest    string // an unfinished last line
		readErr error
	)
	go func() {
		defer close(lines)
		rest, readErr = readLines(body, func(line string) bool {
			select {
			case lines <- line:
				return true
			case <-ctx.Done():
				return false
			}
		})
	}()

	// An agent never ends a stream that follows, because it does not know
	// whether more will come. We do: when the instance is over, we listen
	// until the agent has nothing left to send and then hang up.
	over, drained := l.over, false
	if !follow {
		over = nil
	}
	quiet := time.NewTimer(logDrain)
	quiet.Stop()
	for reading := true; reading; {
		select {
		case line, ok := <-lines:
			reading = ok
			if ok {
				l.line(ctx, line)
				if follow && over == nil {
					quiet.Reset(logDrain)
				}
			}
		case <-over:
			over = nil
			quiet.Reset(logDrain)
		case <-quiet.C:
			drained = true
			hangUp(nil) // makes readLines return
		}
	}
	switch {
	case ctx.Err() != nil:
		return true, ctx.Err()
	case drained, !follow && errors.Is(readErr, io.EOF):
		if rest != "" { // the program ended without a line break
			l.line(ctx, rest)
		}
		return true, nil
	case errors.Is(readErr, io.EOF):
		return true, io.ErrUnexpectedEOF
	default:
		return true, readErr
	}
}

// open asks the agent for the log.
func (l *logSource) open(ctx context.Context, follow bool) (io.ReadCloser, error) {
	node, err := store.Get[api.Node](l.m.server.store, l.node)
	if err != nil {
		return nil, err
	}
	if node.Status.Address == "" || !node.IsReady() {
		return nil, fmt.Errorf("node %s is not reachable", l.node)
	}
	q := url.Values{"follow": {strconv.FormatBool(follow)}}
	if n := l.history(); n >= 0 {
		q.Set("tail", strconv.Itoa(n))
	}
	resp, err := l.m.server.agentLog(ctx, node, l.pod, q)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		if refused := (oldTokenError{}); errors.As(err, &refused) {
			return nil, refused
		}
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			err = ue.Err // the reason is enough, without the agent's URL
		}
		return nil, fmt.Errorf("node %s is not reachable: %w", l.node, err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp.Body, nil
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errNoLog
	}
	return nil, fmt.Errorf("the agent on node %s answered %s", l.node, resp.Status)
}

// history returns how many old lines to ask for. When the connection was lost
// these are the lines that were already sent: they show where to go on.
func (l *logSource) history() int {
	switch sent := len(l.sent.recent); {
	case sent == 0:
		return l.tail
	case l.tail < 0:
		// Everything since the beginning of the log was sent, so asking for
		// more lines than are remembered cannot bring up unknown old ones.
		return logResumeLines
	default:
		return sent
	}
}

// line sends a line unless it was sent before the connection was lost.
func (l *logSource) line(ctx context.Context, text string) {
	for _, s := range l.sent.unseen(text) {
		if !l.m.send(ctx, api.LogEntry{Pod: l.pod, Line: &s}) {
			return
		}
	}
}

// readLines calls line for every complete line of r, without the line break,
// until it returns false. An unfinished last line is returned separately,
// because it may be the beginning of a line that is still being written.
func readLines(r io.Reader, line func(string) bool) (rest string, err error) {
	br := bufio.NewReaderSize(r, 32<<10)
	var buf []byte
	for {
		part, err := br.ReadSlice('\n')
		buf = append(buf, part...)
		switch {
		case err == nil, len(buf) >= maxLogLine:
			if !line(string(bytes.TrimRight(buf, "\r\n"))) {
				return "", context.Canceled
			}
			buf = buf[:0]
		case errors.Is(err, bufio.ErrBufferFull):
		default:
			return string(buf), err
		}
	}
}

// sentLines remembers the last lines that were sent. A log that has to be
// opened again starts with old lines; sentLines finds out how many of them are
// known, so that nothing is sent twice and nothing new is left out. (Agents
// have no notion of a position in a log, only of its last N lines.)
type sentLines struct {
	seed   maphash.Seed
	recent []uint64 // hashes of the last logResumeLines lines, oldest first

	// While looking for the place to go on: the first lines of the reopened
	// log, which so far look like lines that were sent before.
	searching bool
	held      []string
	hashes    []uint64
}

// reopened announces that the next lines come from the beginning of a new
// connection.
func (s *sentLines) reopened() {
	s.searching, s.held, s.hashes = len(s.recent) > 0, nil, nil
}

// unseen takes the next line and returns the lines that have to be sent now.
func (s *sentLines) unseen(line string) []string {
	if s.recent == nil {
		s.seed = maphash.MakeSeed()
	}
	fresh := []string{line}
	if s.searching {
		s.held = append(s.held, line)
		s.hashes = append(s.hashes, maphash.String(s.seed, line))
		known, found := overlap(s.recent, s.hashes)
		if !found {
			return nil // everything so far is known; the next lines decide
		}
		fresh = s.held[known:]
		s.searching, s.held, s.hashes = false, nil, nil
	}
	for _, f := range fresh {
		s.recent = append(s.recent, maphash.String(s.seed, f))
	}
	if n := len(s.recent) - logResumeLines; n >= logResumeLines { // seldom, not for every line
		s.recent = slices.Clone(s.recent[n:])
	}
	return fresh
}

// overlap compares the end of sent with the beginning of again and returns how
// many lines they share. If again is too short to tell, found is false.
//
// The longest match wins: repeated identical lines are ambiguous, and it is
// better to leave out one of them than to repeat many.
func overlap(sent, again []uint64) (known int, found bool) {
	for i := range sent {
		tail := sent[i:]
		n := min(len(tail), len(again))
		if slices.Equal(tail[:n], again[:n]) {
			return n, n == len(tail)
		}
	}
	return 0, true
}
