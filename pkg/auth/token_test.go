package auth

import (
	"testing"
)

// "flotilla login" hands out a token for a password, and nothing lists the
// tokens of a user. So a new password has to be enough to lock out a lost
// laptop, or somebody who learned the old one.
func TestNewPasswordRevokesTokens(t *testing.T) {
	cases := map[string]func(s *Store, dir string) error{
		"changed by the user": func(s *Store, _ string) error {
			return s.ChangePassword("olena", "password1", "password2")
		},
		"set by an admin": func(s *Store, _ string) error {
			return s.SetPassword("olena", "password2")
		},
		"flotilla reset-password": func(_ *Store, dir string) error {
			_, err := ResetPassword(dir, "olena")
			return err
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s, dir := newStore(t)
			for _, user := range []string{"olena", "taras"} {
				if err := s.CreateUser(user, "password1"); err != nil {
					t.Fatal(err)
				}
			}
			olena, err := s.CreateUserToken("olena", "password1", "laptop")
			if err != nil {
				t.Fatal(err)
			}
			taras, err := s.CreateUserToken("taras", "password1", "laptop")
			if err != nil {
				t.Fatal(err)
			}
			ci, err := s.CreateServiceAccount("olena", "same name, another kind")
			if err != nil {
				t.Fatal(err)
			}
			if err := change(s, dir); err != nil {
				t.Fatal(err)
			}
			if _, ok := s.LookupToken(olena); ok {
				t.Error("a token made with the old password still works")
			}
			if _, ok := s.LookupToken(taras); !ok {
				t.Error("somebody else's token was revoked")
			}
			if _, ok := s.LookupToken(ci); !ok {
				t.Error("a service account's token was revoked")
			}
		})
	}
}
