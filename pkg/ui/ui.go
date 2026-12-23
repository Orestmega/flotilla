// Package ui serves the embedded web dashboard.
package ui

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
)

//go:embed static
var static embed.FS

// Handler serves the dashboard's static files. Browsers must revalidate
// them so an upgraded flotilla never runs with stale scripts; an unchanged
// dashboard costs them only a short "304 Not Modified" per file.
//
// All files share one ETag, so an open page can also tell from it that the
// dashboard was upgraded (see checkVersion in app.js).
func Handler() http.Handler {
	sub, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	tag := `"` + fingerprint(sub) + `"`
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", tag)
		files.ServeHTTP(w, r)
	})
}

// fingerprint hashes the names and contents of all files.
func fingerprint(files fs.FS) string {
	sum := sha256.New()
	err := fs.WalkDir(files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		_, _ = sum.Write([]byte(path + "\x00"))
		_, _ = sum.Write(data)
		return nil
	})
	if err != nil {
		panic(err) // the files are part of the binary
	}
	return hex.EncodeToString(sum.Sum(nil)[:12])
}
