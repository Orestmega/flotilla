package auth

import (
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func from(addr string) func(*http.Request) {
	return func(r *http.Request) { r.RemoteAddr = addr }
}

func loginBody(name, password string) string {
	return fmt.Sprintf(`{"username":%q,"password":%q}`, name, password)
}

// Checking a password takes a while. Guesses sent at the same time must not
// slip through before the first of them has failed.
func TestParallelGuessesAreLimited(t *testing.T) {
	s, _ := newStore(t)
	s.HashIterations = 0 // the time of a real check is what this is about
	_, _ = s.Setup("boss", "correct horse")
	x := tester{t, NewHTTP(s, &fakeAccess{}).Handler()}
	var checked atomic.Int32
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if x.do("POST", "/api/auth/login", loginBody("boss", fmt.Sprintf("guess %d", i)), from("10.0.0.7:1")).Code == http.StatusUnauthorized {
				checked.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := checked.Load(); n > freeAttempts {
		t.Errorf("%d of 40 passwords were checked, want at most %d", n, freeAttempts)
	}
}

// Somebody with an account of their own must not be able to guess the
// admin's password by signing in as themselves in between.
func TestOwnSignInDoesNotForgiveGuesses(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("boss", "correct horse")
	_ = s.CreateUser("viewer", "password1")
	x := tester{t, NewHTTP(s, &fakeAccess{}).Handler()}
	checked := 0
	for range 4 {
		for range freeAttempts - 1 {
			if x.do("POST", "/api/auth/login", loginBody("boss", "guess"), from("10.0.0.7:1")).Code == http.StatusUnauthorized {
				checked++
			}
		}
		x.do("POST", "/api/auth/login", loginBody("viewer", "password1"), from("10.0.0.7:1"))
	}
	if checked > freeAttempts {
		t.Errorf("%d passwords of the admin were checked, want at most %d", checked, freeAttempts)
	}
}

// A computer has a whole /64 network of IPv6 addresses to itself.
func TestIPv6NetworkCountsAsOneAddress(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("boss", "correct horse")
	x := tester{t, NewHTTP(s, &fakeAccess{}).Handler()}
	checked := 0
	for i := range 3 * freeAttempts {
		if x.do("POST", "/api/auth/login", loginBody("boss", "guess"), from(fmt.Sprintf("[2001:db8::%x]:1", i+1))).Code == http.StatusUnauthorized {
			checked++
		}
	}
	if checked > freeAttempts {
		t.Errorf("%d passwords were checked from one network, want at most %d", checked, freeAttempts)
	}
	if code := x.do("POST", "/api/auth/login", loginBody("boss", "correct horse"), from("[2001:db8:0:1::1]:1")).Code; code != http.StatusOK {
		t.Errorf("another network is blocked too: %d", code)
	}
}

// Changing the password asks for the current one, so whoever finds a
// signed-in browser could guess it there.
func TestPasswordChangeIsLimited(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("boss", "correct horse")
	x := tester{t, NewHTTP(s, &fakeAccess{}).Handler()}
	for range freeAttempts {
		if code := x.do("POST", "/api/auth/password", `{"current":"guess","new":"another one"}`, asUser(s, "boss")).Code; code != http.StatusUnauthorized {
			t.Fatalf("wrong password: %d", code)
		}
	}
	if code := x.do("POST", "/api/auth/password", `{"current":"correct horse","new":"another one"}`, asUser(s, "boss")).Code; code != http.StatusTooManyRequests {
		t.Errorf("after %d wrong passwords: %d, want 429", freeAttempts, code)
	}
}

func TestLimiterPenalties(t *testing.T) {
	now := time.Now()
	l := limiter{now: func() time.Time { return now }, entries: map[string]*limitEntry{}}
	fail := func() {
		t.Helper()
		if wait := l.start("a", "boss"); wait > 0 {
			t.Fatalf("has to wait %v", wait)
		}
		l.finish("a", "boss", ErrWrongPassword)
	}
	for range freeAttempts {
		fail()
	}
	for _, want := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, maxPenalty, maxPenalty} {
		if wait := l.start("a", "boss"); wait != want {
			t.Fatalf("wait = %v, want %v", wait, want)
		}
		if wait := l.start("b", "boss"); wait != 0 {
			t.Fatalf("another address has to wait %v", wait)
		}
		l.finish("b", "boss", nil)
		now = now.Add(want)
		fail()
	}

	// Signing in clears it, mistakes that are not guesses do not count.
	now = now.Add(maxPenalty)
	if wait := l.start("a", "boss"); wait != 0 {
		t.Fatal(wait)
	}
	l.finish("a", "boss", nil)
	for range 3 * freeAttempts {
		if wait := l.start("a", inviteLinks); wait != 0 {
			t.Fatalf("a name that is taken counts as a guess: wait %v", wait)
		}
		l.finish("a", inviteLinks, ErrExists)
	}
	if len(l.entries) != 0 {
		t.Errorf("%d addresses are remembered for nothing", len(l.entries))
	}

	// Failures are forgotten after a while, also those of callers that
	// never come back.
	for i := range 1000 {
		from := fmt.Sprint("visitor ", i)
		l.start(from, "boss")
		l.finish(from, "boss", ErrWrongPassword)
	}
	now = now.Add(forgetAfter + time.Second)
	l.start("a", "boss")
	if n := len(l.entries); n != 1 {
		t.Errorf("%d addresses are remembered, want 1", n)
	}
}
