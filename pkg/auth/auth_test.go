package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func TestPasswordLifecycle(t *testing.T) {
	s, dir := newStore(t)
	if s.Configured() {
		t.Fatal("fresh store must not be configured")
	}
	if err := s.Setup("short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short password: %v", err)
	}
	if err := s.Setup("correct horse"); err != nil {
		t.Fatal(err)
	}
	if err := s.Setup("another one"); !errors.Is(err, ErrConfigured) {
		t.Fatalf("second setup: %v", err)
	}
	if err := s.CheckPassword("correct horse"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckPassword("wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}

	session, _ := s.NewSession()
	if !s.ValidSession(session) {
		t.Fatal("fresh session rejected")
	}
	if s.ValidSession(session+"x") || s.ValidSession("123.abc") {
		t.Fatal("forged session accepted")
	}

	if err := s.ChangePassword("wrong", "new password"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("change with wrong current: %v", err)
	}
	if err := s.ChangePassword("correct horse", "new password"); err != nil {
		t.Fatal(err)
	}
	if s.ValidSession(session) {
		t.Fatal("changing the password must invalidate old sessions")
	}

	if err := ResetPassword(dir); err != nil {
		t.Fatal(err)
	}
	if s.Configured() {
		t.Fatal("reset did not clear the password")
	}
}

func TestSessionExpiry(t *testing.T) {
	s, _ := newStore(t)
	_ = s.Setup("correct horse")
	session, _ := s.NewSession()
	s.now = func() time.Time { return time.Now().Add(sessionLifetime + time.Hour) }
	if s.ValidSession(session) {
		t.Fatal("expired session accepted")
	}
}

func TestToken(t *testing.T) {
	s, dir := newStore(t)
	tok := s.Token()
	if !strings.HasPrefix(tok, "flt_") || !s.CheckToken(tok) || s.CheckToken("flt_wrong") || s.CheckToken("") {
		t.Fatalf("token checks failed for %q", tok)
	}
	if fromFile, err := TokenFile(dir); err != nil || fromFile != tok {
		t.Fatalf("TokenFile = %q, %v", fromFile, err)
	}
	again, _ := Open(dir)
	if again.Token() != tok {
		t.Fatal("token not persisted")
	}
	next, err := s.RegenerateToken()
	if err != nil || next == tok || s.CheckToken(tok) {
		t.Fatal("regenerate did not replace the token")
	}
}

func TestMiddleware(t *testing.T) {
	s, _ := newStore(t)
	_ = s.Setup("correct horse")
	h := NewHTTP(s)
	api := h.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	session, _ := s.NewSession()

	do := func(method, path string, mutate func(*http.Request)) int {
		req := httptest.NewRequest(method, path, nil)
		if mutate != nil {
			mutate(req)
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		return rec.Code
	}
	cookie := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: CookieName, Value: session}) }
	cases := []struct {
		name   string
		method string
		path   string
		mutate func(*http.Request)
		want   int
	}{
		{"static files are public", "GET", "/index.html", nil, 204},
		{"api needs auth", "GET", "/api/v1/pods", nil, 401},
		{"valid token", "GET", "/api/v1/pods", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+s.Token()) }, 204},
		{"wrong token", "GET", "/api/v1/pods", func(r *http.Request) { r.Header.Set("Authorization", "Bearer flt_nope") }, 401},
		{"cookie read", "GET", "/api/v1/pods", cookie, 204},
		{"cookie write without csrf header", "POST", "/api/v1/pods", cookie, 403},
		{"cookie write with csrf header", "POST", "/api/v1/pods", func(r *http.Request) { cookie(r); r.Header.Set(RequestHeader, "1") }, 204},
	}
	for _, c := range cases {
		if got := do(c.method, c.path, c.mutate); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestSetupOnlyFromLoopback(t *testing.T) {
	s, _ := newStore(t)
	h := NewHTTP(s).Handler()
	req := httptest.NewRequest("POST", "/api/auth/setup", strings.NewReader(`{"password":"correct horse"}`))
	req.RemoteAddr = "192.168.1.50:5555"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || s.Configured() {
		t.Fatalf("remote setup: code %d, configured %v", rec.Code, s.Configured())
	}
	req = httptest.NewRequest("POST", "/api/auth/setup", strings.NewReader(`{"password":"correct horse"}`))
	req.RemoteAddr = "127.0.0.1:5555"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !s.Configured() {
		t.Fatalf("local setup: code %d", rec.Code)
	}
	if c := rec.Result().Cookies(); len(c) == 0 || !c[0].HttpOnly || !s.ValidSession(c[0].Value) {
		t.Fatal("setup must log the user in with an HttpOnly session cookie")
	}
}

func TestLoginRateLimit(t *testing.T) {
	s, _ := newStore(t)
	_ = s.Setup("correct horse")
	h := NewHTTP(s).Handler()
	login := func(pw string) int {
		req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"password":"`+pw+`"}`))
		req.RemoteAddr = "10.0.0.7:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for i := 0; i < freeAttempts; i++ {
		if code := login("guess"); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	if code := login("correct horse"); code != http.StatusTooManyRequests {
		t.Fatalf("expected lockout, got %d", code)
	}
}
