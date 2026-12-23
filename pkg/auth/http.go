package auth

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/audit"
)

const (
	// CookieName is the name of the session cookie.
	CookieName = "flotilla_session"
	// RequestHeader must accompany state-changing requests authenticated by
	// cookie. Browsers cannot send custom headers cross-site without CORS,
	// which protects against CSRF.
	RequestHeader = "X-Flotilla-Request"

	maxInviteTTL = 30 * 24 * time.Hour
)

// Access answers authorization questions and manages role bindings. It is
// implemented by package rbac.
type Access interface {
	// Allowed reports whether id may do verb on resource in project
	// ("" = an object outside any project, or the cluster itself).
	Allowed(id Identity, verb, resource, project string) bool
	// MayGive reports whether id may give role (in project) to others.
	// Nobody can give more than they have.
	MayGive(id Identity, role, project string) bool
	// MayActAs reports whether id may do everything other may do, so that
	// getting the password or a token of other gains nothing.
	MayActAs(id, other Identity) bool
	// Grants lists the roles id has, for "whoami".
	Grants(id Identity) []Grant
	// Bind gives role to a subject in project ("" = the whole cluster).
	Bind(subject Identity, role, project string) error
	// Forget removes a subject from every role binding.
	Forget(subject Identity) error
	// RoleExists reports whether a role exists.
	RoleExists(name string) bool
	// ClusterAdmins lists the users holding the cluster-admin role.
	ClusterAdmins() []string
}

// Grant is one role a subject holds.
type Grant struct {
	Role    string           `json:"role"`
	Project string           `json:"project,omitempty"`
	Binding string           `json:"binding"`
	Rules   []api.PolicyRule `json:"rules"`
}

// HTTP exposes the auth endpoints and the API middleware.
type HTTP struct {
	Store   *Store
	Access  Access
	limiter limiter
	admins  sync.Mutex // held by KeepAdmin
}

// NewHTTP creates the HTTP layer for a store.
func NewHTTP(s *Store, access Access) *HTTP {
	return &HTTP{Store: s, Access: access, limiter: limiter{now: time.Now, entries: map[string]*limitEntry{}}}
}

// Handler serves /api/auth/*.
func (h *HTTP) Handler() http.Handler {
	mux := http.NewServeMux()
	// public
	mux.HandleFunc("GET /api/auth/status", h.status)
	mux.HandleFunc("POST /api/auth/setup", h.setup)
	mux.HandleFunc("POST /api/auth/login", h.login)
	mux.HandleFunc("POST /api/auth/logout", h.logout)
	mux.HandleFunc("POST /api/auth/tokens", h.createUserToken)
	mux.HandleFunc("GET /api/auth/invites/lookup", h.lookupInvite)
	mux.HandleFunc("POST /api/auth/join", h.join)
	// any signed-in caller
	mux.Handle("GET /api/auth/whoami", h.require(http.HandlerFunc(h.whoami)))
	mux.Handle("GET /api/auth/can-i", h.require(http.HandlerFunc(h.canI)))
	mux.Handle("POST /api/auth/password", h.require(http.HandlerFunc(h.changePassword)))
	mux.Handle("DELETE /api/auth/tokens/current", h.require(http.HandlerFunc(h.revokeCurrentToken)))
	// guarded by roles
	mux.Handle("GET /api/auth/users", h.guard("list", "users", h.listUsers))
	mux.Handle("POST /api/auth/users", h.guard("create", "users", h.createUser))
	mux.Handle("PUT /api/auth/users/{name}", h.guard("update", "users", h.updateUser))
	mux.Handle("DELETE /api/auth/users/{name}", h.guard("delete", "users", h.deleteUser))
	mux.Handle("GET /api/auth/serviceaccounts", h.guard("list", "serviceaccounts", h.listServiceAccounts))
	mux.Handle("POST /api/auth/serviceaccounts", h.guard("create", "serviceaccounts", h.createServiceAccount))
	mux.Handle("POST /api/auth/serviceaccounts/{name}/token", h.guard("update", "serviceaccounts", h.rotateServiceAccount))
	mux.Handle("DELETE /api/auth/serviceaccounts/{name}", h.guard("delete", "serviceaccounts", h.deleteServiceAccount))
	mux.Handle("GET /api/auth/invites", h.guard("list", "invites", h.listInvites))
	mux.Handle("POST /api/auth/invites", h.guard("create", "invites", h.createInvite))
	mux.Handle("DELETE /api/auth/invites/{id}", h.guard("delete", "invites", h.deleteInvite))
	mux.Handle("GET /api/auth/token", h.guard("get", "clustertoken", h.getToken))
	mux.Handle("POST /api/auth/token", h.guard("update", "clustertoken", h.regenerateToken))
	return mux
}

