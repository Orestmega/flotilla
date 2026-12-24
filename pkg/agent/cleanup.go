package agent

import (
	"context"
	"os"
	"path/filepath"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

// removeLeftovers deletes the logs and the files, such as secrets, of pods
// that no longer exist. Nobody can open them any more, and an app that is
// started every minute leaves a new log each time.
//
// It looks at what is on the disk instead of cleaning up after each pod: a
// pod may be deleted while this agent is off, and Windows does not delete a
// log that somebody is reading. The next sync tries it again.
func (a *Agent) removeLeftovers(ctx context.Context, mine []*api.Pod) {
	left := map[string]bool{}
	logs, _ := os.ReadDir(a.logDir)
	for _, e := range logs {
		if filepath.Ext(e.Name()) == ".log" {
			left[filepath.Join(a.logDir, e.Name())] = true
		}
	}
	scratch := filepath.Dir(a.podScratchDir("x"))
	dirs, _ := os.ReadDir(scratch) // it is missing until a pod needs it
	for _, e := range dirs {
		left[filepath.Join(scratch, e.Name())] = true
	}
	keep := func(p *api.Pod) {
		delete(left, a.logPath(p.Metadata.Name))
		delete(left, a.podScratchDir(p.Metadata.UID))
	}
	for _, p := range mine {
		keep(p)
	}
	a.mu.Lock()
	for _, w := range a.workers { // some are still stopping
		keep(w.pod)
	}
	a.mu.Unlock()
	if len(left) == 0 {
		return
	}

	// Somebody may have given the same directory to the agents of two
	// computers. Do not take the files of the other one's pods.
	var all api.List[*api.Pod]
	if err := a.client.List(ctx, "pods", client.ListOptions{}, &all); err != nil {
		return
	}
	for _, p := range all.Items {
		keep(p)
	}
	for path := range left {
		if err := os.RemoveAll(path); err != nil {
			a.log.Debug("cannot remove a file of a deleted pod yet", "err", err)
		}
	}
}
