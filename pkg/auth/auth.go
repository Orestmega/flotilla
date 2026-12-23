// Package auth knows who is calling the flotilla API.
//
// Like Kubernetes, flotilla separates authentication (who are you?) from
// authorization (what may you do?, see package rbac). This package handles
// the first part:
//
//   - People have user accounts with a password and get a signed session
//     cookie in the dashboard. There is no open sign-up: the first account
//     is created on the computer running flotilla, later ones by an admin
//     or through a one-time invite link.
//   - Scripts and CI use service accounts with bearer tokens; people can
//     also get a personal token for the CLI ("flotilla login").
//   - Agents and local tools use the cluster token, which acts as the
//     system itself and may do everything.
//
// Everything lives in a small JSON file (auth.json) next to the state
// database, so it can be repaired while the server is running.
package auth

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/internal/atomicfile"
)

const (
	// FileName is the name of the auth file inside the data directory.
	FileName = "auth.json"

	// MinPasswordLength is the minimum accepted password length.
	MinPasswordLength = 8

	// LegacyAdmin is the account the single password of older versions
	// becomes.
	LegacyAdmin = "admin"

	defaultHashIterations = 600_000 // what OWASP recommends for PBKDF2 with SHA-256
	sessionLifetime       = 30 * 24 * time.Hour
)

// Errors returned by the store.
var (
	ErrNotConfigured    = errors.New("no account has been created yet")
	ErrConfigured       = errors.New("an account already exists")
	ErrWrongPassword    = errors.New("wrong user name or password")
	ErrPasswordTooShort = fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	ErrBadName          = errors.New("names must be 1-40 lower case letters, digits, '-', '_' or '.', starting and ending with a letter or digit")
	ErrExists           = errors.New("this name is already taken")
	ErrNotFound         = errors.New("not found")
	ErrInviteInvalid    = errors.New("this invite link is invalid, used or expired")
	ErrDisabled         = errors.New("this account is disabled")
	ErrLastAdmin        = errors.New("this is the last cluster admin; give someone else the cluster-admin role first")
)

// Kinds of identities.
const (
	KindUser           = "User"
	KindServiceAccount = "ServiceAccount"
	// KindSystem is the cluster token: agents, controllers and local tools.
	KindSystem = "System"
)

// Identity is an authenticated caller.
type Identity struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// System is the identity of the cluster token.
var System = Identity{Kind: KindSystem, Name: "system"}

func (i Identity) String() string { return strings.ToLower(i.Kind) + ":" + i.Name }

type ctxKey struct{}

// WithIdentity returns a context carrying id.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// IdentityFrom returns the identity stored in ctx.
func IdentityFrom(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(ctxKey{}).(Identity)
	return id, ok
}

