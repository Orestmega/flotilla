package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseCPU(t *testing.T) {
	cases := map[string]CPU{"": 0, "250m": 250, "0.5": 500, "2": 2000, "1.25": 1250, "1500m": 1500}
	for in, want := range cases {
		got, err := ParseCPU(in)
		if err != nil || got != want {
			t.Errorf("ParseCPU(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"abc", "-1", "1x", "m"} {
		if _, err := ParseCPU(bad); err == nil {
			t.Errorf("ParseCPU(%q) succeeded, want error", bad)
		}
	}
}

func TestParseMemory(t *testing.T) {
	cases := map[string]Memory{"128Mi": 128 << 20, "1Gi": 1 << 30, "1.5Gi": 3 << 29, "500M": 500e6, "1024": 1024, "2k": 2000}
	for in, want := range cases {
		got, err := ParseMemory(in)
		if err != nil || got != want {
			t.Errorf("ParseMemory(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := ParseMemory("lots"); err == nil {
		t.Error("expected error for invalid memory")
	}
}

func TestQuantityJSONRoundTrip(t *testing.T) {
	var r ResourceList
	if err := json.Unmarshal([]byte(`{"cpu": 0.25, "memory": "64Mi"}`), &r); err != nil {
		t.Fatal(err)
	}
	if r.CPU != 250 || r.Memory != 64<<20 {
		t.Fatalf("unexpected %+v", r)
	}
	b, _ := json.Marshal(r)
	if string(b) != `{"cpu":"250m","memory":"64Mi"}` {
		t.Fatalf("marshal = %s", b)
	}
}

func TestIntOrPercent(t *testing.T) {
	cases := []struct {
		v       IntOrPercent
		total   int
		roundUp bool
		want    int
	}{
		{"25%", 4, true, 1}, {"25%", 5, true, 2}, {"25%", 5, false, 1}, {"2", 10, false, 2}, {"", 3, true, 0},
	}
	for _, c := range cases {
		got, err := c.v.Resolve(c.total, c.roundUp)
		if err != nil || got != c.want {
			t.Errorf("%q.Resolve(%d,%v) = %d, %v; want %d", c.v, c.total, c.roundUp, got, err, c.want)
		}
	}
	var v IntOrPercent
	if err := json.Unmarshal([]byte(`3`), &v); err != nil || v != "3" {
		t.Fatalf("unmarshal number: %q %v", v, err)
	}
}

func TestSelector(t *testing.T) {
	labels := map[string]string{"app": "web", "tier": "front"}
	cases := map[string]bool{
		"":                    true,
		"app=web":             true,
		"app==web,tier=front": true,
		"app=db":              false,
		"tier!=back":          true,
		"tier!=front":         false,
		"app":                 true,
		"!canary":             true,
		"canary":              false,
	}
	for q, want := range cases {
		sel, err := ParseSelector(q)
		if err != nil {
			t.Fatalf("parse %q: %v", q, err)
		}
		if got := sel.Matches(labels); got != want {
			t.Errorf("%q matches = %v, want %v", q, got, want)
		}
	}
}

func newDeployment() *Deployment {
	return &Deployment{
		Metadata: ObjectMeta{Name: "web"},
		Spec: DeploymentSpec{
			Template: PodTemplate{Spec: PodSpec{
				Command:        []string{"./web"},
				Ports:          []PortSpec{{Name: "http"}},
				ReadinessProbe: &Probe{HTTPGet: &HTTPGetAction{Port: "http"}},
			}},
		},
	}
}

func TestDeploymentDefaultsAndValidation(t *testing.T) {
	d := newDeployment()
	SetDefaults(d)
	if err := Validate(d); err != nil {
		t.Fatalf("valid deployment rejected: %v", err)
	}
	if d.DesiredReplicas() != 1 || d.Spec.Selector["app"] != "web" || d.Spec.Strategy.Type != RollingUpdateStrategy {
		t.Fatalf("defaults not applied: %+v", d.Spec)
	}
	if d.Spec.Template.Spec.ReadinessProbe.PeriodSeconds == 0 || d.Spec.Template.Spec.RestartPolicy != RestartAlways {
		t.Fatal("pod defaults not applied")
	}
	surge, unavail := RollingParams(d)
	if surge != 1 || unavail != 0 {
		t.Fatalf("RollingParams = %d,%d", surge, unavail)
	}
}

func TestValidationErrors(t *testing.T) {
	d := newDeployment()
	d.Metadata.Name = "Bad_Name"
	d.Spec.Template.Spec.Command = nil
	d.Spec.Template.Spec.LivenessProbe = &Probe{HTTPGet: &HTTPGetAction{Port: "metrics"}}
	d.Spec.Selector = map[string]string{"app": "other"}
	SetDefaults(d)
	err := Validate(d)
	if err == nil {
		t.Fatal("expected validation errors")
	}
	for _, want := range []string{"metadata.name", "command: required", `port "metrics" is not declared`, "does not match template labels"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestTemplateHashStable(t *testing.T) {
	a := newDeployment()
	b := newDeployment()
	if TemplateHash(&a.Spec.Template) != TemplateHash(&b.Spec.Template) {
		t.Fatal("hash differs for equal templates")
	}
	b.Spec.Template.Spec.Env = []EnvVar{{Name: "V", Value: "2"}}
	if TemplateHash(&a.Spec.Template) == TemplateHash(&b.Spec.Template) {
		t.Fatal("hash equal for different templates")
	}
}

func TestPodDisplayStatus(t *testing.T) {
	p := &Pod{}
	if p.DisplayStatus() != "Pending" {
		t.Fatal(p.DisplayStatus())
	}
	p.Status = PodStatus{Phase: PodRunning, Reason: "CrashLoopBackOff"}
	if p.DisplayStatus() != "CrashLoopBackOff" {
		t.Fatal(p.DisplayStatus())
	}
}

// TestTemplateEncodingIsStable guards against restarting every app after an
// upgrade: new optional fields must not appear in the JSON of templates that
// do not use them, because the template hash is computed from it.
func TestTemplateEncodingIsStable(t *testing.T) {
	tmpl := PodTemplate{Spec: PodSpec{Command: []string{"app"}, Env: []EnvVar{{Name: "A", Value: "1"}}}}
	b, _ := json.Marshal(tmpl)
	want := `{"metadata":{},"spec":{"command":["app"],"env":[{"name":"A","value":"1"}],"resources":{"requests":{}}}}`
	if string(b) != want {
		t.Fatalf("template encoding changed:\n got  %s\n want %s", b, want)
	}
}

func TestSchedules(t *testing.T) {
	for s, ok := range map[string]bool{
		"*/5 * * * *":  true,
		"@daily":       true,
		"@every 10m":   true,
		"0 0 29 2 *":   true, // comes every four years
		"0 0 31 * *":   true, // is left out in short months
		"":             false,
		"hourly":       false,
		"0 0 30 2 *":   false,
		"0 0 31 4,6 *": false,
	} {
		if _, err := ParseSchedule(s); (err == nil) != ok {
			t.Errorf("%q: %v", s, err)
		}
	}
}