// Middleware requires authentication for every /api/ path and puts the
// caller's identity into the request context. The web UI's static files,
// /healthz and /version stay public.
func (h *HTTP) Middleware(next http.Handler) http.Handler {
	return h.requireIf(func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/api/") }, next)
}

func (h *HTTP) require(next http.Handler) http.Handler {
	return h.requireIf(func(*http.Request) bool { return true }, next)
}

// guard requires a signed-in caller allowed to do verb on resource.
func (h *HTTP) guard(verb, resource string, fn http.HandlerFunc) http.Handler {
	return h.require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := IdentityFrom(r.Context())
		if !h.allowed(id, verb, resource, "") {
			Forbidden(w, id, verb, resource, "")
			return
		}
		fn(w, r)
	}))
}

func (h *HTTP) allowed(id Identity, verb, resource, project string) bool {
	if id.Kind == KindSystem {
		return true
	}
	return h.Access != nil && h.Access.Allowed(id, verb, resource, project)
}

// mayGive reports whether the caller may give role (in project) to
// somebody. If not, the request has been answered.
func (h *HTTP) mayGive(w http.ResponseWriter, r *http.Request, role, project string) bool {
	if h.Access == nil || !h.Access.RoleExists(role) {
		writeErr(w, http.StatusUnprocessableEntity, "Invalid", "unknown role "+strconv.Quote(role))
		return false
	}
	if project != "" {
		// Bind would notice as well, but only after the account was created.
		if err := api.CheckName("project", project); err != nil {
			h.storeError(w, err)
			return false
		}
	}
	if me, _ := IdentityFrom(r.Context()); !h.Access.MayGive(me, role, project) {
		writeErr(w, http.StatusForbidden, "Forbidden", "the role "+strconv.Quote(role)+" allows more than you may do yourself, so you cannot give it to others")
		return false
	}
	return true
}

// mayActAs reports whether the caller may get the password or a token of
// other. If not, the request has been answered.
func (h *HTTP) mayActAs(w http.ResponseWriter, r *http.Request, other Identity) bool {
	if me, _ := IdentityFrom(r.Context()); h.Access != nil && !h.Access.MayActAs(me, other) {
		writeErr(w, http.StatusForbidden, "Forbidden", other.String()+" may do more than you, so you cannot get access to it")
		return false
	}
	return true
}

// Forbidden writes a 403 that says what was missing.
func Forbidden(w http.ResponseWriter, id Identity, verb, resource, project string) {
	where := "in the cluster"
	if project != "" {
		where = "in project " + project
	}
	writeErr(w, http.StatusForbidden, "Forbidden", id.String()+" may not "+verb+" "+resource+" "+where)
}

