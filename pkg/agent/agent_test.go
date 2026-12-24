package agent

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

// The test binary doubles as the workload: when FLOTILLA_TEST_HELPER is set
// it behaves like a small program instead of running tests.
// An argument "as:<mode>" wins over the variable, for health checks, which
// get the environment of the app.
func TestMain(m *testing.M) {
	mode := os.Getenv("FLOTILLA_TEST_HELPER")
	if mode != "" && len(os.Args) > 1 {
		if as, ok := strings.CutPrefix(os.Args[1], "as:"); ok {
			mode = as
		}
	}
	switch {
	case mode == "":
		os.Exit(m.Run())
	case strings.HasPrefix(mode, "exit:"):
		code, _ := strconv.Atoi(strings.TrimPrefix(mode, "exit:"))
		fmt.Println("helper exiting with", code)
		os.Exit(code)
	case mode == "http", mode == "http-sick":
		http.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
			if mode == "http-sick" {
				w.WriteHeader(http.StatusInternalServerError)
			}
		})
		fmt.Println("helper listening on", os.Getenv("PORT"))
		_ = http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil)
		os.Exit(2)
	case mode == "ask": // a health check: asks the app on the port in the last argument
		port := os.Args[len(os.Args)-1]
		c, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err != nil || port != os.Getenv("PORT") {
			fmt.Println("cannot reach the app:", err, os.Args)
			os.Exit(1)
		}
		_ = c.Close()
	case mode == "sleep":
		time.Sleep(20 * time.Second) // ends by itself if a test fails
	case mode == "family", mode == "orphan": // the real program is a child, like with "npm start"
		child := exec.Command(os.Args[0], "as:sleep")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			fmt.Println(err)
			os.Exit(9)
		}
		fmt.Printf("child=%d\n", child.Process.Pid)
		if mode == "orphan" {
			os.Exit(1)
		}
		_ = child.Wait()
	case mode == "chatty": // ends by itself if a test fails
		for i, end := 0, time.Now().Add(20*time.Second); time.Now().Before(end); i++ {
			fmt.Printf("line %09d\n", i)
		}
	case mode == "env":
		fmt.Println(strings.Join(os.Environ(), "\n"))
	default:
		os.Exit(99)
	}
}

func testWorker(t *testing.T, helper string, policy api.RestartPolicy, mutate func(*api.PodSpec)) (*podWorker, string) {
	t.Helper()
	spec := api.PodSpec{
		Command:       []string{os.Args[0]},
		Env:           []api.EnvVar{{Name: "FLOTILLA_TEST_HELPER", Value: helper}},
		RestartPolicy: policy,
		Ports:         []api.PortSpec{{Name: "http"}},
	}
	if mutate != nil {
		mutate(&spec)
	}
	pod := &api.Pod{Metadata: api.ObjectMeta{Name: "test-pod", UID: "uid-1"}, Spec: spec}
	api.SetDefaults(pod)
	port, err := newPortAllocator(31000, 31999).allocate()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "pod.log")
	w := newPodWorker(pod, workerEnv{
		nodeName: "n1", hostIP: "127.0.0.1", ports: map[string]int{"http": port}, logPath: logPath,
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), onChange: func() {}, event: func(_, _, _ string) {},
	})
	w.start()
	t.Cleanup(w.stop)
	return w, logPath
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestWorkerNeverPolicyReportsExitCode(t *testing.T) {
	w, logPath := testWorker(t, "exit:3", api.RestartNever, nil)
	waitFor(t, 10*time.Second, "pod to fail", func() bool { return w.podStatus().Phase == api.PodFailed })
	st := w.podStatus()
	if st.LastExitCode == nil || *st.LastExitCode != 3 || st.RestartCount != 0 {
		t.Fatalf("unexpected status %+v", st)
	}
	logs, _ := os.ReadFile(logPath)
	if !strings.Contains(string(logs), "helper exiting with 3") || !strings.Contains(string(logs), "[flotilla]") {
		t.Fatalf("logs not captured: %q", logs)
	}
}

func TestWorkerOnFailureSucceeds(t *testing.T) {
	w, _ := testWorker(t, "exit:0", api.RestartOnFailure, nil)
	waitFor(t, 10*time.Second, "pod to succeed", func() bool { return w.podStatus().Phase == api.PodSucceeded })
}

func TestWorkerRestartsCrashingProcess(t *testing.T) {
	w, _ := testWorker(t, "exit:1", api.RestartAlways, nil)
	waitFor(t, 10*time.Second, "a restart", func() bool { return w.podStatus().RestartCount >= 1 })
	if st := w.podStatus(); st.Phase == api.PodFailed {
		t.Fatalf("Always policy must not end in Failed: %+v", st)
	}
}

