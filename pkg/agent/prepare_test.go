package agent

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/apiserver"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

func testAgent(t *testing.T) (*Agent, store.Store) {
	t.Helper()
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(apiserver.New(s, events.NewRecorder(10), quiet, apiserver.Options{}))
	t.Cleanup(srv.Close)
	a, err := New(Config{Server: srv.URL, NodeName: "n1", DataDir: t.TempDir()}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	return a, s
}

func TestPrepareConfigSecretsAndVolumes(t *testing.T) {
	a, s := testAgent(t)
	_ = s.Create(&api.ConfigMap{Metadata: api.ObjectMeta{Name: "settings"}, Data: map[string]string{"MODE": "prod", "app.conf": "x=1"}})
	_ = s.Create(&api.Secret{Metadata: api.ObjectMeta{Name: "creds"}, Data: map[string]string{"PASSWORD": "s3cret"}})

	pod := &api.Pod{
		Metadata: api.ObjectMeta{Name: "web-abc", UID: "uid-1", Labels: map[string]string{"app": "web"}},
		Spec: api.PodSpec{
			Command: []string{"x"},
			Env:     []api.EnvVar{{Name: "DB_PASSWORD", ValueFrom: &api.EnvVarSource{SecretKeyRef: &api.KeyRef{Name: "creds", Key: "PASSWORD"}}}},
			EnvFrom: []api.EnvFromSource{{ConfigMapRef: &api.NameRef{Name: "settings"}, Prefix: "CFG_"}},
			Volumes: []api.Volume{
				{Name: "data", Persistent: &api.PersistentSource{}},
				{Name: "tmp", EmptyDir: &api.EmptyDirSource{}},
				{Name: "conf", ConfigMap: "settings"},
			},
		},
	}
	prep, err := a.prepare(context.Background(), pod, io.Discard, func(string, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if prep.env["DB_PASSWORD"] != "s3cret" || prep.env["CFG_MODE"] != "prod" {
		t.Fatalf("env not resolved: %v", prep.env)
	}
	if _, ok := prep.env["CFG_app.conf"]; ok {
		t.Fatal("invalid variable names must be skipped")
	}
	conf, err := os.ReadFile(filepath.Join(prep.env["FLOTILLA_VOLUME_CONF"], "app.conf"))
	if err != nil || string(conf) != "x=1" {
		t.Fatalf("config map volume: %q %v", conf, err)
	}

	// The persistent volume is shared by the next instance of the same app.
	other := api.DeepCopy(pod)
	other.Metadata.Name, other.Metadata.UID = "web-def", "uid-2"
	prep2, err := a.prepare(context.Background(), other, io.Discard, func(string, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if prep2.env["FLOTILLA_VOLUME_DATA"] != prep.env["FLOTILLA_VOLUME_DATA"] {
		t.Fatal("persistent volume differs between instances of the same app")
	}
	if prep2.env["FLOTILLA_VOLUME_TMP"] == prep.env["FLOTILLA_VOLUME_TMP"] {
		t.Fatal("emptyDir volumes must be per instance")
	}

	// A missing secret is a clear error.
	pod.Spec.Env[0].ValueFrom.SecretKeyRef.Name = "nope"
	if _, err := a.prepare(context.Background(), pod, io.Discard, func(string, string) {}); err == nil {
		t.Fatal("expected an error for a missing secret")
	}
}

func TestPrepareGitSource(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	repo := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "main")
	_ = os.MkdirAll(filepath.Join(repo, "site"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, "site", "index.html"), []byte("v1"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "v1")
	commit := git("rev-parse", "HEAD")[:40]

	a, _ := testAgent(t)
	build := "echo built > built.txt"
	if runtime.GOOS == "windows" {
		build = "echo built> built.txt"
	}
	pod := &api.Pod{
		Metadata: api.ObjectMeta{Name: "site-1", UID: "u1"},
		Spec: api.PodSpec{Command: []string{"x"}, Source: &api.SourceSpec{Git: &api.GitSource{
			URL: repo, Branch: "main", Commit: commit, Subdir: "site", Build: build,
		}}},
	}
	var reasons []string
	prep, err := a.prepare(context.Background(), pod, io.Discard, func(r, _ string) { reasons = append(reasons, r) })
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(prep.workDir, "index.html")); err != nil || string(b) != "v1" {
		t.Fatalf("checkout: %q %v (workDir %s)", b, err, prep.workDir)
	}
	if _, err := os.Stat(filepath.Join(prep.workDir, "built.txt")); err != nil {
		t.Fatalf("build command did not run: %v", err)
	}
	if len(reasons) == 0 || reasons[0] != "Preparing" {
		t.Fatalf("status reasons: %v", reasons)
	}
	// A second start reuses the checkout.
	if prep2, err := a.prepare(context.Background(), pod, io.Discard, func(string, string) {}); err != nil || prep2.workDir != prep.workDir {
		t.Fatalf("second prepare: %v", err)
	}
}

// An app waited forever for its code if the Git server accepted the
// connection and then said nothing.
func TestSilentGitServerIsAnError(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			time.AfterFunc(20*time.Second, func() { _ = c.Close() }) // so that a failing test ends
		}
	}()
	defer func(d time.Duration) { gitPatience = d }(gitPatience)
	gitPatience = time.Second
	a, _ := testAgent(t)
	start := time.Now()
	_, err = a.checkout(t.Context(), &api.GitSource{URL: "http://" + ln.Addr().String() + "/app.git"}, io.Discard)
	if took := time.Since(start); err == nil || took > 12*time.Second {
		t.Errorf("after %s: %v; want an error soon", took, err)
	}
}