var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,38}[a-z0-9])?$`)

// ValidName reports whether s can be a user or service account name.
func ValidName(s string) bool { return nameRe.MatchString(s) }

// ---------------------------------------------------------------- file format

type fileData struct {
	// PasswordHash is the single dashboard password of versions before
	// user accounts; Open moves it to the "admin" user.
	PasswordHash    string                     `json:"passwordHash,omitempty"`
	SessionKey      string                     `json:"sessionKey"`
	ClusterToken    string                     `json:"clusterToken"`
	Users           map[string]*userRecord     `json:"users,omitempty"`
	ServiceAccounts map[string]*serviceAccount `json:"serviceAccounts,omitempty"`
	Tokens          []*tokenRecord             `json:"tokens,omitempty"`
	Invites         []*inviteRecord            `json:"invites,omitempty"`
}

type userRecord struct {
	// PasswordHash is empty after "flotilla reset-password": the user then
	// chooses a new password on the computer running flotilla.
	PasswordHash string     `json:"passwordHash,omitempty"`
	Created      time.Time  `json:"created"`
	LastLogin    *time.Time `json:"lastLogin,omitempty"`
	Disabled     bool       `json:"disabled,omitempty"`
}

type serviceAccount struct {
	Description string    `json:"description,omitempty"`
	Created     time.Time `json:"created"`
}

type tokenRecord struct {
	ID      string    `json:"id"`
	Hash    string    `json:"hash"` // sha256 of the token; the token itself is shown once
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Label   string    `json:"label,omitempty"`
	Created time.Time `json:"created"`
}

type inviteRecord struct {
	ID        string `json:"id"`
	Hash      string `json:"hash"`
	Role      string `json:"role"`
	Project   string `json:"project,omitempty"`
	CreatedBy string `json:"createdBy,omitempty"`
	// CreatedByKind is missing in invites made by version 0.1.0.
	CreatedByKind string    `json:"createdByKind,omitempty"`
	Created       time.Time `json:"created"`
	Expires       time.Time `json:"expires"`
}

// creator is who made the invite.
func (r *inviteRecord) creator() Identity {
	kind := r.CreatedByKind
	if kind == "" {
		kind = KindUser
		if r.CreatedBy == System.Name {
			kind = KindSystem
		}
	}
	return Identity{Kind: kind, Name: r.CreatedBy}
}

// UserInfo describes an account (without secrets).
type UserInfo struct {
	Name          string     `json:"name"`
	Created       time.Time  `json:"created"`
	LastLogin     *time.Time `json:"lastLogin,omitempty"`
	Disabled      bool       `json:"disabled,omitempty"`
	PasswordReset bool       `json:"passwordReset,omitempty"`
}

// ServiceAccountInfo describes a service account.
type ServiceAccountInfo struct {
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Created     time.Time `json:"created"`
	Tokens      int       `json:"tokens"`
}

// InviteInfo describes an invite (without its token).
type InviteInfo struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	Project   string    `json:"project,omitempty"`
	CreatedBy string    `json:"createdBy,omitempty"`
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`

	creator Identity
}

func (r *inviteRecord) info() InviteInfo {
	return InviteInfo{ID: r.ID, Role: r.Role, Project: r.Project, CreatedBy: r.CreatedBy, Created: r.Created, Expires: r.Expires, creator: r.creator()}
}

// ---------------------------------------------------------------- store

// Store manages accounts, sessions and tokens.
type Store struct {
	// HashIterations is the work that one guess of a password costs, 0 = the
	// safe default. Every hash remembers its own number, so a change locks
	// nobody out. Only tests set it, because they create so many accounts.
	HashIterations int

	path     string
	now      func() time.Time
	migrated bool

	mu   sync.Mutex
	data *fileData // the file as it was last read; shared, so never changed in place
	seen fileState // the state of the file at that time; zero = read it again
}

// fileState tells whether a file changed.
type fileState struct {
	modified time.Time
	size     int64
}

// Open loads (or creates) the auth file in dataDir.
func Open(dataDir string) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, FileName), now: time.Now}
	err := s.update(func(d *fileData) error {
		if d.SessionKey == "" {
			d.SessionKey = randomString(32)
		}
		if d.ClusterToken == "" {
			d.ClusterToken = newToken("flt_")
		}
		if d.PasswordHash != "" && len(d.Users) == 0 {
			d.Users = map[string]*userRecord{LegacyAdmin: {PasswordHash: d.PasswordHash, Created: s.now().UTC()}}
			s.migrated = true
		}
		d.PasswordHash = ""
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Migrated reports whether Open turned the password of an older version
// into the "admin" account (which then needs the cluster-admin role).
func (s *Store) Migrated() bool { return s.migrated }

// TokenFile returns the cluster token stored in dataDir without creating
// anything. The CLI uses it to talk to a server on the same machine.
func TokenFile(dataDir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, FileName))
	if err != nil {
		return "", err
	}
	var d fileData
	if err := json.Unmarshal(b, &d); err != nil {
		return "", err
	}
	return d.ClusterToken, nil
}

