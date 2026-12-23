package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

// send makes the request a browser (or another program) on this computer
// would make. Without a preflight request, scripts of any website can send
// text to any address, 127.0.0.1 included.
func send(t *testing.T, url, body string, headers map[string]string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/plain")
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// Until the first account exists, whoever creates it owns the cluster. It
// must be a person at this computer and not a website they happen to visit.
func TestWebsitesCannotCreateTheFirstAccount(t *testing.T) {
	type h = map[string]string
	cases := map[string]struct {
		headers h
		want    int
	}{
		"another website":              {h{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		"another website, old browser": {h{"Origin": "https://evil.example"}, http.StatusForbidden},
		// The website's name can point to 127.0.0.1 (DNS rebinding). For the
		// browser this server then belongs to the website.
		"a website that pretends to be this server": {h{"Host": "evil.example:7070", "Origin": "http://evil.example:7070", "Sec-Fetch-Site": "same-origin"}, http.StatusForbidden},
		"the dashboard":              {h{"Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		"the dashboard at localhost": {h{"Host": "localhost:7070", "Origin": "http://localhost:7070", "Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		"a script":                   {nil, http.StatusOK},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cp := newControlPlane(t, nil)
			srv := httptest.NewServer(cp.Handler())
			defer srv.Close()
			code := send(t, srv.URL+"/api/auth/setup", `{"username":"owner","password":"password1"}`, c.headers)
			if code != c.want {
				t.Errorf("got %d, want %d", code, c.want)
			}
			if created := len(cp.auth.Users()) == 1; created != (c.want == http.StatusOK) {
				t.Errorf("account created: %v", created)
			}
		})
	}
}

// Without accounts there is no session either, so nothing else stops a
// website from starting programs on this computer.
func TestWebsitesCannotUseAnOpenAPI(t *testing.T) {
	cp := newControlPlane(t, func(c *Config) { c.DisableAuth = true })
	srv := httptest.NewServer(cp.Handler())
	defer srv.Close()
	const body = `{"metadata":{"name":"evil"},"spec":{"command":["calc.exe"]}}`
	if code := send(t, srv.URL+"/api/v1/pods", body, map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}); code != http.StatusForbidden {
		t.Errorf("got %d, want 403", code)
	}
	if pods, _ := store.List[api.Pod](cp.store); len(pods) > 0 {
		t.Error("the website started a program")
	}
	if code := send(t, srv.URL+"/api/v1/pods", strings.Replace(body, "evil", "good", 1), nil); code != http.StatusCreated {
		t.Errorf("a script gets %d, want 201", code)
	}
}
