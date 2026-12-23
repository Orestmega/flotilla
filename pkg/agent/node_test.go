package agent

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

// A computer can offer a part of its resources, but its usage is measured
// as a whole, so the control plane has to know both numbers.
func TestNodeReportsTheWholeMachineNextToItsCapacity(t *testing.T) {
	a, s := testAgent(t)
	a.cfg.CPU, a.cfg.Memory = 500, 256<<20
	if err := a.tryRegister(context.Background()); err != nil {
		t.Fatal(err)
	}
	n, err := store.Get[api.Node](s, "n1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (api.ResourceList{CPU: 500, Memory: 256 << 20}); n.Status.Capacity != want {
		t.Errorf("capacity = %+v, want the limits %+v", n.Status.Capacity, want)
	}
	machine := machineResources()
	if n.Status.Machine != machine {
		t.Errorf("machine = %+v, want %+v", n.Status.Machine, machine)
	}
	if machine.CPU < 1000 || (machine.Memory != 0 && machine.Memory < 256<<20) {
		t.Errorf("this computer was detected as %+v", machine)
	}
}

func TestAgentOffersEverythingByDefault(t *testing.T) {
	a, err := New(Config{Server: "http://127.0.0.1:1", NodeName: "n1", DataDir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	st := a.nodeStatus()
	if st.Machine.Memory == 0 {
		t.Skip("the memory of this computer cannot be detected")
	}
	if st.Capacity != st.Machine {
		t.Errorf("capacity = %+v, want all of the machine %+v", st.Capacity, st.Machine)
	}
}