// ResetPassword forgets the password of a user in dataDir, who then
// chooses a new one in the dashboard on this computer. Without a name it
// picks "admin", or the only account. It returns the user's name.
func ResetPassword(dataDir, name string) (string, error) {
	s := &Store{path: filepath.Join(dataDir, FileName), now: time.Now}
	err := s.update(func(d *fileData) error {
		if d.PasswordHash != "" { // an older version's file: start over
			d.PasswordHash = ""
			name = ""
			return nil
		}
		if name == "" {
			switch {
			case d.Users[LegacyAdmin] != nil:
				name = LegacyAdmin
			case len(d.Users) == 1:
				for n := range d.Users {
					name = n
				}
			case len(d.Users) == 0:
				return ErrNotConfigured
			default:
				return fmt.Errorf("several accounts exist, choose one with --user: %s", strings.Join(userNames(d), ", "))
			}
		}
		u := d.Users[name]
		if u == nil {
			return fmt.Errorf("no account named %q (accounts: %s)", name, strings.Join(userNames(d), ", "))
		}
		u.setPassword(d, name, "")
		u.Disabled = false
		d.SessionKey = randomString(32) // log out every session
		return nil
	})
	return name, err
}

func userNames(d *fileData) []string {
	names := make([]string, 0, len(d.Users))
	for n := range d.Users {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (s *Store) read() (*fileData, error) {
	d := &fileData{}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, d); err != nil {
		return nil, fmt.Errorf("parse %s: %w", s.path, err)
	}
	return d, nil
}

func (s *Store) write(d *fileData) error {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(s.path, b, 0o600)
}

// load returns the content of the auth file for reading only. Every request
// needs it, so the file is read again only when it changed: another process
// may do that while the server is running ("flotilla reset-password", or
// somebody with an editor).
//
// If the file cannot be read, the last known content stays in use. Taking
// it for empty would sign out every person and every computer.
func (s *Store) load() *fileData {
	s.mu.Lock()
	defer s.mu.Unlock()
	var state fileState
	if st, err := os.Stat(s.path); err == nil {
		state = fileState{modified: st.ModTime(), size: st.Size()}
	}
	if s.data != nil && state == s.seen && state != (fileState{}) {
		return s.data
	}
	d, err := s.read()
	if err != nil {
		if s.data == nil {
			s.data = &fileData{}
		}
		return s.data
	}
	s.data, s.seen = d, state
	if time.Since(state.modified) < 3*time.Second {
		// File times are coarse (two seconds on a USB stick), so another
		// change right now could go unnoticed. Look again next time.
		s.seen = fileState{}
	}
	return s.data
}

// update reads the file, applies fn and writes the result if fn succeeds.
// It always starts from the file, never from what load remembers.
func (s *Store) update(fn func(*fileData) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.read()
	if err != nil {
		return err
	}
	if d.Users == nil {
		d.Users = map[string]*userRecord{}
	}
	if d.ServiceAccounts == nil {
		d.ServiceAccounts = map[string]*serviceAccount{}
	}
	if err := fn(d); err != nil {
		return err
	}
	if err := s.write(d); err != nil {
		return err
	}
	s.data, s.seen = d, fileState{}
	return nil
}

// ---------------------------------------------------------------- setup

// SetupState says whether the dashboard must first create an account
// (user == "") or let a user choose a new password after a reset.
func (s *Store) SetupState() (needed bool, user string) {
	d := s.load()
	if len(d.Users) == 0 {
		return true, ""
	}
	for _, n := range userNames(d) {
		if d.Users[n].PasswordHash == "" {
			return true, n
		}
	}
	return false, ""
}

// canSignIn reports whether somebody has a password and may use it.
func (s *Store) canSignIn() bool {
	for _, u := range s.load().Users {
		if u.PasswordHash != "" && !u.Disabled {
			return true
		}
	}
	return false
}

// Configured reports whether at least one account can log in.
func (s *Store) Configured() bool {
	needed, user := s.SetupState()
	return !needed || user != ""
}

// Setup creates the first account, or sets the new password of an account
// whose password was reset. It reports whether a new account was created
// (which then needs the cluster-admin role).
func (s *Store) Setup(name, password string) (created bool, err error) {
	if len(password) < MinPasswordLength {
		return false, ErrPasswordTooShort
	}
	hash := s.hashPassword(password)
	err = s.update(func(d *fileData) error {
		if len(d.Users) == 0 {
			if !ValidName(name) {
				return ErrBadName
			}
			now := s.now().UTC()
			d.Users[name] = &userRecord{PasswordHash: hash, Created: now, LastLogin: &now}
			created = true
			return nil
		}
		u := d.Users[name]
		if u == nil || u.PasswordHash != "" {
			return ErrConfigured
		}
		u.PasswordHash = hash
		return nil
	})
	return created, err
}

// ---------------------------------------------------------------- users

// Login checks a user's password and records the login.
func (s *Store) Login(name, password string) error {
	u := s.load().Users[name]
	if u == nil {
		u = &userRecord{} // checked like the others, see below
	}
	ok := verifyPassword(u.PasswordHash, password)
	// Nobody should learn from the time of an answer whether an account
	// exists. Without one there was nothing to compute, and only little for
	// an account from the time when hashes had fewer iterations.
	done, _, _ := parseHash(u.PasswordHash)
	if rest := s.iterations() - done; rest > 0 {
		_, _ = pbkdf2.Key(sha256.New, password, make([]byte, saltSize), rest, sha256.Size)
	}
	if !ok {
		return ErrWrongPassword
	}
	if u.Disabled {
		return ErrDisabled
	}
	return s.update(func(d *fileData) error {
		if u := d.Users[name]; u != nil {
			now := s.now().UTC()
			u.LastLogin = &now
		}
		return nil
	})
}

// Users lists the accounts.
func (s *Store) Users() []UserInfo {
	d := s.load()
	out := make([]UserInfo, 0, len(d.Users))
	for _, n := range userNames(d) {
		u := d.Users[n]
		out = append(out, UserInfo{Name: n, Created: u.Created, LastLogin: u.LastLogin, Disabled: u.Disabled, PasswordReset: u.PasswordHash == ""})
	}
	return out
}

// Exists reports whether there is a user or service account with this name,
// turned off or not.
func (s *Store) Exists(id Identity) bool {
	d := s.load()
	if id.Kind == KindServiceAccount {
		return d.ServiceAccounts[id.Name] != nil
	}
	return d.Users[id.Name] != nil
}

// CreateUser adds an account.
func (s *Store) CreateUser(name, password string) error {
	if !ValidName(name) {
		return ErrBadName
	}
	if len(password) < MinPasswordLength {
		return ErrPasswordTooShort
	}
	hash := s.hashPassword(password)
	return s.update(func(d *fileData) error {
		if d.Users[name] != nil {
			return ErrExists
		}
		d.Users[name] = &userRecord{PasswordHash: hash, Created: s.now().UTC()}
		return nil
	})
}

// setPassword replaces the password and ends everything that was obtained
// with the old one: sessions, which are bound to it, and the personal tokens
// of "flotilla login". Nothing lists those tokens, so this is how somebody
// locks out a lost laptop.
func (u *userRecord) setPassword(d *fileData, name, hash string) {
	u.PasswordHash = hash
	d.Tokens = dropTokens(d.Tokens, KindUser, name)
}

// SetPassword replaces a user's password (by an admin) and signs the user
// out everywhere.
func (s *Store) SetPassword(name, password string) error {
	if len(password) < MinPasswordLength {
		return ErrPasswordTooShort
	}
	hash := s.hashPassword(password)
	return s.update(func(d *fileData) error {
		u := d.Users[name]
		if u == nil {
			return ErrNotFound
		}
		u.setPassword(d, name, hash)
		return nil
	})
}

// ChangePassword replaces a user's own password after checking the
// current one. It signs the user out everywhere.
func (s *Store) ChangePassword(name, current, next string) error {
	before := ""
	if u := s.load().Users[name]; u != nil {
		before = u.PasswordHash
	}
	if !verifyPassword(before, current) {
		return ErrWrongPassword
	}
	if len(next) < MinPasswordLength {
		return ErrPasswordTooShort
	}
	hash := s.hashPassword(next)
	return s.update(func(d *fileData) error {
		u := d.Users[name]
		if u == nil || u.PasswordHash != before {
			return ErrWrongPassword // changed by somebody else in the meantime
		}
		u.setPassword(d, name, hash)
		return nil
	})
}

// SetDisabled turns an account off or on. Disabled users cannot log in and
// their sessions and tokens stop working.
func (s *Store) SetDisabled(name string, disabled bool) error {
	return s.update(func(d *fileData) error {
		u := d.Users[name]
		if u == nil {
			return ErrNotFound
		}
		u.Disabled = disabled
		return nil
	})
}

// Active reports whether an account exists and is not turned off.
func (s *Store) Active(id Identity) bool { return s.load().active(id) }

func (d *fileData) active(id Identity) bool {
	switch id.Kind {
	case KindSystem:
		return true
	case KindUser:
		u := d.Users[id.Name]
		return u != nil && !u.Disabled
	case KindServiceAccount:
		return d.ServiceAccounts[id.Name] != nil
	}
	return false
}

// DeleteUser removes an account, its personal tokens and its invites.
func (s *Store) DeleteUser(name string) error {
	return s.update(func(d *fileData) error {
		if d.Users[name] == nil {
			return ErrNotFound
		}
		delete(d.Users, name)
		d.Tokens = dropTokens(d.Tokens, KindUser, name)
		d.dropInvites(Identity{Kind: KindUser, Name: name})
		return nil
	})
}

// dropInvites deletes the invites of an account that is removed. They must
// not count again if somebody else gets an account with that name.
func (d *fileData) dropInvites(creator Identity) {
	d.Invites = slices.DeleteFunc(d.Invites, func(r *inviteRecord) bool { return r.creator() == creator })
}

func dropTokens(list []*tokenRecord, kind, name string) []*tokenRecord {
	out := list[:0]
	for _, t := range list {
		if t.Kind != kind || t.Name != name {
			out = append(out, t)
		}
	}
	return out
}

// ---------------------------------------------------------------- service accounts

// ServiceAccounts lists the service accounts.
func (s *Store) ServiceAccounts() []ServiceAccountInfo {
	d := s.load()
	names := make([]string, 0, len(d.ServiceAccounts))
	for n := range d.ServiceAccounts {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]ServiceAccountInfo, 0, len(names))
	for _, n := range names {
		sa := d.ServiceAccounts[n]
		count := 0
		for _, t := range d.Tokens {
			if t.Kind == KindServiceAccount && t.Name == n {
				count++
			}
		}
		out = append(out, ServiceAccountInfo{Name: n, Description: sa.Description, Created: sa.Created, Tokens: count})
	}
	return out
}

