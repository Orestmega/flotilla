package auth

import (
	"encoding/json"
	"net/http"
	"testing"
)

// "flotilla reset-password" lets one person choose a new password at the
// computer running flotilla. Until they do, everybody else must still be
// able to sign in: the dashboard shows the sign-in form only if the server
// calls itself configured.
func TestStatusWhileAPasswordIsReset(t *testing.T) {
	s, dir := newStore(t)
	x := tester{t, NewHTTP(s, &fakeAccess{}).Handler()}
	remote := func(r *http.Request) { r.RemoteAddr, r.Host = "192.168.1.50:5555", "192.168.1.2:7070" }
	local := func(*http.Request) {}
	expect := func(when string, from func(*http.Request), want statusResponse) {
		t.Helper()
		var got statusResponse
		if err := json.Unmarshal(x.do("GET", "/api/auth/status", "", from).Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		want.MinLength = MinPasswordLength
		if got != want {
			t.Errorf("%s:\n got %+v\nwant %+v", when, got, want)
		}
	}
	reset := func(name string) {
		t.Helper()
		if _, err := ResetPassword(dir, name); err != nil {
			t.Fatal(err)
		}
	}

	expect("no account, here", local, statusResponse{SetupAllowed: true})
	expect("no account, elsewhere", remote, statusResponse{})
	_, _ = s.Setup("boss", "correct horse")
	expect("one account, here", local, statusResponse{Configured: true, SetupAllowed: true})
	expect("one account, elsewhere", remote, statusResponse{Configured: true})
	reset("boss")
	expect("the only password is reset, here", local, statusResponse{SetupAllowed: true, SetupUser: "boss"})
	expect("the only password is reset, elsewhere", remote, statusResponse{})
	_ = s.CreateUser("olena", "password1")
	expect("one of two passwords is reset, here", local, statusResponse{SetupAllowed: true, SetupUser: "boss"})
	expect("one of two passwords is reset, elsewhere", remote, statusResponse{Configured: true})
	_ = s.SetDisabled("olena", true)
	expect("the other account is turned off, elsewhere", remote, statusResponse{})
}