func (h *HTTP) requireIf(protected func(*http.Request) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !protected(r) {
			next.ServeHTTP(w, r)
			return
		}
		id, viaCookie, ok := h.authenticate(r)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "Unauthorized", "authentication required")
			return
		}
		if viaCookie && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(RequestHeader) == "" {
			writeErr(w, http.StatusForbidden, "Forbidden", "missing "+RequestHeader+" header")
			return
		}
		if e := audit.From(r.Context()); e != nil {
			e.UserKind, e.User = id.Kind, id.Name
		}
		next.ServeHTTP(w, r.WithContext(WithIdentity(r.Context(), id)))
	})
}

// authenticate checks the bearer token, then the session cookie.
func (h *HTTP) authenticate(r *http.Request) (id Identity, viaCookie, ok bool) {
	if tok, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found {
		id, ok = h.Store.LookupToken(strings.TrimSpace(tok))
		return id, false, ok
	}
	if c, err := r.Cookie(CookieName); err == nil {
		if name, valid := h.Store.ValidSession(c.Value); valid {
			return Identity{Kind: KindUser, Name: name}, true, true
		}
	}
	return Identity{}, false, false
}

// StillValid reports whether the credentials of a request that was let in
// earlier still belong to the same account. Requests that stay open for a
// long time ask this now and then.
func (h *HTTP) StillValid(r *http.Request) bool {
	before, _ := IdentityFrom(r.Context())
	now, _, ok := h.authenticate(r)
	return ok && now == before
}

// setupAllowed: the first account (and a password after a reset) may only
// be set from this computer, so nobody on the network can claim a freshly
// started server.
//
// The address in the URL must be local as well. Otherwise the request may
// come from the network through a proxy on this computer, or from a website
// that let its own name point here (DNS rebinding).
func setupAllowed(r *http.Request) bool {
	return isLocal(r.RemoteAddr) && isLocal(r.Host)
}

func isLocal(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]") // no port
	}
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// ---------------------------------------------------------------- public

type statusResponse struct {
	Configured    bool   `json:"configured"`
	Authenticated bool   `json:"authenticated"`
	SetupAllowed  bool   `json:"setupAllowed"`
	SetupUser     string `json:"setupUser,omitempty"`
	MinLength     int    `json:"minPasswordLength"`
}

func (h *HTTP) status(w http.ResponseWriter, r *http.Request) {
	_, _, ok := h.authenticate(r)
	needed, user := h.Store.SetupState()
	local := setupAllowed(r)
	if !local {
		// A reset password can only be replaced on the computer running
		// flotilla. Nobody else needs to know whose it is, and all others
		// must be able to sign in meanwhile.
		needed, user = needed && !h.Store.canSignIn(), ""
	}
	writeJSON(w, http.StatusOK, statusResponse{
		Configured:    !needed,
		Authenticated: ok,
		SetupAllowed:  local,
		SetupUser:     user,
		MinLength:     MinPasswordLength,
	})
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Current  string `json:"current"`
	New      string `json:"new"`
	Label    string `json:"label"`
	Token    string `json:"token"`
}

func decode[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&v); err != nil {
		writeErr(w, http.StatusBadRequest, "BadRequest", "invalid JSON body")
		return v, false
	}
	return v, true
}