// CreateServiceAccount adds a service account and returns its first token.
func (s *Store) CreateServiceAccount(name, description string) (string, error) {
	if !ValidName(name) {
		return "", ErrBadName
	}
	var tok string
	err := s.update(func(d *fileData) error {
		if d.ServiceAccounts[name] != nil {
			return ErrExists
		}
		d.ServiceAccounts[name] = &serviceAccount{Description: description, Created: s.now().UTC()}
		tok = s.addToken(d, KindServiceAccount, name, "")
		return nil
	})
	return tok, err
}

// RotateServiceAccountToken replaces every token of a service account
// with a new one.
func (s *Store) RotateServiceAccountToken(name string) (string, error) {
	var tok string
	err := s.update(func(d *fileData) error {
		if d.ServiceAccounts[name] == nil {
			return ErrNotFound
		}
		d.Tokens = dropTokens(d.Tokens, KindServiceAccount, name)
		tok = s.addToken(d, KindServiceAccount, name, "")
		return nil
	})
	return tok, err
}

// DeleteServiceAccount removes a service account, its tokens and its
// invites.
func (s *Store) DeleteServiceAccount(name string) error {
	return s.update(func(d *fileData) error {
		if d.ServiceAccounts[name] == nil {
			return ErrNotFound
		}
		delete(d.ServiceAccounts, name)
		d.Tokens = dropTokens(d.Tokens, KindServiceAccount, name)
		d.dropInvites(Identity{Kind: KindServiceAccount, Name: name})
		return nil
	})
}

