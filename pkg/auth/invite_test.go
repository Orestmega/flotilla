package auth

import (
	"net/http"
	"testing"
	"time"
)

// Version 0.1.0 did not write what kind of account made an invite. Links
// people already sent to somebody must survive the update.
func TestInvitesOfOlderVersionsKeepWorking(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Setup("boss", "correct horse"); err != nil {
		t.Fatal(err)
	}
	x := tester{t, NewHTTP(s, &fakeAccess{roles: map[string]string{"boss": "cluster-admin"}}).Handler()}
	cases := map[string]struct {
		creator string
		want    int
	}{
		"made in the dashboard":        {"boss", http.StatusOK},
		"made by the CLI":              {System.Name, http.StatusOK},
		"made by somebody who is gone": {"nobody", http.StatusGone},
	}
	for name, c := range cases {
		tok, _, err := s.CreateInvite("view", "", Identity{Name: c.creator}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if rec := x.do("GET", "/api/auth/invites/lookup?token="+tok, ""); rec.Code != c.want {
			t.Errorf("%s: got %d, want %d", name, rec.Code, c.want)
		}
	}
}
