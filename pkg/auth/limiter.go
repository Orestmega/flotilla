package auth

import (
	"errors"
	"maps"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

const (
	// freeAttempts is how often somebody may be wrong before they have to
	// wait: 30 seconds at first, twice as long after each further failure.
	freeAttempts = 5
	maxPenalty   = 16 * time.Minute
	// forgetAfter is when failures no longer count.
	forgetAfter = time.Hour
)

// limiter slows down guessing of passwords and invite links from one
// address.
type limiter struct {
	now func() time.Time

	mu      sync.Mutex
	entries map[string]*limitEntry // by address
	pruned  time.Time
}

type limitEntry struct {
	failed map[string]int // by account
	last   time.Time      // the last attempt
	until  time.Time      // no attempts before this time
}

func (e *limitEntry) failures() int {
	n := 0
	for _, f := range e.failed {
		n += f
	}
	return n
}

// start registers an attempt at account that is about to be checked, and
// counts it as a failure right away: many guesses sent at the same time
// must not all pass while the first one is still being checked. If the
// caller has to wait, it returns for how long, and nothing may be checked.
func (l *limiter) start(from, account string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.prune(now)
	e := l.entries[from]
	if e == nil {
		e = &limitEntry{failed: map[string]int{}}
		l.entries[from] = e
	}
	if wait := e.until.Sub(now); wait > 0 {
		return wait
	}
	e.failed[account]++
	e.last = now
	if over := e.failures() - freeAttempts; over >= 0 {
		e.until = now.Add(min(30*time.Second<<min(over, 10), maxPenalty))
	}
	return 0
}

// finish corrects the count when the result of an attempt is known.
func (l *limiter) finish(from, account string, err error) {
	if errors.Is(err, ErrWrongPassword) || errors.Is(err, ErrInviteInvalid) {
		return // a failure, as start assumed
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[from]
	if e == nil {
		return
	}
	if e.failed[account]--; err == nil || e.failed[account] <= 0 {
		// The right password: the failures before it were typos. Those at
		// other accounts stay, or people could guess the password of an
		// admin and sign in to their own account now and then.
		delete(e.failed, account)
	}
	e.until = time.Time{}
	if len(e.failed) == 0 {
		delete(l.entries, from)
	}
}

// prune forgets old failures from time to time, so the map does not grow
// forever. Must hold l.mu.
func (l *limiter) prune(now time.Time) {
	if now.Sub(l.pruned) < time.Minute {
		return
	}
	l.pruned = now
	maps.DeleteFunc(l.entries, func(_ string, e *limitEntry) bool { return now.Sub(e.last) > forgetAfter })
}

// clientNetwork tells callers apart: by address, or by /64 network for
// IPv6, where a single computer can choose from all addresses of its
// network.
func clientNetwork(r *http.Request) string {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	addr := ap.Addr().Unmap().WithZone("")
	if network, err := addr.Prefix(64); err == nil && addr.Is6() {
		return network.String()
	}
	return addr.String()
}
