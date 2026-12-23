package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testIterations keeps the tests fast. TestPasswordsAreSlowToGuess checks
// that real accounts get more.
const testIterations = 1000

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.HashIterations = testIterations
	return s, dir
}

func TestPasswordsAreSlowToGuess(t *testing.T) {
	cheap, dir := newStore(t)
	if _, err := cheap.Setup("anna", "correct horse"); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser("bohdan", "password1"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "pbkdf2-sha256$600000$"); n != 1 {
		t.Errorf("%d passwords have the full number of iterations, want the new one:\n%s", n, b)
	}
	// Accounts from before a change of the number keep working.
	for name, password := range map[string]string{"anna": "correct horse", "bohdan": "password1"} {
		if err := s.Login(name, password); err != nil {
			t.Errorf("%s cannot sign in: %v", name, err)
		}
	}
}

// The time of an answer must not tell whether there is an account, also when
// its hash is from before a change of the number of iterations.
func TestTimeOfAnAnswerTellsNothing(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Setup("anna", "correct horse"); err != nil {
		t.Fatal(err)
	}
	s.HashIterations = 100 * testIterations
	fastest := func(name string) time.Duration {
		best := time.Hour
		for range 3 {
			start := time.Now()
			if err := s.Login(name, "just a guess"); !errors.Is(err, ErrWrongPassword) {
				t.Fatalf("%s: %v", name, err)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	if old, none := fastest("anna"), fastest("nobody"); old < none/3 || none < old/3 {
		t.Errorf("the answer takes %v with an old account and %v without one", old, none)
	}
}

func TestAccountLifecycle(t *testing.T) {
	s, dir := newStore(t)
	if s.Configured() {
		t.Fatal("fresh store must not be configured")
	}
	if _, err := s.Setup("admin", "short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short password: %v", err)
	}
	if _, err := s.Setup("Bad Name", "correct horse"); !errors.Is(err, ErrBadName) {
		t.Fatalf("bad name: %v", err)
	}
	created, err := s.Setup("orest", "correct horse")
	if err != nil || !created {
		t.Fatalf("setup: %v %v", created, err)
	}
	if _, err := s.Setup("other", "another one"); !errors.Is(err, ErrConfigured) {
		t.Fatalf("second setup: %v", err)
	}
	if err := s.Login("orest", "correct horse"); err != nil {
		t.Fatal(err)
	}
	if err := s.Login("orest", "wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	if err := s.Login("nobody", "correct horse"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("unknown user: %v", err)
	}

	session, _ := s.NewSession("orest")
	if name, ok := s.ValidSession(session); !ok || name != "orest" {
		t.Fatalf("fresh session rejected: %q %v", name, ok)
	}
	if _, ok := s.ValidSession(session + "x"); ok {
		t.Fatal("forged session accepted")
	}
	if _, ok := s.ValidSession("123.abc"); ok {
		t.Fatal("garbage session accepted")
	}

	if err := s.ChangePassword("orest", "wrong", "new password"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("change with wrong current: %v", err)
	}
	if err := s.ChangePassword("orest", "correct horse", "new password"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.ValidSession(session); ok {
		t.Fatal("changing the password must invalidate old sessions")
	}

	name, err := ResetPassword(dir, "")
	if err != nil || name != "orest" {
		t.Fatalf("reset: %q %v", name, err)
	}
	needed, user := s.SetupState()
	if !needed || user != "orest" {
		t.Fatalf("after reset: needed=%v user=%q", needed, user)
	}
	if created, err := s.Setup("orest", "brand new pass"); err != nil || created {
		t.Fatalf("choosing a new password: %v %v", created, err)
	}
	if err := s.Login("orest", "brand new pass"); err != nil {
		t.Fatal(err)
	}
}

func TestUsersAndDisabling(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("admin", "correct horse")
	if err := s.CreateUser("olena", "password1"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser("olena", "password1"); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	session, _ := s.NewSession("olena")
	tok, err := s.CreateUserToken("olena", "password1", "cli")
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := s.LookupToken(tok); !ok || id != (Identity{Kind: KindUser, Name: "olena"}) {
		t.Fatalf("token identity %v %v", id, ok)
	}
	if err := s.SetDisabled("olena", true); err != nil {
		t.Fatal(err)
	}
	if err := s.Login("olena", "password1"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled login: %v", err)
	}
	if _, ok := s.ValidSession(session); ok {
		t.Fatal("a disabled user's session must stop working")
	}
	if _, ok := s.LookupToken(tok); ok {
		t.Fatal("a disabled user's token must stop working")
	}
	_ = s.SetDisabled("olena", false)
	if err := s.DeleteUser("olena"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.LookupToken(tok); ok {
		t.Fatal("tokens must go with the user")
	}
	if len(s.Users()) != 1 {
		t.Fatalf("users: %v", s.Users())
	}
}

func TestLegacyPasswordBecomesAdmin(t *testing.T) {
	dir := t.TempDir()
	cheap := &Store{HashIterations: testIterations}
	old := fileData{PasswordHash: cheap.hashPassword("old password"), SessionKey: "k", ClusterToken: "flt_x"}
	b, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(dir, FileName), b, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Migrated() {
		t.Fatal("expected a migration")
	}
	if err := s.Login(LegacyAdmin, "old password"); err != nil {
		t.Fatalf("the old password must keep working as admin: %v", err)
	}
	if s.Token() != "flt_x" {
		t.Fatal("cluster token must survive the migration")
	}
	again, _ := Open(dir)
	if again.Migrated() {
		t.Fatal("migration must happen once")
	}
}

func TestSessionExpiry(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("admin", "correct horse")
	session, _ := s.NewSession("admin")
	s.now = func() time.Time { return time.Now().Add(sessionLifetime + time.Hour) }
	if _, ok := s.ValidSession(session); ok {
		t.Fatal("expired session accepted")
	}
}

func TestClusterToken(t *testing.T) {
	s, dir := newStore(t)
	tok := s.Token()
	if !strings.HasPrefix(tok, "flt_") || !s.CheckToken(tok) || s.CheckToken("flt_wrong") || s.CheckToken("") {
		t.Fatalf("token checks failed for %q", tok)
	}
	if id, ok := s.LookupToken(tok); !ok || id != System {
		t.Fatalf("cluster token identity: %v", id)
	}
	if fromFile, err := TokenFile(dir); err != nil || fromFile != tok {
		t.Fatalf("TokenFile = %q, %v", fromFile, err)
	}
	next, err := s.RegenerateToken()
	if err != nil || next == tok || s.CheckToken(tok) {
		t.Fatal("regenerate did not replace the token")
	}
}

func TestServiceAccounts(t *testing.T) {
	s, _ := newStore(t)
	tok, err := s.CreateServiceAccount("ci", "deploys from GitHub")
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := s.LookupToken(tok); !ok || id != (Identity{Kind: KindServiceAccount, Name: "ci"}) {
		t.Fatalf("sa identity %v", id)
	}
	next, err := s.RotateServiceAccountToken("ci")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.LookupToken(tok); ok {
		t.Fatal("rotation must revoke the old token")
	}
	if _, ok := s.LookupToken(next); !ok {
		t.Fatal("new token rejected")
	}
	if err := s.DeleteServiceAccount("ci"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.LookupToken(next); ok {
		t.Fatal("deleting must revoke tokens")
	}
}

func TestInvites(t *testing.T) {
	s, _ := newStore(t)
	tok, info, err := s.CreateInvite("edit", "shop", System, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LookupInvite(tok); !ok || got.Role != "edit" || got.Project != "shop" {
		t.Fatalf("lookup: %v %v", got, ok)
	}
	if _, err := s.AcceptInvite("inv_wrong", "olena", "password1"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("wrong token: %v", err)
	}
	got, err := s.AcceptInvite(tok, "olena", "password1")
	if err != nil || got.ID != info.ID {
		t.Fatalf("accept: %v %v", got, err)
	}
	if _, err := s.AcceptInvite(tok, "taras", "password1"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("an invite works once: %v", err)
	}
	expired, _, _ := s.CreateInvite("view", "", System, time.Hour)
	s.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, ok := s.LookupInvite(expired); ok {
		t.Fatal("expired invite accepted")
	}
	if len(s.Invites()) != 0 {
		t.Fatal("expired invites must not be listed")
	}
}

// ---------------------------------------------------------------- HTTP

// fakeAccess grants users the roles in its map ("*" = everything).
type fakeAccess struct {
	roles     map[string]string // user -> role
	bound     []string
	forgetErr error
}

func (f *fakeAccess) Allowed(id Identity, verb, resource, _ string) bool {
	switch f.roles[id.Name] {
	case "cluster-admin":
		return true
	case "view":
		return verb == "get" || verb == "list"
	}
	return false
}
func (f *fakeAccess) MayGive(id Identity, _, _ string) bool {
	return id == System || f.Allowed(id, "*", "*", "")
}
func (f *fakeAccess) MayActAs(id, other Identity) bool {
	return f.roles[other.Name] == "" || f.Allowed(id, "*", "*", "")
}
func (f *fakeAccess) Grants(id Identity) []Grant {
	if f.roles[id.Name] == "" {
		return nil
	}
	return []Grant{{Role: f.roles[id.Name]}}
}
func (f *fakeAccess) Bind(s Identity, role, project string) error {
	if f.roles == nil {
		f.roles = map[string]string{}
	}
	f.roles[s.Name] = role
	f.bound = append(f.bound, s.Name+"="+role+"@"+project)
	return nil
}
func (f *fakeAccess) Forget(s Identity) error {
	if f.forgetErr == nil {
		delete(f.roles, s.Name)
	}
	return f.forgetErr
}
func (f *fakeAccess) RoleExists(n string) bool {
	return n == "view" || n == "edit" || n == "cluster-admin"
}
func (f *fakeAccess) ClusterAdmins() []string {
	var out []string
	for u, r := range f.roles {
		if r == "cluster-admin" {
			out = append(out, u)
		}
	}
	return out
}

type tester struct {
	t *testing.T
	h http.Handler
}

func (x tester) do(method, path, body string, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr, req.Host = "127.0.0.1:5555", "127.0.0.1:7070"
	for _, m := range mutate {
		m(req)
	}
	rec := httptest.NewRecorder()
	x.h.ServeHTTP(rec, req)
	return rec
}

func asUser(s *Store, name string) func(*http.Request) {
	session, _ := s.NewSession(name)
	return func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: CookieName, Value: session})
		r.Header.Set(RequestHeader, "1")
	}
}

func TestMiddleware(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("admin", "correct horse")
	h := NewHTTP(s, &fakeAccess{})
	var seen Identity
	api := h.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = IdentityFrom(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))
	session, _ := s.NewSession("admin")
	cookie := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: CookieName, Value: session}) }
	cases := []struct {
		name   string
		method string
		path   string
		mutate func(*http.Request)
		want   int
		who    Identity
	}{
		{"static files are public", "GET", "/index.html", nil, 204, Identity{}},
		{"api needs auth", "GET", "/api/v1/pods", nil, 401, Identity{}},
		{"cluster token", "GET", "/api/v1/pods", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+s.Token()) }, 204, System},
		{"wrong token", "GET", "/api/v1/pods", func(r *http.Request) { r.Header.Set("Authorization", "Bearer flt_nope") }, 401, Identity{}},
		{"cookie read", "GET", "/api/v1/pods", cookie, 204, Identity{Kind: KindUser, Name: "admin"}},
		{"cookie write without csrf header", "POST", "/api/v1/pods", cookie, 403, Identity{}},
		{"cookie write with csrf header", "POST", "/api/v1/pods", func(r *http.Request) { cookie(r); r.Header.Set(RequestHeader, "1") }, 204, Identity{Kind: KindUser, Name: "admin"}},
	}
	for _, c := range cases {
		seen = Identity{}
		req := httptest.NewRequest(c.method, c.path, nil)
		if c.mutate != nil {
			c.mutate(req)
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != c.want || seen != c.who {
			t.Errorf("%s: got %d as %v, want %d as %v", c.name, rec.Code, seen, c.want, c.who)
		}
	}
}

