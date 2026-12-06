package auth

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// CookieName is the name of the session cookie.
	CookieName = "flotilla_session"
	// RequestHeader must accompany state-changing requests authenticated by
	// cookie. Browsers cannot send custom headers cross-site without CORS,
	// which protects against CSRF.
	RequestHeader = "X-Flotilla-Request"
)

// HTTP exposes the auth endpoints and the API middleware.
type HTTP struct {
	Store   *Store
	limiter limiter
}

// NewHTTP creates the HTTP layer for a store.
func NewHTTP(s *Store) *HTTP {
	return &HTTP{Store: s, limiter: limiter{entries: map[string]*limitEntry{}}}
}

// Handler serves /api/auth/*.
func (h *HTTP) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/auth/status", h.status)
	mux.HandleFunc("POST /api/auth/setup", h.setup)
	mux.HandleFunc("POST /api/auth/login", h.login)
	mux.HandleFunc("POST /api/auth/logout", h.logout)
	mux.Handle("POST /api/auth/password", h.require(http.HandlerFunc(h.changePassword)))
	mux.Handle("GET /api/auth/token", h.require(http.HandlerFunc(h.getToken)))
	mux.Handle("POST /api/auth/token", h.require(http.HandlerFunc(h.regenerateToken)))
	return mux
}

// Middleware requires authentication for every /api/ path. The web UI's
// static files, /healthz and /version stay public.
func (h *HTTP) Middleware(next http.Handler) http.Handler {
	return h.requireIf(func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/api/") }, next)
}

func (h *HTTP) require(next http.Handler) http.Handler {
	return h.requireIf(func(*http.Request) bool { return true }, next)
}

func (h *HTTP) requireIf(protected func(*http.Request) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !protected(r) {
			next.ServeHTTP(w, r)
			return
		}
		ok, viaCookie := h.authenticate(r)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "Unauthorized", "authentication required")
			return
		}
		if viaCookie && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(RequestHeader) == "" {
			writeErr(w, http.StatusForbidden, "Forbidden", "missing "+RequestHeader+" header")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// authenticate checks the bearer token, then the session cookie.
func (h *HTTP) authenticate(r *http.Request) (ok, viaCookie bool) {
	if tok, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found {
		return h.Store.CheckToken(strings.TrimSpace(tok)), false
	}
	if c, err := r.Cookie(CookieName); err == nil && h.Store.ValidSession(c.Value) {
		return true, true
	}
	return false, false
}

// setupAllowed: the first password may only be set from this computer, so
// nobody on the network can claim a freshly started server.
func setupAllowed(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type statusResponse struct {
	Configured    bool `json:"configured"`
	Authenticated bool `json:"authenticated"`
	SetupAllowed  bool `json:"setupAllowed"`
	MinLength     int  `json:"minPasswordLength"`
}

func (h *HTTP) status(w http.ResponseWriter, r *http.Request) {
	ok, _ := h.authenticate(r)
	writeJSON(w, http.StatusOK, statusResponse{
		Configured:    h.Store.Configured(),
		Authenticated: ok,
		SetupAllowed:  setupAllowed(r),
		MinLength:     MinPasswordLength,
	})
}

type passwordRequest struct {
	Password string `json:"password"`
	Current  string `json:"current"`
	New      string `json:"new"`
}

func decode(w http.ResponseWriter, r *http.Request) (passwordRequest, bool) {
	var req passwordRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "BadRequest", "invalid JSON body")
		return req, false
	}
	return req, true
}

func (h *HTTP) setup(w http.ResponseWriter, r *http.Request) {
	if !setupAllowed(r) {
		writeErr(w, http.StatusForbidden, "Forbidden", "the first password can only be set from the computer running flotilla")
		return
	}
	req, ok := decode(w, r)
	if !ok {
		return
	}
	switch err := h.Store.Setup(req.Password); {
	case errors.Is(err, ErrConfigured):
		writeErr(w, http.StatusConflict, "AlreadyConfigured", err.Error())
	case errors.Is(err, ErrPasswordTooShort):
		writeErr(w, http.StatusUnprocessableEntity, "PasswordTooShort", err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "InternalError", err.Error())
	default:
		h.setCookie(w, r)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (h *HTTP) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if wait := h.limiter.blocked(ip); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeErr(w, http.StatusTooManyRequests, "TooManyAttempts", "too many failed attempts, try again later")
		return
	}
	req, ok := decode(w, r)
	if !ok {
		return
	}
	switch err := h.Store.CheckPassword(req.Password); {
	case errors.Is(err, ErrNotConfigured):
		writeErr(w, http.StatusConflict, "NotConfigured", err.Error())
	case err != nil:
		h.limiter.fail(ip)
		writeErr(w, http.StatusUnauthorized, "WrongPassword", "wrong password")
	default:
		h.limiter.reset(ip)
		h.setCookie(w, r)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (h *HTTP) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *HTTP) changePassword(w http.ResponseWriter, r *http.Request) {
	req, ok := decode(w, r)
	if !ok {
		return
	}
	switch err := h.Store.ChangePassword(req.Current, req.New); {
	case errors.Is(err, ErrWrongPassword):
		writeErr(w, http.StatusUnauthorized, "WrongPassword", "current password is wrong")
	case errors.Is(err, ErrPasswordTooShort):
		writeErr(w, http.StatusUnprocessableEntity, "PasswordTooShort", err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "InternalError", err.Error())
	default:
		h.setCookie(w, r) // the old session is no longer valid
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (h *HTTP) getToken(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"token": h.Store.Token()})
}

func (h *HTTP) regenerateToken(w http.ResponseWriter, _ *http.Request) {
	tok, err := h.Store.RegenerateToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": tok})
}

func (h *HTTP) setCookie(w http.ResponseWriter, r *http.Request) {
	value, exp := h.Store.NewSession()
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: value, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	})
}

// ---------------------------------------------------------------- brute-force protection

type limitEntry struct {
	failures int
	until    time.Time
}

type limiter struct {
	mu      sync.Mutex
	entries map[string]*limitEntry
}

const freeAttempts = 5

func (l *limiter) blocked(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.entries[ip]; e != nil {
		return time.Until(e.until)
	}
	return 0
}

func (l *limiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[ip]
	if e == nil {
		e = &limitEntry{}
		l.entries[ip] = e
	}
	e.failures++
	if e.failures >= freeAttempts {
		penalty := 30 * time.Second << min(e.failures-freeAttempts, 5) // 30s .. 16m
		e.until = time.Now().Add(penalty)
	}
}

func (l *limiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, ip)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ---------------------------------------------------------------- JSON helpers

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, reason, msg string) {
	writeJSON(w, code, map[string]any{"kind": "Status", "code": code, "reason": reason, "message": msg})
}
