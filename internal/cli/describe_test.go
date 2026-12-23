package cli

import (
	"bytes"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/apiserver"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// testServer serves the API (without logins) from an empty store.
func testServer(t *testing.T) (url string, s store.Store) {
	t.Helper()
	db, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(apiserver.New(db, events.NewRecorder(10), slog.New(slog.NewTextHandler(io.Discard, nil)), apiserver.Options{}))
	t.Cleanup(func() {
		srv.Close()
		_ = db.Close()
	})
	return srv.URL, db
}

// run executes a flotilla command, away from the real settings of the
// person who runs the tests, and returns what it printed.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("FLOTILLA_CONFIG", filepath.Join(dir, "cli.json"))
	t.Setenv("FLOTILLA_DATA_DIR", dir)
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	err := cmd.Execute()
	return out.String(), err
}

func TestDescribeNodeShowsMachineAndCapacity(t *testing.T) {
	url, s := testServer(t)
	node := &api.Node{Metadata: api.ObjectMeta{Name: "laptop"}, Status: api.NodeStatus{
		State:    api.NodeReady,
		Capacity: api.ResourceList{CPU: 2000, Memory: 4 << 30},
		Machine:  api.ResourceList{CPU: 16000, Memory: 34_000_000_000},
	}}
	if err := s.Create(node); err != nil {
		t.Fatal(err)
	}
	old := &api.Node{Metadata: api.ObjectMeta{Name: "old-agent"}, Status: api.NodeStatus{
		State: api.NodeReady, Capacity: api.ResourceList{CPU: 8000, Memory: 16 << 30},
	}}
	if err := s.Create(old); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, "--server", url, "describe", "node", "laptop")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"cpu=16 memory=31.7Gi", "cpu=2 memory=4Gi (offered to apps)"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing in:\n%s", want, out)
		}
	}

	out, err = run(t, "--server", url, "describe", "node", "old-agent")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Machine") || !strings.Contains(out, "cpu=8 memory=16Gi") {
		t.Errorf("a node of an older agent is described as:\n%s", out)
	}
}

// "flotilla agent" must leave the choice to the agent: everything the
// computer has, like "flotilla up".
func TestAgentCommandDoesNotLimitResourcesByDefault(t *testing.T) {
	for _, name := range []string{"cpu", "memory"} {
		f := newAgentCommand().Flags().Lookup(name)
		if f.DefValue != "" || !strings.Contains(f.Usage, "default: all") {
			t.Errorf("--%s: default %q, usage %q", name, f.DefValue, f.Usage)
		}
	}
}
