package auth

import (
	"errors"
	"net/http"
	"testing"
)

// If the roles of a deleted account cannot be removed, trying again must
// finish the job. Otherwise they wait for the next person with that name.
func TestDeletingAnAccountCanBeRepeated(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("boss", "correct horse")
	_ = s.CreateUser("olena", "password1")
	if _, err := s.CreateServiceAccount("ci", ""); err != nil {
		t.Fatal(err)
	}
	access := &fakeAccess{roles: map[string]string{"boss": "cluster-admin", "olena": "edit", "ci": "edit"}}
	x := tester{t, NewHTTP(s, access).Handler()}
	for name, path := range map[string]string{"olena": "/api/auth/users/olena", "ci": "/api/auth/serviceaccounts/ci"} {
		access.forgetErr = errors.New("disk full")
		if rec := x.do("DELETE", path, "", asUser(s, "boss")); rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s: first attempt: %d", name, rec.Code)
		}
		access.forgetErr = nil
		if rec := x.do("DELETE", path, "", asUser(s, "boss")); rec.Code != http.StatusOK {
			t.Errorf("%s: second attempt: %d %s", name, rec.Code, rec.Body)
		}
		if access.roles[name] != "" {
			t.Errorf("%s: the roles are still there", name)
		}
	}
	if len(s.Users()) != 1 || len(s.ServiceAccounts()) != 0 {
		t.Errorf("accounts left: %v %v", s.Users(), s.ServiceAccounts())
	}
	if rec := x.do("DELETE", "/api/auth/users/nobody", "", asUser(s, "boss")); rec.Code != http.StatusNotFound {
		t.Errorf("unknown account: %d", rec.Code)
	}
}
