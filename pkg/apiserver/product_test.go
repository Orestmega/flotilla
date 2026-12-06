package apiserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/apiserver"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

func setupWith(t *testing.T, opts apiserver.Options) (*httptest.Server, *client.Client) {
	t.Helper()
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(apiserver.New(s, events.NewRecorder(100), slog.New(slog.NewTextHandler(io.Discard, nil)), opts))
	t.Cleanup(func() {
		srv.Close()
		_ = s.Close()
	})
	return srv, client.New(srv.URL)
}

const manifest = `
apiVersion: flotilla/v1
kind: Deployment
metadata: {name: web}
spec:
  replicas: 2
  template:
    spec:
      command: ["./web"]
      ports: [{name: http}]
---
kind: Service
metadata: {name: web}
spec:
  selector: {app: web}
  ports: [{name: http, port: 8080}]
`

func apply(t *testing.T, srv *httptest.Server, body string) (int, []apiserver.ApplyResult) {
	t.Helper()
	resp, err := http.Post(srv.URL+"/api/v1/apply", "application/yaml", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Results []apiserver.ApplyResult `json:"results"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out.Results
}

func TestApplyCreateUpdateUnchanged(t *testing.T) {
	srv, c := setupWith(t, apiserver.Options{})
	code, res := apply(t, srv, manifest)
	if code != 200 || len(res) != 2 || res[0].Action != "created" || res[1].Action != "created" {
		t.Fatalf("first apply: %d %+v", code, res)
	}
	if _, res = apply(t, srv, manifest); res[0].Action != "unchanged" || res[1].Action != "unchanged" {
		t.Fatalf("second apply: %+v", res)
	}
	if _, res = apply(t, srv, strings.Replace(manifest, "replicas: 2", "replicas: 3", 1)); res[0].Action != "configured" {
		t.Fatalf("changed apply: %+v", res)
	}
	var d api.Deployment
	if err := c.Get(context.Background(), "deployments", "web", &d); err != nil || d.DesiredReplicas() != 3 {
		t.Fatalf("deployment not updated: %v %d", err, d.DesiredReplicas())
	}
}

func TestApplyReportsErrors(t *testing.T) {
	srv, _ := setupWith(t, apiserver.Options{})
	code, res := apply(t, srv, "kind: Deployment\nmetadata: {name: Bad_Name}\nspec: {template: {spec: {command: [x]}}}\n")
	if code != http.StatusUnprocessableEntity || len(res) != 1 || res[0].Action != "failed" || res[0].Error == "" {
		t.Fatalf("invalid object: %d %+v", code, res)
	}
	resp, _ := http.Post(srv.URL+"/api/v1/apply", "application/yaml", strings.NewReader("kind: [unclosed"))
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("broken YAML: %d", resp.StatusCode)
	}
}

func TestManifestFormat(t *testing.T) {
	srv, _ := setupWith(t, apiserver.Options{})
	apply(t, srv, manifest)
	resp, err := http.Get(srv.URL + "/api/v1/deployments/web?format=manifest")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	text := string(b)
	if !strings.Contains(text, "kind: Deployment") || strings.Contains(text, "status:") || strings.Contains(text, "uid:") {
		t.Fatalf("manifest should be clean YAML:\n%s", text)
	}
	// The manifest can be applied back unchanged.
	if _, res := apply(t, srv, text); res[0].Action != "unchanged" {
		t.Fatalf("round trip changed the object: %+v", res)
	}
}

func TestDemoEndpoint(t *testing.T) {
	srv, c := setupWith(t, apiserver.Options{DemoCommand: []string{"flotilla", "demo-app"}})
	resp, err := http.Post(srv.URL+"/api/v1/demo", "application/json", bytes.NewReader(nil))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("demo: %d", resp.StatusCode)
	}
	var d api.Deployment
	if err := c.Get(context.Background(), "deployments", apiserver.DemoName, &d); err != nil || d.Spec.Template.Spec.Command[1] != "demo-app" {
		t.Fatalf("demo deployment: %v %+v", err, d.Spec.Template.Spec.Command)
	}
	var svc api.Service
	if err := c.Get(context.Background(), "services", apiserver.DemoName, &svc); err != nil || svc.Spec.Ports[0].Port < 8080 {
		t.Fatalf("demo service: %v", err)
	}
	resp, _ = http.Post(srv.URL+"/api/v1/demo", "application/json", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("second demo should conflict: %d", resp.StatusCode)
	}
}

func TestDemoDisabledWithoutCommand(t *testing.T) {
	srv, _ := setupWith(t, apiserver.Options{})
	resp, _ := http.Post(srv.URL+"/api/v1/demo", "application/json", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("demo without command: %d", resp.StatusCode)
	}
}
