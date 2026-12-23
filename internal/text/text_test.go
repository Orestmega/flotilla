package text

import "testing"

func TestShorten(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"", 5, ""},
		{"short", 5, "short"},
		{"longer", 5, "lo..."},
		{"привіт", 6, "привіт"}, // six characters, twelve bytes
		{"привіт усім", 8, "приві..."},
		{"ok 🚀🚀🚀", 5, "ok..."},
		{"anything", 2, "..."},
	}
	for _, c := range cases {
		if got := Shorten(c.in, c.n); got != c.want {
			t.Errorf("Shorten(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

func TestHideCredentials(t *testing.T) {
	for in, want := range map[string]string{
		"https://me:s3cret@github.com/a/b":              "https://***@github.com/a/b",
		"https://token@github.com/a/b":                  "https://***@github.com/a/b",
		"postgres://u:p@ss@db/shop":                     "postgres://***@db/shop", // not encoded, but common
		"failed: 'https://u:p@h/x' and 'http://u:p@h/'": "failed: 'https://***@h/x' and 'http://***@h/'",
		"https://github.com/@someone/x":                 "https://github.com/@someone/x",
		"git@github.com:a/b.git":                        "git@github.com:a/b.git",
		"write to me@example.com":                       "write to me@example.com",
	} {
		if got := HideCredentials(in); got != want {
			t.Errorf("HideCredentials(%q) = %q, want %q", in, got, want)
		}
	}
}
