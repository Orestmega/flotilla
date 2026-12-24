package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

func TestParseManifestMultiDoc(t *testing.T) {
	src := `
# comment-only documents are ignored
---
apiVersion: flotilla/v1
kind: Deployment
metadata:
  name: web
spec:
  replicas: 2
  template:
    spec:
      command: ["./web"]
      resources:
        requests: {cpu: 500m, memory: 128Mi}
---
kind: Service
metadata: {name: web}
spec:
  selector: {app: web}
  ports: [{port: 8080}]
`
	objs, err := api.ParseManifest([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 {
		t.Fatalf("got %d objects", len(objs))
	}
	d, ok := objs[0].(*api.Deployment)
	if !ok || *d.Spec.Replicas != 2 || d.Spec.Template.Spec.Resources.Requests.CPU != 500 {
		t.Fatalf("deployment not parsed correctly: %+v", objs[0])
	}
	if s, ok := objs[1].(*api.Service); !ok || s.Spec.Ports[0].Port != 8080 {
		t.Fatalf("service not parsed correctly: %+v", objs[1])
	}
}

// What followed "--- # comment" was left out, and nobody was told.
func TestParseManifestReadsOnAfterACommentedSeparator(t *testing.T) {
	for _, separator := range []string{"---", "--- # the settings", "---\t# the settings", "---  \r", "--- # the settings\r", "---\n# the settings"} {
		objs, err := api.ParseManifest([]byte("kind: Deployment\nmetadata: {name: web}\n" + separator + "\nkind: ConfigMap\nmetadata: {name: web}\n"))
		if err != nil || len(objs) != 2 {
			t.Errorf("%q: %d objects (%v), want 2", separator, len(objs), err)
		}
	}
}

func TestParseManifestRejectsTypos(t *testing.T) {
	_, err := api.ParseManifest([]byte("kind: Deployment\nmetadata: {name: web}\nspec:\n  replica: 3\n"))
	if err == nil || !strings.Contains(err.Error(), "replica") {
		t.Fatalf("expected unknown field error, got %v", err)
	}
	if _, err := api.ParseManifest([]byte("kind: Banana\nmetadata: {name: x}\n")); err == nil {
		t.Fatal("expected unknown kind error")
	}
}

func TestParseTarget(t *testing.T) {
	cases := []struct {
		args       []string
		def        string
		kind, name string
	}{
		{[]string{"deploy/web"}, "", api.KindDeployment, "web"},
		{[]string{"pods", "p1"}, "", api.KindPod, "p1"},
		{[]string{"web"}, "deployment", api.KindDeployment, "web"},
	}
	for _, c := range cases {
		ri, name, err := parseTarget(c.args, c.def)
		if err != nil || ri.Kind != c.kind || name != c.name {
			t.Errorf("parseTarget(%v) = %s %s %v", c.args, ri.Kind, name, err)
		}
	}
	if _, _, err := parseTarget([]string{"web"}, ""); err == nil {
		t.Error("expected error without kind")
	}
}

func TestHumanDuration(t *testing.T) {
	cases := map[time.Duration]string{
		5 * time.Second:   "5s",
		150 * time.Second: "2m30s",
		30 * time.Minute:  "30m",
		5 * time.Hour:     "5h",
		72 * time.Hour:    "3d",
	}
	for d, want := range cases {
		if got := humanDuration(d); got != want {
			t.Errorf("humanDuration(%s) = %s, want %s", d, got, want)
		}
	}
}