// A mistake in the command was reported like a crash. What is wrong was only
// in the events.
func TestStatusSaysWhyAnAppCannotStart(t *testing.T) {
	missing := func(s *api.PodSpec) { s.Command = []string{"flotilla-no-such-program"} }
	const why = `exec: "flotilla-no-such-program": executable file not found`

	w, _ := testWorker(t, "", api.RestartAlways, missing)
	waitFor(t, 10*time.Second, "the status", func() bool { return w.podStatus().Reason != "" })
	if st := w.podStatus(); st.Reason != "StartError" || !strings.HasPrefix(st.Message, why) || !strings.Contains(st.Message, "; next attempt in ") {
		t.Errorf("reason %q, message %q", st.Reason, st.Message)
	}

	w, _ = testWorker(t, "", api.RestartNever, missing)
	waitFor(t, 10*time.Second, "the pod to fail", func() bool { return w.podStatus().Phase == api.PodFailed })
	if st := w.podStatus(); !strings.HasPrefix(st.Message, why) {
		t.Errorf("message of a job %q", st.Message)
	}
}

func TestWorkerReadinessAndStop(t *testing.T) {
	w, _ := testWorker(t, "http", api.RestartAlways, func(s *api.PodSpec) {
		s.ReadinessProbe = &api.Probe{HTTPGet: &api.HTTPGetAction{Path: "/healthz", Port: "http"}, PeriodSeconds: 1}
	})
	waitFor(t, 15*time.Second, "pod to become ready", func() bool {
		st := w.podStatus()
		return st.Phase == api.PodRunning && st.Ready
	})
	done := make(chan struct{})
	go func() { w.stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("stop did not terminate the process")
	}
}

func TestWorkerLivenessFailureRestarts(t *testing.T) {
	w, _ := testWorker(t, "http-sick", api.RestartAlways, func(s *api.PodSpec) {
		s.LivenessProbe = &api.Probe{HTTPGet: &api.HTTPGetAction{Path: "/healthz", Port: "http"}, PeriodSeconds: 1, FailureThreshold: 1}
	})
	waitFor(t, 20*time.Second, "liveness restart", func() bool { return w.podStatus().RestartCount >= 1 })
}

func TestExpandVars(t *testing.T) {
	vars := map[string]string{"PORT": "8080", "NAME": "web"}
	cases := map[string]string{
		"--port=$(PORT)":    "--port=8080",
		"$(NAME)-$(PORT)":   "web-8080",
		"$(UNKNOWN)":        "$(UNKNOWN)",
		"$$(PORT)":          "$(PORT)",
		"plain":             "plain",
		"unterminated $(PO": "unterminated $(PO",
	}
	for in, want := range cases {
		if got := expandVars(in, vars); got != want {
			t.Errorf("expandVars(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLastLines(t *testing.T) {
	data := []byte("a\nb\nc\nd\n")
	cases := map[int]string{0: "", 1: "d\n", 2: "c\nd\n", 10: "a\nb\nc\nd\n"}
	for n, want := range cases {
		if got := string(lastLines(data, n)); got != want {
			t.Errorf("lastLines(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestHugeLogStartsAtAWholeLine(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	path := filepath.Join(t.TempDir(), "huge.log")
	if err := os.WriteFile(path, []byte(strings.Repeat(line, maxTailBytes/len(line)+10)), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, _, err := readTail(f, -1)
	if err != nil {
		t.Fatal(err)
	}
	if first, _, _ := strings.Cut(string(data), "\n"); first+"\n" != line || len(data) < maxTailBytes-len(line) {
		t.Errorf("the first of %d bytes is a line of %d bytes, want %d", len(data), len(first)+1, len(line))
	}
}

func TestPortAllocator(t *testing.T) {
	a := newPortAllocator(32000, 32001)
	p1, err1 := a.allocate()
	p2, err2 := a.allocate()
	if err1 != nil || err2 != nil || p1 == p2 {
		t.Fatalf("allocate: %d %v, %d %v", p1, err1, p2, err2)
	}
	if _, err := a.allocate(); err == nil {
		t.Fatal("expected exhaustion error")
	}
	a.release(p1)
	if p, err := a.allocate(); err != nil || p != p1 {
		t.Fatalf("released port not reused: %d %v", p, err)
	}
}

// On Windows a program may listen on all addresses although another one uses
// the same port on 127.0.0.1. All requests then go to the other one.
func TestPortOfAnotherProgramIsNotGiven(t *testing.T) {
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	port := other.Addr().(*net.TCPAddr).Port
	if a := newPortAllocator(port, port); a.reserve(port) {
		t.Error("an app got the port of another program")
	}
	_ = other.Close()
	if a := newPortAllocator(port, port); !a.reserve(port) {
		t.Error("the port is free now, but no app gets it")
	}
}
