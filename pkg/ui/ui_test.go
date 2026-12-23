package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(t *testing.T, path string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, req)
	return rec
}

func TestServesDashboard(t *testing.T) {
	for path, want := range map[string]string{"/": "text/html", "/js/app.js": "text/javascript", "/style.css": "text/css"} {
		rec := get(t, path, nil)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("GET %s: status %d, %d bytes", path, rec.Code, rec.Body.Len())
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, want) {
			t.Errorf("GET %s: content type %q, want %q", path, got, want)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s: Cache-Control %q", path, got)
		}
	}
	if rec := get(t, "/js/nope.js", nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing file: status %d", rec.Code)
	}
}

func TestUnchangedFilesAreNotSentAgain(t *testing.T) {
	tag := get(t, "/", nil).Header().Get("ETag")
	if tag == "" {
		t.Fatal("no ETag")
	}
	rec := get(t, "/js/app.js", http.Header{"If-None-Match": {tag}})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("same version: status %d, %d bytes", rec.Code, rec.Body.Len())
	}
	rec = get(t, "/js/app.js", http.Header{"If-None-Match": {`"older"`}})
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("other version: status %d, %d bytes", rec.Code, rec.Body.Len())
	}
}

func TestFingerprintFollowsContentAndNames(t *testing.T) {
	file := func(name, data string) fstest.MapFS { return fstest.MapFS{name: {Data: []byte(data)}} }
	base := fingerprint(file("a.js", "1"))
	if base != fingerprint(file("a.js", "1")) {
		t.Error("the same files must give the same fingerprint")
	}
	if base == fingerprint(file("a.js", "2")) || base == fingerprint(file("b.js", "1")) {
		t.Error("a changed or renamed file must change the fingerprint")
	}
}
