package controller_test

import (
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

// state returns whether n1 is ready and whether its pod still exists.
func (h *harness) state() (ready, pod bool) {
	h.t.Helper()
	n, err := store.Get[api.Node](h.s, "n1")
	if err != nil {
		h.t.Fatal(err)
	}
	_, err = store.Get[api.Pod](h.s, "db")
	return n.IsReady(), err == nil
}

// addPod puts a pod on n1 that no other object would replace.
func (h *harness) addPod() {
	h.t.Helper()
	err := h.s.Create(&api.Pod{
		Metadata: api.ObjectMeta{Name: "db"},
		Spec:     api.PodSpec{NodeName: "n1", Command: []string{"db"}},
		Status:   api.PodStatus{Phase: api.PodRunning, Ready: true},
	})
	if err != nil {
		h.t.Fatal(err)
	}
}

// While flotilla is off nobody can report, so all computers look dead when
// it starts again. Their apps are fine and must not be deleted.
func TestPauseOfFlotillaIsNotTheSilenceOfAComputer(t *testing.T) {
	h := newHarness(t, "n1")
	h.addPod()
	h.now = h.now.Add(10 * time.Hour) // flotilla was off for the night
	h.deadNodes["n1"] = true          // and this computer does not come back
	var notReady, evicted time.Duration
	start := h.now
	for range 60 {
		h.step()
		ready, pod := h.state()
		if !ready && notReady == 0 {
			notReady = h.now.Sub(start)
		}
		if !pod {
			evicted = h.now.Sub(start)
			break
		}
		h.now = h.now.Add(time.Second)
	}
	// The usual times of this test: 10 s, and 20 s more.
	if notReady != 11*time.Second {
		t.Errorf("the computer was not ready after %s, want 11s", notReady)
	}
	if evicted != 31*time.Second {
		t.Errorf("its pod was evicted after %s, want 31s", evicted)
	}
}

// The same happens when the computer that runs flotilla sleeps.
func TestSleepIsNotTheSilenceOfAComputer(t *testing.T) {
	h := newHarness(t, "n1")
	h.addPod()
	h.step()
	h.now = h.now.Add(8 * time.Hour)
	h.nodes.ReconcileAll(t.Context()) // runs before the first heartbeat arrives
	if ready, pod := h.state(); !ready || !pod {
		t.Errorf("after waking up: ready = %v, pod still there = %v", ready, pod)
	}
	for range 60 {
		h.now = h.now.Add(time.Second)
		h.step()
	}
	if ready, pod := h.state(); !ready || !pod {
		t.Errorf("a minute later: ready = %v, pod still there = %v", ready, pod)
	}
}
