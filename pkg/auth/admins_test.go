package auth

import (
	"errors"
	"net/http"
	"sync"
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

// Two admins who remove each other at the same moment must not leave a
// cluster that nobody can manage.
func TestAdminsCannotRemoveEachOther(t *testing.T) {
	s, _ := newStore(t)
	_, _ = s.Setup("anna", "correct horse")
	_ = s.CreateUser("bohdan", "password1")
	access := &fakeAccess{roles: map[string]string{"anna": "cluster-admin", "bohdan": "cluster-admin"}}
	x := tester{t, NewHTTP(s, access).Handler()}
	for range 50 { // it takes some luck to meet at the wrong moment
		var wg sync.WaitGroup
		start := make(chan struct{})
		for me, other := range map[string]string{"anna": "bohdan", "bohdan": "anna"} {
			session := asUser(s, me)
			wg.Go(func() {
				<-start
				x.do("PUT", "/api/auth/users/"+other, `{"disabled":true}`, session)
			})
		}
		close(start)
		wg.Wait()
		if !s.Active(Identity{KindUser, "anna"}) && !s.Active(Identity{KindUser, "bohdan"}) {
			t.Fatal("no admin is left")
		}
		_ = s.SetDisabled("anna", false)
		_ = s.SetDisabled("bohdan", false)
	}
}