func TestSetupCreatesClusterAdmin(t *testing.T) {
	s, _ := newStore(t)
	access := &fakeAccess{}
	x := tester{t, NewHTTP(s, access).Handler()}
	rec := x.do("POST", "/api/auth/setup", `{"username":"orest","password":"correct horse"}`, func(r *http.Request) { r.RemoteAddr = "192.168.1.50:5555" })
	if rec.Code != http.StatusForbidden || s.Configured() {
		t.Fatalf("remote setup: code %d, configured %v", rec.Code, s.Configured())
	}
	rec = x.do("POST", "/api/auth/setup", `{"username":"Orest","password":"correct horse"}`)
	if rec.Code != http.StatusOK || !s.Configured() {
		t.Fatalf("local setup: code %d %s", rec.Code, rec.Body)
	}
	if access.roles["orest"] != "cluster-admin" {
		t.Fatalf("the first account must become cluster-admin: %v", access.roles)
	}
	c := rec.Result().Cookies()
	if len(c) == 0 || !c[0].HttpOnly {
		t.Fatal("setup must log the user in with an HttpOnly session cookie")
	}
	if name, ok := s.ValidSession(c[0].Value); !ok || name != "orest" {
		t.Fatal("setup cookie is not a session of the new user")
	}
}

func TestUserManagementNeedsPermission(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("boss", "correct horse")
	_ = s.CreateUser("viewer", "password1")
	access := &fakeAccess{roles: map[string]string{"boss": "cluster-admin", "viewer": "view"}}
	x := tester{t, NewHTTP(s, access).Handler()}

	if rec := x.do("POST", "/api/auth/users", `{"username":"new","password":"password1","role":"view"}`, asUser(s, "viewer")); rec.Code != http.StatusForbidden {
		t.Fatalf("a viewer must not create users: %d", rec.Code)
	}
	if rec := x.do("POST", "/api/auth/users", `{"username":"new","password":"password1","role":"edit"}`, asUser(s, "boss")); rec.Code != http.StatusCreated {
		t.Fatalf("admin create: %d %s", rec.Code, rec.Body)
	}
	if access.roles["new"] != "edit" {
		t.Fatal("created user did not get the role")
	}
	if rec := x.do("DELETE", "/api/auth/users/boss", "", asUser(s, "boss")); rec.Code != http.StatusConflict {
		t.Fatalf("deleting yourself must be refused: %d", rec.Code)
	}
	if rec := x.do("PUT", "/api/auth/users/new", `{"disabled":true}`, asUser(s, "boss")); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d", rec.Code)
	}
	if rec := x.do("DELETE", "/api/auth/users/new", "", asUser(s, "boss")); rec.Code != http.StatusOK || s.Exists(Identity{KindUser, "new"}) {
		t.Fatalf("delete: %d", rec.Code)
	}
	if _, ok := access.roles["new"]; ok {
		t.Fatal("deleting a user must remove their bindings")
	}
}