// ---------------------------------------------------------------- tokens

// CreateUserToken checks a user's password and returns a personal API
// token for the CLI.
func (s *Store) CreateUserToken(name, password, label string) (string, error) {
	if err := s.Login(name, password); err != nil {
		return "", err
	}
	var tok string
	err := s.update(func(d *fileData) error {
		tok = s.addToken(d, KindUser, name, label)
		return nil
	})
	return tok, err
}

// RevokeToken deletes one token (e.g. on "flotilla logout").
func (s *Store) RevokeToken(tok string) error {
	h := hashToken(tok)
	return s.update(func(d *fileData) error {
		out := d.Tokens[:0]
		for _, t := range d.Tokens {
			if t.Hash != h {
				out = append(out, t)
			}
		}
		d.Tokens = out
		return nil
	})
}

func (s *Store) addToken(d *fileData, kind, name, label string) string {
	tok := newToken("flu_")
	d.Tokens = append(d.Tokens, &tokenRecord{ID: randomString(6), Hash: hashToken(tok), Kind: kind, Name: name, Label: label, Created: s.now().UTC()})
	return tok
}

// Token returns the current cluster token.
func (s *Store) Token() string { return s.load().ClusterToken }

// CheckToken reports whether t is the cluster token (constant time).
func (s *Store) CheckToken(t string) bool {
	tok := s.Token()
	return tok != "" && subtle.ConstantTimeCompare([]byte(t), []byte(tok)) == 1
}

