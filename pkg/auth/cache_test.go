package auth

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// age makes the auth file look like it was written a while ago, as it
// almost always is.
func age(t *testing.T, dir string) (path string, modified time.Time) {
	t.Helper()
	path, modified = filepath.Join(dir, FileName), time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	return path, modified
}

// The dashboard asks for many things every few seconds, and each request
// needs the accounts. Reading them from disk every time is wasteful.
func TestFileIsReadOnlyWhenItChanged(t *testing.T) {
	s, dir := newStore(t)
	path, modified := age(t, dir)
	token := s.Token()

	// Replace the content in a way that nobody can notice from the outside.
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), len(content)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	if got := s.Token(); got != token {
		t.Fatalf("the unchanged file was read again: token %q, want %q", got, token)
	}
}

// "flotilla reset-password" is another process. It has to work while the
// server is running, however quickly it follows other changes.
func TestChangesOfAnotherProcessAreNoticed(t *testing.T) {
	s, dir := newStore(t)
	if _, err := s.Setup("orest", "correct horse"); err != nil {
		t.Fatal(err)
	}
	for _, old := range []bool{false, true} {
		if old {
			age(t, dir)
		}
		session, _ := s.NewSession("orest")
		if _, ok := s.ValidSession(session); !ok {
			t.Fatal("a new session is not valid")
		}
		if _, err := ResetPassword(dir, "orest"); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.ValidSession(session); ok {
			t.Fatalf("the session survived the password reset (file written long ago: %v)", old)
		}
		if _, err := s.Setup("orest", "correct horse"); err != nil {
			t.Fatal(err)
		}
	}
}

// A mistake while editing the file by hand (or a moment in which it cannot
// be read) must not sign out every person and every computer.
func TestDamagedFileLocksNobodyOut(t *testing.T) {
	s, dir := newStore(t)
	if _, err := s.Setup("orest", "correct horse"); err != nil {
		t.Fatal(err)
	}
	session, _ := s.NewSession("orest")
	token := s.Token()
	path := filepath.Join(dir, FileName)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	broken := append([]byte("{,"), good...)
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, ok := s.ValidSession(session); !ok {
		t.Error("people were signed out")
	}
	if id, ok := s.LookupToken(token); !ok || id != System {
		t.Error("agents were locked out")
	}
	if needed, _ := s.SetupState(); needed {
		t.Error("the dashboard offers to create the first account again")
	}
	// Nothing may be written over the file somebody is working on.
	if err := s.CreateUser("olena", "password1"); err == nil {
		t.Error("changed a file that cannot be read")
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, broken) {
		t.Error("the damaged file was overwritten")
	}

	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser("olena", "password1"); err != nil {
		t.Errorf("after the repair: %v", err)
	}
}

// Requests read accounts while others change them (run with -race).
func TestConcurrentReadsAndChanges(t *testing.T) {
	s, _ := newStore(t)
	token, err := s.CreateServiceAccount("ci", "")
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, ok := s.LookupToken(token); !ok {
					t.Error("the token stopped working")
					return
				}
				s.Invites()
				s.ServiceAccounts()
			}
		}()
	}
	for range 20 {
		_, inv, err := s.CreateInvite("view", "", "orest", time.Hour)
		if err != nil {
			t.Error(err)
		}
		if err := s.DeleteInvite(inv.ID); err != nil && !errors.Is(err, ErrNotFound) {
			t.Error(err)
		}
	}
	close(stop)
	readers.Wait()
}

// The file is replaced under a running server while requests come in. None
// of them may find it missing or half written.
func TestReadsWhileAnotherProcessWrites(t *testing.T) {
	s, dir := newStore(t)
	token := s.Token()
	other := &Store{path: filepath.Join(dir, FileName), now: time.Now} // "another process"
	done := make(chan error, 1)
	go func() {
		for range 60 {
			if _, _, err := other.CreateInvite("view", "", "orest", time.Hour); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("the other process could not write: %v", err)
			}
			return
		default:
		}
		if _, ok := s.LookupToken(token); !ok {
			t.Fatal("a request was refused while the file was being replaced")
		}
	}
}
