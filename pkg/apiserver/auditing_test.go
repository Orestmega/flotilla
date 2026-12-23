package apiserver

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Orestmega/flotilla/pkg/api"
)

// withEnv returns a deployment whose app has the variable name=value.
func withEnv(name, value string) *api.Deployment {
	d := &api.Deployment{Metadata: api.ObjectMeta{Name: "web"}}
	d.Spec.Template.Spec.Env = []api.EnvVar{{Name: name, Value: value}}
	return d
}

func TestChangeDetailsAreReadableInEveryLanguage(t *testing.T) {
	got := describeChange(withEnv("GREETING", ""), withEnv("GREETING", strings.Repeat("Привіт від флотилії! ", 5)))
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "флоти...") {
		t.Errorf("got %q", got)
	}
}

// Not everybody keeps passwords in a Secret. The log is a plain file that
// remembers old values, so a password that was replaced because it leaked
// must not live on in it.
func TestChangeDetailsHidePasswords(t *testing.T) {
	git := func(url string) *api.Deployment {
		d := withEnv("A", "b")
		d.Spec.Template.Spec.Source = &api.SourceSpec{Git: &api.GitSource{URL: url}}
		return d
	}
	config := func(key, value string) *api.ConfigMap { return &api.ConfigMap{Data: map[string]string{key: value}} }
	ref := func(secret string) *api.Deployment {
		d := withEnv("DB_PASSWORD", "")
		d.Spec.Template.Spec.Env[0].ValueFrom = &api.EnvVarSource{SecretKeyRef: &api.KeyRef{Name: secret, Key: "password"}}
		return d
	}
	cases := []struct {
		name      string
		cur, next api.Object
		want      string
	}{
		{"password", withEnv("DB_PASSWORD", "hunter2"), withEnv("DB_PASSWORD", "hunter3"), "env DB_PASSWORD changed"},
		{"token", withEnv("TELEGRAM_BOT_TOKEN", "hunter2"), withEnv("TELEGRAM_BOT_TOKEN", "hunter3"), "env TELEGRAM_BOT_TOKEN changed"},
		{"key", withEnv("STRIPE_API_KEY", "hunter2"), withEnv("STRIPE_API_KEY", "hunter3"), "env STRIPE_API_KEY changed"},
		{"new variable", withEnv("OTHER", "x"), withEnv("smtp-pass", "hunter3"), "env OTHER: x → —, env smtp-pass changed"},
		{"database address", withEnv("DATABASE_URL", "postgres://shop:hunter2@db/shop"), withEnv("DATABASE_URL", "postgres://shop:hunter3@db2/shop"),
			"env DATABASE_URL: postgres://***@db/shop → postgres://***@db2/shop"},
		{"private repository", git("https://github.com/a/b"), git("https://me:hunter2@github.com/a/b"),
			"source.git.url: https://github.com/a/b → https://***@github.com/a/b"},
		{"config", config("smtp_password", "hunter2"), config("smtp_password", "hunter3"), "smtp_password changed"},
		{"reference to a secret", ref("db"), ref("db2"), "env DB_PASSWORD.valueFrom.secretKeyRef.name: db → db2"},
		{"harmless", withEnv("MONKEY", "a@b"), withEnv("MONKEY", "c@d"), "env MONKEY: a@b → c@d"},
	}
	for _, c := range cases {
		got := describeChange(c.cur, c.next)
		if got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