// LookupToken returns the identity a bearer token belongs to.
func (s *Store) LookupToken(tok string) (Identity, bool) {
	d := s.load()
	if d.ClusterToken != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(d.ClusterToken)) == 1 {
		return System, true
	}
	h := hashToken(tok)
	for _, t := range d.Tokens {
		if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(h)) != 1 {
			continue
		}
		id := Identity{Kind: t.Kind, Name: t.Name}
		if !d.active(id) {
			return Identity{}, false
		}
		return id, true
	}
	return Identity{}, false
}

// RegenerateToken replaces the cluster token. Agents on other computers
// must be restarted with the new token.
func (s *Store) RegenerateToken() (string, error) {
	var tok string
	err := s.update(func(d *fileData) error {
		d.ClusterToken = newToken("flt_")
		tok = d.ClusterToken
		return nil
	})
	return tok, err
}

// ---------------------------------------------------------------- invites

// CreateInvite makes a one-time sign-up link that gives the new account
// role (in project, or the whole cluster). It returns the secret token.
func (s *Store) CreateInvite(role, project string, by Identity, ttl time.Duration) (string, InviteInfo, error) {
	tok := newToken("inv_")
	now := s.now().UTC()
	rec := &inviteRecord{ID: randomString(6), Hash: hashToken(tok), Role: role, Project: project,
		CreatedBy: by.Name, CreatedByKind: by.Kind, Created: now, Expires: now.Add(ttl)}
	err := s.update(func(d *fileData) error {
		d.Invites = append(pruneInvites(d.Invites, now), rec)
		return nil
	})
	return tok, rec.info(), err
}

// Invites lists the invites that can still be used.
func (s *Store) Invites() []InviteInfo {
	d := s.load()
	now := s.now()
	var out []InviteInfo
	for _, r := range pruneInvites(d.Invites, now) {
		out = append(out, r.info())
	}
	return out
}

// DeleteInvite revokes an invite.
func (s *Store) DeleteInvite(id string) error {
	return s.update(func(d *fileData) error {
		for i, r := range d.Invites {
			if r.ID == id {
				d.Invites = append(d.Invites[:i], d.Invites[i+1:]...)
				return nil
			}
		}
		return ErrNotFound
	})
}

// LookupInvite returns the invite a token belongs to, if it can be used.
func (s *Store) LookupInvite(tok string) (InviteInfo, bool) {
	d := s.load()
	if r := findInvite(d.Invites, tok, s.now()); r != nil {
		return r.info(), true
	}
	return InviteInfo{}, false
}

