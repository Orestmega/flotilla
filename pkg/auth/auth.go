// Package auth protects the flotilla API.
//
// There are two ways to authenticate:
//
//   - People use the web UI: they set a password on first start and get a
//     signed session cookie when they log in.
//   - Machines (agents and the CLI) send the cluster token as a bearer token.
//
// Everything lives in a small JSON file (auth.json) next to the state
// database, so it can be reset while the server is running.
package auth

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// FileName is the name of the auth file inside the data directory.
	FileName = "auth.json"

	// MinPasswordLength is the minimum accepted password length.
	MinPasswordLength = 8

	pbkdf2Iterations = 210_000
	sessionLifetime  = 30 * 24 * time.Hour
)

// Errors returned by the store.
var (
	ErrNotConfigured    = errors.New("no password has been set yet")
	ErrConfigured       = errors.New("a password is already set")
	ErrWrongPassword    = errors.New("wrong password")
	ErrPasswordTooShort = fmt.Errorf("password must be at least %d characters", MinPasswordLength)
)

type fileData struct {
	PasswordHash string `json:"passwordHash,omitempty"`
	SessionKey   string `json:"sessionKey"`
	ClusterToken string `json:"clusterToken"`
}

// Store manages the password, session signing key and cluster token.
type Store struct {
	path string
	mu   sync.Mutex
	now  func() time.Time
}

// Open loads (or creates) the auth file in dataDir.
func Open(dataDir string) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, FileName), now: time.Now}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.read()
	if err != nil {
		return nil, err
	}
	changed := false
	if d.SessionKey == "" {
		d.SessionKey = randomString(32)
		changed = true
	}
	if d.ClusterToken == "" {
		d.ClusterToken = newToken()
		changed = true
	}
	if changed {
		if err := s.write(d); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// TokenFile returns the token stored in dataDir without creating anything.
// The CLI uses it to talk to a server on the same machine.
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

// ResetPassword removes the password from the auth file in dataDir. The next
// visit to the web UI will ask for a new one.
func ResetPassword(dataDir string) error {
	s := &Store{path: filepath.Join(dataDir, FileName), now: time.Now}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.read()
	if err != nil {
		return err
	}
	d.PasswordHash = ""
	d.SessionKey = randomString(32) // log out every session
	return s.write(d)
}

func (s *Store) read() (fileData, error) {
	var d fileData
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return d, fmt.Errorf("parse %s: %w", s.path, err)
	}
	return d, nil
}

func (s *Store) write(d fileData) error {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) load() fileData {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.read()
	return d
}

// Configured reports whether a password has been set.
func (s *Store) Configured() bool { return s.load().PasswordHash != "" }

// Token returns the current cluster token.
func (s *Store) Token() string { return s.load().ClusterToken }

// CheckToken reports whether t is the cluster token (constant time).
func (s *Store) CheckToken(t string) bool {
	tok := s.Token()
	return tok != "" && subtle.ConstantTimeCompare([]byte(t), []byte(tok)) == 1
}

// RegenerateToken replaces the cluster token. Agents on other computers
// must be restarted with the new token.
func (s *Store) RegenerateToken() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.read()
	if err != nil {
		return "", err
	}
	d.ClusterToken = newToken()
	return d.ClusterToken, s.write(d)
}

// Setup sets the first password. It fails if one is already set.
func (s *Store) Setup(password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.read()
	if err != nil {
		return err
	}
	if d.PasswordHash != "" {
		return ErrConfigured
	}
	if len(password) < MinPasswordLength {
		return ErrPasswordTooShort
	}
	d.PasswordHash = hashPassword(password)
	return s.write(d)
}

// ChangePassword replaces the password after verifying the current one.
// Existing sessions are invalidated.
func (s *Store) ChangePassword(current, next string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.read()
	if err != nil {
		return err
	}
	if d.PasswordHash == "" {
		return ErrNotConfigured
	}
	if !verifyPassword(d.PasswordHash, current) {
		return ErrWrongPassword
	}
	if len(next) < MinPasswordLength {
		return ErrPasswordTooShort
	}
	d.PasswordHash = hashPassword(next)
	return s.write(d)
}

// CheckPassword verifies a password.
func (s *Store) CheckPassword(password string) error {
	d := s.load()
	if d.PasswordHash == "" {
		return ErrNotConfigured
	}
	if !verifyPassword(d.PasswordHash, password) {
		return ErrWrongPassword
	}
	return nil
}

// ---------------------------------------------------------------- sessions

// NewSession returns a signed session value and its expiry.
func (s *Store) NewSession() (string, time.Time) {
	d := s.load()
	exp := s.now().Add(sessionLifetime)
	payload := strconv.FormatInt(exp.Unix(), 10)
	return payload + "." + sign(d, payload), exp
}

// ValidSession reports whether a session value is authentic and not expired.
// Sessions are bound to the current password: changing it logs everyone out.
func (s *Store) ValidSession(value string) bool {
	payload, sig, ok := strings.Cut(value, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(payload, 10, 64)
	if err != nil || s.now().Unix() > exp {
		return false
	}
	d := s.load()
	if d.PasswordHash == "" {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(sign(d, payload)))
}

func sign(d fileData, payload string) string {
	mac := hmac.New(sha256.New, []byte(d.SessionKey))
	mac.Write([]byte("session|" + payload + "|" + d.PasswordHash))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// ---------------------------------------------------------------- passwords

func hashPassword(password string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, 32)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func newToken() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return "flt_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}
