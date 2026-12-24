package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// A computer was off while its pods were moved to another one. Their logs
// and secrets stayed on its disk forever.
func TestFilesOfPodsDeletedMeanwhile(t *testing.T) {
	a, s := testAgent(t)
	_ = s.Create(&api.Secret{Metadata: api.ObjectMeta{Name: "db"}, Data: map[string]string{"password": "s3cret"}})
	runPod(t, a, s, "exit:0", func(spec *api.PodSpec) {
		spec.Volumes = []api.Volume{{Name: "keys", Secret: "db"}}
	})
	log, secret := a.logPath("app-1"), filepath.Join(a.podScratchDir("uid-app-1"), "keys", "password")
	if !exists(log) || !exists(secret) {
		t.Fatal("the pod left no files, so this test shows nothing")
	}
	a.reportStatuses(context.Background()) // finished, so nobody starts it again

	b, err := New(a.cfg, a.log) // the agent after a restart
	if err != nil {
		t.Fatal(err)
	}
	// The pod of another computer, whose agent got the same directory.
	other := &api.Pod{Metadata: api.ObjectMeta{Name: "app-2", UID: "uid-app-2"}, Spec: api.PodSpec{NodeName: "n2", Command: []string{"x"}}}
	if err := s.Create(other); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.podScratchDir("uid-app-2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.logPath("app-2"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	b.sync(context.Background())
	if !exists(log) || !exists(secret) {
		t.Error("the files of a pod that still exists are gone")
	}
	_ = s.Delete(api.KindPod, "app-1")
	b.sync(context.Background())
	if exists(secret) {
		t.Error("the secret of a deleted pod is still on the disk")
	}
	if exists(log) {
		t.Error("the log of a deleted pod is still on the disk")
	}
	if !exists(b.logPath("app-2")) || !exists(b.podScratchDir("uid-app-2")) {
		t.Error("the files of a pod on another computer are gone")
	}
}

func TestLogOfDeletedPodIsRemoved(t *testing.T) {
	a, s := testAgent(t)
	runPod(t, a, s, "exit:0", nil)
	log := a.logPath("app-1")
	reader, err := os.Open(log) // somebody looks at it: Windows then keeps the file
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Delete(api.KindPod, "app-1")
	a.sync(context.Background())
	waitFor(t, 10*time.Second, "the pod to stop", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.workers) == 0
	})
	a.sync(context.Background())
	_ = reader.Close()
	a.sync(context.Background())
	if exists(log) {
		t.Error("the log of a deleted pod is still on the disk")
	}
}
