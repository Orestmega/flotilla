package agent

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

// runPod lets the agent run a pod until its process is finished and returns
// the log.
func runPod(t *testing.T, a *Agent, s store.Store, helper string, change func(*api.PodSpec)) string {
	t.Helper()
	pod := &api.Pod{
		Metadata: api.ObjectMeta{Name: "app-1", UID: "uid-app-1"},
		Spec: api.PodSpec{
			NodeName: a.cfg.NodeName, RestartPolicy: api.RestartNever, Command: []string{os.Args[0]},
			Env: []api.EnvVar{{Name: "FLOTILLA_TEST_HELPER", Value: helper}},
		},
	}
	if change != nil {
		change(&pod.Spec)
	}
	api.SetDefaults(pod)
	if err := s.Create(pod); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.shutdown)
	a.sync(context.Background())
	a.mu.Lock()
	w := a.workers[pod.Metadata.UID]
	a.mu.Unlock()
	if w == nil {
		t.Fatal("the agent did not start the pod")
	}
	waitFor(t, 20*time.Second, "the process to finish", func() bool {
		phase := w.podStatus().Phase
		return phase == api.PodSucceeded || phase == api.PodFailed
	})
	log, err := os.ReadFile(filepath.Join(a.logDir, pod.Metadata.Name+".log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(log)
}

// More people may read logs than secrets: the role "view" cannot see the
// value of a secret, but it can open every log.
func TestLogDoesNotShowSecretsOfTheCommandLine(t *testing.T) {
	a, s := testAgent(t)
	if err := s.Create(&api.Secret{Metadata: api.ObjectMeta{Name: "db"}, Data: map[string]string{"password": "s3cret"}}); err != nil {
		t.Fatal(err)
	}
	log := runPod(t, a, s, "exit:0", func(spec *api.PodSpec) {
		spec.Env = append(spec.Env, api.EnvVar{Name: "DB_PASSWORD", ValueFrom: &api.EnvVarSource{SecretKeyRef: &api.KeyRef{Name: "db", Key: "password"}}})
		spec.Args = []string{"--db", "postgres://app:$(DB_PASSWORD)@db/shop"}
	})
	if strings.Contains(log, "s3cret") {
		t.Errorf("the password is in the log:\n%s", log)
	}
	if !strings.Contains(log, "--db postgres://app:$(DB_PASSWORD)@db/shop") {
		t.Errorf("the log does not say how the app was started:\n%s", log)
	}
}

func TestLogDoesNotShowTheTokenOfARepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	a, _ := testAgent(t)
	var log bytes.Buffer
	_, err := a.checkout(context.Background(), &api.GitSource{URL: "https://me:s3cret@127.0.0.1:1/app.git"}, &log)
	if err == nil {
		t.Fatal("nothing listens on port 1, but the repository was fetched")
	}
	if all := log.String() + err.Error(); strings.Contains(all, "s3cret") {
		t.Errorf("the token of the repository is in the log:\n%s", all)
	}
	if !strings.Contains(log.String(), "127.0.0.1:1/app.git") {
		t.Errorf("the log does not say which repository was fetched:\n%s", log.String())
	}
}

// The agent's token opens the whole cluster. Apps print their environment on
// error pages and into logs, and they never need this token.
func TestAppsDoNotGetTheClusterToken(t *testing.T) {
	t.Setenv("FLOTILLA_TOKEN", "flt_cluster")
	t.Setenv("OTHER_SETTING", "is-inherited")

	t.Run("app", func(t *testing.T) {
		a, s := testAgent(t)
		log := runPod(t, a, s, "env", nil)
		if strings.Contains(log, "flt_cluster") {
			t.Error("the app got the cluster token in its environment")
		}
		if !strings.Contains(log, "OTHER_SETTING=is-inherited") {
			t.Error("the app did not get the rest of the environment")
		}
	})
	t.Run("app with a token of its own", func(t *testing.T) {
		a, s := testAgent(t)
		log := runPod(t, a, s, "env", func(spec *api.PodSpec) {
			spec.Env = append(spec.Env, api.EnvVar{Name: "FLOTILLA_TOKEN", Value: "flu_own"})
		})
		if !strings.Contains(log, "FLOTILLA_TOKEN=flu_own") {
			t.Error("a token from the app's own settings must reach it")
		}
	})
	t.Run("build command", func(t *testing.T) {
		a, _ := testAgent(t)
		show := "env"
		if runtime.GOOS == "windows" {
			show = "set"
		}
		var log bytes.Buffer
		if err := a.build(context.Background(), t.TempDir(), &api.GitSource{Build: show}, &log); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(log.String(), "flt_cluster") {
			t.Error("the build command got the cluster token in its environment")
		}
		if !strings.Contains(log.String(), "OTHER_SETTING=is-inherited") {
			t.Error("the build command did not get the rest of the environment")
		}
	})
}
