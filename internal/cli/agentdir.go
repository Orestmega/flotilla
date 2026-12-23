package cli

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/Orestmega/flotilla/pkg/server"
)

// agentDataDir is where a joined computer keeps the logs and persistent
// folders of its apps: next to the data of "flotilla up", a directory for
// every name, because two agents may run on one computer.
//
// Version 0.1.0 had it in the temporary directory, where it gets deleted
// sooner or later. If it is still there, it is moved.
func agentDataDir(node string, log *slog.Logger) string {
	dir := filepath.Join(server.DefaultDataDir(), "node-"+sanitizeNodeName(node))
	old := filepath.Join(os.TempDir(), "flotilla-agent-"+node)
	if _, err := os.Lstat(dir); err == nil || !isOwnDir(old) {
		return dir
	}
	err := os.MkdirAll(filepath.Dir(dir), 0o755)
	if err == nil {
		err = os.Rename(old, dir)
	}
	if err != nil {
		log.Warn("the data of apps is in the temporary directory and may get deleted there; move it while the agent is stopped",
			"from", old, "to", dir, "err", err)
		return old
	}
	log.Info("moved the data of apps out of the temporary directory", "from", old, "to", dir)
	return dir
}