func (h *HTTP) setup(w http.ResponseWriter, r *http.Request) {
	if !setupAllowed(r) {
		writeErr(w, http.StatusForbidden, "Forbidden", "the first account can only be created on the computer running flotilla")
		return
	}
	req, ok := decode[credentials](w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(strings.ToLower(req.Username))
	noteActor(r, KindUser, name, name)
	created, err := h.Store.Setup(name, req.Password)
	if err == nil && created && h.Access != nil {
		err = h.Access.Bind(Identity{Kind: KindUser, Name: name}, api.RoleClusterAdmin, "")
	}
	if err != nil {
		h.storeError(w, err)
		return
	}
	h.setCookie(w, r, name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// attempt runs check, which compares a secret (the password of account, or
// an invite link), unless the caller failed too often. It reports whether
// the secret was right; if not, the request has been answered.
func (h *HTTP) attempt(w http.ResponseWriter, r *http.Request, account string, check func() error) bool {
	from := clientNetwork(r)
	if wait := h.limiter.start(from, account); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeErr(w, http.StatusTooManyRequests, "TooManyAttempts", "too many failed attempts, try again later")
		return false
	}
	err := check()
	h.limiter.finish(from, account, err)
	if err != nil {
		h.storeError(w, err)
	}
	return err == nil
}

// inviteLinks is the "account" of attempts to use an invite link. It is not
// a valid user name.
const inviteLinks = "invite links"

func (h *HTTP) login(w http.ResponseWriter, r *http.Request) {
	req, ok := decode[credentials](w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(strings.ToLower(req.Username))
	h.noteSignIn(r, name)
	if !h.attempt(w, r, name, func() error { return h.Store.Login(name, req.Password) }) {
		return
	}
	h.setCookie(w, r, name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *HTTP) logout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// createUserToken trades a user name and password for a personal API token
// ("flotilla login").
func (h *HTTP) createUserToken(w http.ResponseWriter, r *http.Request) {
	req, ok := decode[credentials](w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(strings.ToLower(req.Username))
	h.noteSignIn(r, name)
	var tok string
	if !h.attempt(w, r, name, func() (err error) {
		tok, err = h.Store.CreateUserToken(name, req.Password, req.Label)
		return err
	}) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"token": tok, "username": name})
}

func (h *HTTP) revokeCurrentToken(w http.ResponseWriter, r *http.Request) {
	tok, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found {
		writeErr(w, http.StatusBadRequest, "BadRequest", "no bearer token in this request")
		return
	}
	if err := h.Store.RevokeToken(strings.TrimSpace(tok)); err != nil {
		h.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// honoured reports whether an invite still counts. It is worth no more than
// the rights of whoever made it: otherwise somebody whose access was taken
// away could come back with a link they made for themselves.
func (h *HTTP) honoured(inv InviteInfo) bool {
	by := inv.creator
	return h.Access != nil && h.Store.Active(by) && h.allowed(by, "create", "invites", "") && h.Access.MayGive(by, inv.Role, inv.Project)
}

func (h *HTTP) findInvite(token string) (InviteInfo, error) {
	inv, ok := h.Store.LookupInvite(token)
	if !ok || !h.honoured(inv) {
		return InviteInfo{}, ErrInviteInvalid
	}
	return inv, nil
}

func (h *HTTP) lookupInvite(w http.ResponseWriter, r *http.Request) {
	var info InviteInfo
	if !h.attempt(w, r, inviteLinks, func() (err error) {
		info, err = h.findInvite(r.URL.Query().Get("token"))
		return err
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"role": info.Role, "project": info.Project, "expires": info.Expires, "minPasswordLength": MinPasswordLength})
}

func (h *HTTP) join(w http.ResponseWriter, r *http.Request) {
	req, ok := decode[credentials](w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(strings.ToLower(req.Username))
	noteActor(r, KindUser, name, name)
	user := Identity{Kind: KindUser, Name: name}
	var info InviteInfo
	if !h.attempt(w, r, inviteLinks, func() (err error) {
		if info, err = h.findInvite(req.Token); err != nil {
			return err
		}
		if len(h.Access.Grants(user)) > 0 {
			// Somebody gave this name roles before the account existed.
			// They are not meant for whoever picks it first.
			return ErrExists
		}
		info, err = h.Store.AcceptInvite(req.Token, name, req.Password)
		return err
	}) {
		return
	}
	if e := audit.From(r.Context()); e != nil {
		e.Project, e.Detail = info.Project, "role: "+info.Role
	}
	if err := h.Access.Bind(user, info.Role, info.Project); err != nil {
		h.storeError(w, err)
		return
	}
	h.setCookie(w, r, name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- self

type whoamiResponse struct {
	Kind      string  `json:"kind"`
	Name      string  `json:"name"`
	Superuser bool    `json:"superuser,omitempty"`
	Grants    []Grant `json:"grants"`
}

func (h *HTTP) whoami(w http.ResponseWriter, r *http.Request) {
	id, _ := IdentityFrom(r.Context())
	resp := whoamiResponse{Kind: id.Kind, Name: id.Name, Superuser: id.Kind == KindSystem, Grants: []Grant{}}
	if h.Access != nil && !resp.Superuser {
		resp.Grants = h.Access.Grants(id)
	}
	writeJSON(w, http.StatusOK, resp)
}

// canI is flotilla's SelfSubjectAccessReview: may I do verb on resource?
func (h *HTTP) canI(w http.ResponseWriter, r *http.Request) {
	id, _ := IdentityFrom(r.Context())
	q := r.URL.Query()
	resource := q.Get("resource")
	if ri, ok := api.LookupResource(resource); ok && !strings.Contains(resource, "/") {
		resource = ri.Plural
	}
	writeJSON(w, http.StatusOK, map[string]bool{"allowed": h.allowed(id, q.Get("verb"), resource, q.Get("project"))})
}

func (h *HTTP) changePassword(w http.ResponseWriter, r *http.Request) {
	id, _ := IdentityFrom(r.Context())
	if id.Kind != KindUser {
		writeErr(w, http.StatusBadRequest, "BadRequest", "only user accounts have a password")
		return
	}
	req, ok := decode[credentials](w, r)
	if !ok {
		return
	}
	if !h.attempt(w, r, id.Name, func() error { return h.Store.ChangePassword(id.Name, req.Current, req.New) }) {
		return
	}
	h.setCookie(w, r, id.Name) // the old session is no longer valid
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- users

type userRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
	Project  string `json:"project"`
	Disabled *bool  `json:"disabled"`
}

func (h *HTTP) listUsers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": h.Store.Users()})
}

func (h *HTTP) createUser(w http.ResponseWriter, r *http.Request) {
	req, ok := decode[userRequest](w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(strings.ToLower(req.Username))
	noteObject(r, name, req.Project, roleDetail(req.Role))
	if req.Role != "" && !h.mayGive(w, r, req.Role, req.Project) {
		return
	}
	user := Identity{Kind: KindUser, Name: name}
	if !h.mayActAs(w, r, user) { // roles can be given before the account exists
		return
	}
	if err := h.Store.CreateUser(name, req.Password); err != nil {
		h.storeError(w, err)
		return
	}
	if req.Role != "" {
		if err := h.Access.Bind(user, req.Role, req.Project); err != nil {
			h.storeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]string{"name": name})
}

// KeepAdmin runs change unless it would leave nobody who can sign in and
// manage the cluster. admins returns who the cluster admins would be after
// the change. The check and the change happen under one lock, or two admins
// could remove each other at the same moment.
func (h *HTTP) KeepAdmin(admins func() []string, change func() error) error {
	h.admins.Lock()
	defer h.admins.Unlock()
	if h.Access != nil && h.anyActive(h.Access.ClusterAdmins()) && !h.anyActive(admins()) {
		return ErrLastAdmin
	}
	return change()
}

func (h *HTTP) anyActive(names []string) bool {
	return slices.ContainsFunc(h.Store.Users(), func(u UserInfo) bool {
		return !u.Disabled && !u.PasswordReset && slices.Contains(names, u.Name)
	})
}

// removeUser runs change, which turns off or deletes the account name,
// unless it belongs to the last admin.
func (h *HTTP) removeUser(name string, change func() error) error {
	return h.KeepAdmin(func() []string {
		return slices.DeleteFunc(h.Access.ClusterAdmins(), func(n string) bool { return n == name })
	}, change)
}

func (h *HTTP) updateUser(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	req, ok := decode[userRequest](w, r)
	if !ok {
		return
	}
	if !h.Store.Exists(Identity{Kind: KindUser, Name: name}) {
		h.storeError(w, ErrNotFound)
		return
	}
	switch {
	case req.Disabled != nil && *req.Disabled:
		noteObject(r, name, "", "turned off")
	case req.Disabled != nil:
		noteObject(r, name, "", "turned on")
	case req.Password != "":
		noteObject(r, name, "", "new password")
	}
	if req.Password != "" && !h.mayActAs(w, r, Identity{Kind: KindUser, Name: name}) {
		return
	}
	if req.Disabled != nil {
		me, _ := IdentityFrom(r.Context())
		if *req.Disabled && (me == Identity{Kind: KindUser, Name: name}) {
			writeErr(w, http.StatusConflict, "Conflict", "you cannot disable your own account")
			return
		}
		change := func() error { return h.Store.SetDisabled(name, *req.Disabled) }
		var err error
		if *req.Disabled {
			err = h.removeUser(name, change)
		} else {
			err = change()
		}
		if err != nil {
			h.storeError(w, err)
			return
		}
	}
	if req.Password != "" {
		if err := h.Store.SetPassword(name, req.Password); err != nil {
			h.storeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *HTTP) deleteUser(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	me, _ := IdentityFrom(r.Context())
	if (me == Identity{Kind: KindUser, Name: name}) {
		writeErr(w, http.StatusConflict, "Conflict", "you cannot delete your own account")
		return
	}
	if err := h.removeUser(name, func() error {
		return h.deleteAccount(Identity{Kind: KindUser, Name: name}, h.Store.DeleteUser)
	}); err != nil {
		h.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// deleteAccount removes the roles of an account, then the account itself. In
// this order it can be repeated if one of the steps fails. The other way
// round, the roles would stay behind and wait for the next account with
// that name.
func (h *HTTP) deleteAccount(id Identity, remove func(name string) error) error {
	if !h.Store.Exists(id) {
		return ErrNotFound
	}
	if h.Access != nil {
		if err := h.Access.Forget(id); err != nil {
			return err
		}
	}
	return remove(id.Name)
}

// ---------------------------------------------------------------- service accounts

type serviceAccountRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Role        string `json:"role"`
	Project     string `json:"project"`
}

func (h *HTTP) listServiceAccounts(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": h.Store.ServiceAccounts()})
}

func (h *HTTP) createServiceAccount(w http.ResponseWriter, r *http.Request) {
	req, ok := decode[serviceAccountRequest](w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(strings.ToLower(req.Name))
	noteObject(r, name, req.Project, roleDetail(req.Role))
	if req.Role != "" && !h.mayGive(w, r, req.Role, req.Project) {
		return
	}
	account := Identity{Kind: KindServiceAccount, Name: name}
	if !h.mayActAs(w, r, account) { // roles can be given before the account exists
		return
	}
	tok, err := h.Store.CreateServiceAccount(name, req.Description)
	if err == nil && req.Role != "" {
		err = h.Access.Bind(account, req.Role, req.Project)
	}
	if err != nil {
		h.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"name": name, "token": tok})
}

func (h *HTTP) rotateServiceAccount(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !h.mayActAs(w, r, Identity{Kind: KindServiceAccount, Name: name}) {
		return
	}
	tok, err := h.Store.RotateServiceAccountToken(name)
	if err != nil {
		h.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": tok})
}

func (h *HTTP) deleteServiceAccount(w http.ResponseWriter, r *http.Request) {
	id := Identity{Kind: KindServiceAccount, Name: r.PathValue("name")}
	if err := h.deleteAccount(id, h.Store.DeleteServiceAccount); err != nil {
		h.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- invites

type inviteRequest struct {
	Role    string `json:"role"`
	Project string `json:"project"`
	Hours   int    `json:"hours"`
}

func (h *HTTP) listInvites(w http.ResponseWriter, _ *http.Request) {
	items := []InviteInfo{}
	for _, inv := range h.Store.Invites() {
		if h.honoured(inv) {
			items = append(items, inv)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *HTTP) createInvite(w http.ResponseWriter, r *http.Request) {
	req, ok := decode[inviteRequest](w, r)
	if !ok {
		return
	}
	noteObject(r, "", req.Project, roleDetail(req.Role))
	if !h.mayGive(w, r, req.Role, req.Project) {
		return
	}
	ttl := time.Duration(req.Hours) * time.Hour
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	ttl = min(ttl, maxInviteTTL)
	me, _ := IdentityFrom(r.Context())
	tok, info, err := h.Store.CreateInvite(req.Role, req.Project, me, ttl)
	if err != nil {
		h.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "invite": info})
}

func (h *HTTP) deleteInvite(w http.ResponseWriter, r *http.Request) {
	if err := h.Store.DeleteInvite(r.PathValue("id")); err != nil {
		h.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- cluster token

func (h *HTTP) getToken(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"token": h.Store.Token()})
}

func (h *HTTP) regenerateToken(w http.ResponseWriter, _ *http.Request) {
	tok, err := h.Store.RegenerateToken()
	if err != nil {
		h.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": tok})
}

func (h *HTTP) setCookie(w http.ResponseWriter, r *http.Request, name string) {
	value, exp := h.Store.NewSession(name)
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: value, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	})
}

func (h *HTTP) storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrWrongPassword):
		writeErr(w, http.StatusUnauthorized, "WrongPassword", err.Error())
	case errors.Is(err, ErrDisabled):
		writeErr(w, http.StatusForbidden, "Disabled", err.Error())
	case errors.Is(err, ErrPasswordTooShort):
		writeErr(w, http.StatusUnprocessableEntity, "PasswordTooShort", err.Error())
	case errors.Is(err, ErrBadName):
		writeErr(w, http.StatusUnprocessableEntity, "BadName", err.Error())
	case errors.Is(err, ErrExists):
		writeErr(w, http.StatusConflict, "AlreadyExists", err.Error())
	case errors.Is(err, ErrLastAdmin):
		writeErr(w, http.StatusConflict, "LastAdmin", err.Error())
	case errors.Is(err, ErrConfigured):
		writeErr(w, http.StatusConflict, "AlreadyConfigured", err.Error())
	case errors.Is(err, ErrNotFound):
		writeErr(w, http.StatusNotFound, "NotFound", err.Error())
	case errors.Is(err, ErrInviteInvalid):
		writeErr(w, http.StatusGone, "InviteInvalid", err.Error())
	case api.IsValidationError(err):
		writeErr(w, http.StatusUnprocessableEntity, "Invalid", err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, "InternalError", err.Error())
	}
}

// ---------------------------------------------------------------- audit notes

// noteActor records who is acting on a public endpoint (sign-in, sign-up),
// where there is no authenticated identity yet.
func noteActor(r *http.Request, kind, name, object string) {
	if e := audit.From(r.Context()); e != nil {
		e.UserKind, e.User = kind, name
		if object != "" {
			e.Name = object
		}
	}
}

// noteSignIn records who tries to sign in. If there is no such account, the
// name is left out: sooner or later somebody types their password there.
func (h *HTTP) noteSignIn(r *http.Request, name string) {
	if h.Store.Exists(Identity{Kind: KindUser, Name: name}) {
		noteActor(r, KindUser, name, "")
	} else if e := audit.From(r.Context()); e != nil {
		e.User, e.Detail = "unknown", "no account with this name"
	}
}

// noteObject adds the target and a short detail to the audit entry.
func noteObject(r *http.Request, name, project, detail string) {
	if e := audit.From(r.Context()); e != nil {
		if name != "" {
			e.Name = name
		}
		e.Project, e.Detail = project, detail
	}
}

func roleDetail(role string) string {
	if role == "" {
		return ""
	}
	return "role: " + role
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