func TestLastAdminIsProtected(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("boss", "correct horse")
	_ = s.CreateUser("second", "password1")
	access := &fakeAccess{roles: map[string]string{"boss": "cluster-admin", "second": "cluster-admin"}}
	x := tester{t, NewHTTP(s, access).Handler()}
	system := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+s.Token()) }
	if rec := x.do("PUT", "/api/auth/users/second", `{"disabled":true}`, asUser(s, "second")); rec.Code != http.StatusConflict {
		t.Fatalf("disabling yourself must be refused: %d", rec.Code)
	}
	if rec := x.do("DELETE", "/api/auth/users/second", "", asUser(s, "boss")); rec.Code != http.StatusOK {
		t.Fatalf("deleting one of two admins: %d", rec.Code)
	}
	if rec := x.do("DELETE", "/api/auth/users/boss", "", system); rec.Code != http.StatusConflict {
		t.Fatalf("deleting the last admin must be refused: %d", rec.Code)
	}
	if rec := x.do("PUT", "/api/auth/users/boss", `{"disabled":true}`, system); rec.Code != http.StatusConflict {
		t.Fatalf("disabling the last admin must be refused: %d", rec.Code)
	}
}

func TestInviteFlow(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("boss", "correct horse")
	access := &fakeAccess{roles: map[string]string{"boss": "cluster-admin"}}
	x := tester{t, NewHTTP(s, access).Handler()}
	rec := x.do("POST", "/api/auth/invites", `{"role":"edit","project":"shop","hours":2}`, asUser(s, "boss"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite: %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec := x.do("GET", "/api/auth/invites/lookup?token="+resp.Token, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"shop"`) {
		t.Fatalf("lookup: %d %s", rec.Code, rec.Body)
	}
	rec = x.do("POST", "/api/auth/join", `{"token":"`+resp.Token+`","username":"olena","password":"password1"}`, func(r *http.Request) { r.RemoteAddr = "192.168.1.20:4000" })
	if rec.Code != http.StatusOK {
		t.Fatalf("join from the network: %d %s", rec.Code, rec.Body)
	}
	if access.bound[len(access.bound)-1] != "olena=edit@shop" {
		t.Fatalf("binding: %v", access.bound)
	}
	if rec := x.do("POST", "/api/auth/join", `{"token":"`+resp.Token+`","username":"taras","password":"password1"}`); rec.Code != http.StatusGone {
		t.Fatalf("second use: %d", rec.Code)
	}
}

func TestWhoamiAndCanI(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("boss", "correct horse")
	_ = s.CreateUser("viewer", "password1")
	access := &fakeAccess{roles: map[string]string{"boss": "cluster-admin", "viewer": "view"}}
	x := tester{t, NewHTTP(s, access).Handler()}
	rec := x.do("GET", "/api/auth/whoami", "", asUser(s, "viewer"))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"viewer"`) {
		t.Fatalf("whoami: %d %s", rec.Code, rec.Body)
	}
	if rec := x.do("GET", "/api/auth/can-i?verb=delete&resource=deployment", "", asUser(s, "viewer")); !strings.Contains(rec.Body.String(), `"allowed":false`) {
		t.Fatalf("viewer can-i delete: %s", rec.Body)
	}
	if rec := x.do("GET", "/api/auth/can-i?verb=list&resource=pods", "", asUser(s, "viewer")); !strings.Contains(rec.Body.String(), `"allowed":true`) {
		t.Fatalf("viewer can-i list: %s", rec.Body)
	}
}

func TestLoginRateLimit(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("admin", "correct horse")
	x := tester{t, NewHTTP(s, &fakeAccess{}).Handler()}
	login := func(pw string) int {
		return x.do("POST", "/api/auth/login", `{"username":"admin","password":"`+pw+`"}`, func(r *http.Request) { r.RemoteAddr = "10.0.0.7:1234" }).Code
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
