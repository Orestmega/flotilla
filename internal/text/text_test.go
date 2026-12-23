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