// AcceptInvite creates an account from an invite and uses the invite up.
func (s *Store) AcceptInvite(tok, name, password string) (InviteInfo, error) {
	if !ValidName(name) {
		return InviteInfo{}, ErrBadName
	}
	if len(password) < MinPasswordLength {
		return InviteInfo{}, ErrPasswordTooShort
	}
	if _, ok := s.LookupInvite(tok); !ok {
		return InviteInfo{}, ErrInviteInvalid // before the expensive part
	}
	hash := s.hashPassword(password)
	var info InviteInfo
	err := s.update(func(d *fileData) error {
		r := findInvite(d.Invites, tok, s.now())
		if r == nil {
			return ErrInviteInvalid
		}
		if d.Users[name] != nil {
			return ErrExists
		}
		d.Users[name] = &userRecord{PasswordHash: hash, Created: s.now().UTC()}
		info = r.info()
		out := d.Invites[:0]
		for _, x := range d.Invites {
			if x != r {
				out = append(out, x)
			}
		}
		d.Invites = out
		return nil
	})
	return info, err
}

func findInvite(list []*inviteRecord, tok string, now time.Time) *inviteRecord {
	h := hashToken(tok)
	for _, r := range list {
		if subtle.ConstantTimeCompare([]byte(r.Hash), []byte(h)) == 1 && now.Before(r.Expires) {
			return r
		}
	}
	return nil
}

func pruneInvites(list []*inviteRecord, now time.Time) []*inviteRecord {
	var out []*inviteRecord // a new list: the given one may be shared, see load
	for _, r := range list {
		if now.Before(r.Expires) {
			out = append(out, r)
		}
	}
	return out
}

// ---------------------------------------------------------------- sessions

// NewSession returns a signed session value for a user and its expiry.
func (s *Store) NewSession(name string) (string, time.Time) {
	d := s.load()
	exp := s.now().Add(sessionLifetime)
	payload := base64.RawURLEncoding.EncodeToString([]byte(name)) + "." + strconv.FormatInt(exp.Unix(), 10)
	hash := ""
	if u := d.Users[name]; u != nil {
		hash = u.PasswordHash
	}
	return payload + "." + sign(d.SessionKey, payload, hash), exp
}

// ValidSession returns the user a session value belongs to. Sessions are
// bound to the user's password: changing it logs that user out everywhere.
func (s *Store) ValidSession(value string) (string, bool) {
	i := strings.LastIndexByte(value, '.')
	if i < 0 {
		return "", false
	}
	payload, sig := value[:i], value[i+1:]
	enc, expStr, ok := strings.Cut(payload, ".")
	if !ok {
		return "", false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || s.now().Unix() > exp {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return "", false
	}
	name := string(raw)
	d := s.load()
	u := d.Users[name]
	if u == nil || u.PasswordHash == "" || u.Disabled {
		return "", false
	}
	if !hmac.Equal([]byte(sig), []byte(sign(d.SessionKey, payload, u.PasswordHash))) {
		return "", false
	}
	return name, true
}

func sign(key, payload, passwordHash string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("session|" + payload + "|" + passwordHash))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// ---------------------------------------------------------------- helpers

const saltSize = 16

// iterations is the work that goes into the hash of a new password.
func (s *Store) iterations() int { return cmp.Or(s.HashIterations, defaultHashIterations) }

// hashPassword takes a noticeable part of a second on purpose, to slow down
// guessing. Do not call it while holding Store.mu, which every request needs.
func (s *Store) hashPassword(password string) string {
	iterations := s.iterations()
	salt := make([]byte, saltSize)
	_, _ = rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// parseHash takes apart what hashPassword has made. For anything else the
// number of iterations is 0.
func parseHash(encoded string) (iterations int, salt, key []byte) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return 0, nil, nil
	}
	iterations, err := strconv.Atoi(parts[1])
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	key, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || iterations < 1 || err1 != nil || err2 != nil {
		return 0, nil, nil
	}
	return iterations, salt, key
}

func verifyPassword(encoded, password string) bool {
	iterations, salt, want := parseHash(encoded)
	if iterations == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func newToken(prefix string) string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return prefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}
