package apiserver_test

import (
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
	"github.com/Orestmega/flotilla/pkg/metrics"
	"github.com/Orestmega/flotilla/pkg/secretbox"
	"github.com/Orestmega/flotilla/pkg/store"
)

func TestSecretsAreEncryptedAtRest(t *testing.T) {
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	box, _ := secretbox.LoadOrCreate(t.TempDir())
	srv := httptest.NewServer(apiserver.New(s, events.NewRecorder(10), slog.New(slog.NewTextHandler(io.Discard, nil)), apiserver.Options{Secrets: box}))
	defer srv.Close()
	c := client.New(srv.URL)
	ctx := context.Background()

	sec := &api.Secret{Metadata: api.ObjectMeta{Name: "bot"}, Data: map[string]string{"TOKEN": "123:abc"}}
	if err := c.Create(ctx, "secrets", sec, nil); err != nil {
		t.Fatal(err)
	}
	raws, _ := s.List(api.KindSecret)
	if len(raws) != 1 || strings.Contains(string(raws[0]), "123:abc") {
		t.Fatalf("secret stored in plain text: %s", raws)
	}
	var got api.Secret
	if err := c.Get(ctx, "secrets", "bot", &got); err != nil || got.Data["TOKEN"] != "123:abc" {
		t.Fatalf("secret not decrypted for API clients: %v %+v", err, got.Data)
	}
	// An unchanged update is a no-op even though the stored value is encrypted.
	got.Data["TOKEN"] = "123:abc"
	var updated api.Secret
	if err := c.Update(ctx, "secrets", "bot", &got, &updated); err != nil || updated.Metadata.ResourceVersion != got.Metadata.ResourceVersion {
		t.Fatalf("no-op update changed the object: %v", err)
	}
}

func TestMetricsEndpoints(t *testing.T) {
	m := metrics.NewStore()
	srv, c := setupWith(t, apiserver.Options{Metrics: m})
	ctx := context.Background()
	report := api.MetricsReport{Node: "n1", NodeUsed: api.Usage{CPU: 1500, Memory: 2 << 30}, Pods: map[string]api.Usage{"web-1": {CPU: 250, Memory: 64 << 20}}}
	if err := c.Do(ctx, http.MethodPost, "/api/v1/metrics", report, nil); err != nil {
		t.Fatal(err)
	}
	var latest struct {
		Pods  map[string]api.Usage `json:"pods"`
		Nodes map[string]api.Usage `json:"nodes"`
	}
	if err := c.Do(ctx, http.MethodGet, "/api/v1/metrics", nil, &latest); err != nil {
		t.Fatal(err)
	}
	if latest.Pods["web-1"].CPU != 250 || latest.Nodes["n1"].Memory != 2<<30 {
		t.Fatalf("unexpected latest metrics %+v", latest)
	}
	resp, err := http.Get(srv.URL + "/api/v1/metrics/pods/web-1")
	if err != nil {
		t.Fatal(err)
	}
	var points []api.MetricPoint
	_ = json.NewDecoder(resp.Body).Decode(&points)
	resp.Body.Close()
	if len(points) != 1 || points[0].CPU != 250 {
		t.Fatalf("series: %+v", points)
	}
}

func TestCronJobRunNowAndJobRerun(t *testing.T) {
	_, c := setupWith(t, apiserver.Options{})
	ctx := context.Background()
	cj := &api.CronJob{Metadata: api.ObjectMeta{Name: "nightly"}, Spec: api.CronJobSpec{Schedule: "@daily",
		JobTemplate: api.JobTemplate{Spec: api.JobSpec{Template: api.PodTemplate{Spec: api.PodSpec{Command: []string{"backup"}}}}}}}
	if err := c.Create(ctx, "cronjobs", cj, nil); err != nil {
		t.Fatal(err)
	}
	var out map[string]string
	if err := c.Do(ctx, http.MethodPost, "/api/v1/cronjobs/nightly/run", nil, &out); err != nil {
		t.Fatal(err)
	}
	var job api.Job
	if err := c.Get(ctx, "jobs", out["job"], &job); err != nil || job.Metadata.Owner(api.KindCronJob) == nil {
		t.Fatalf("manual job: %v %+v", err, job.Metadata)
	}
	var rerun api.Job
	if err := c.Do(ctx, http.MethodPost, "/api/v1/jobs/"+out["job"]+"/rerun", nil, &rerun); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rerun.Metadata.Name, "-rerun-") || rerun.Spec.Template.Spec.Command[0] != "backup" {
		t.Fatalf("rerun: %+v", rerun.Metadata)
	}
}

func TestNewKindsValidation(t *testing.T) {
	_, c := setupWith(t, apiserver.Options{})
	ctx := context.Background()
	bad := []struct {
		resource string
		obj      any
	}{
		{"cronjobs", &api.CronJob{Metadata: api.ObjectMeta{Name: "x"}, Spec: api.CronJobSpec{Schedule: "every tuesday",
			JobTemplate: api.JobTemplate{Spec: api.JobSpec{Template: api.PodTemplate{Spec: api.PodSpec{Command: []string{"x"}}}}}}}},
		{"autoscalers", &api.Autoscaler{Metadata: api.ObjectMeta{Name: "x"}, Spec: api.AutoscalerSpec{Target: "web", MinReplicas: 5, MaxReplicas: 2}}},
		{"notificationchannels", &api.NotificationChannel{Metadata: api.ObjectMeta{Name: "x"}, Spec: api.NotificationChannelSpec{Type: "telegram"}}},
		{"ingresses", &api.Ingress{Metadata: api.ObjectMeta{Name: "x"}}},
	}
	for _, b := range bad {
		err := c.Create(ctx, b.resource, b.obj, nil)
		var ae *client.APIError
		if !asAPIError(err, &ae) || ae.Code != 422 {
			t.Errorf("%s: expected 422, got %v", b.resource, err)
		}
	}
}
