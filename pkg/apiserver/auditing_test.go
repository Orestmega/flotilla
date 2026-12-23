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
