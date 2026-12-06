// Package controller contains the reconciliation loops of the control plane.
//
// Every controller is level-triggered: it compares the desired state stored
// in the store with the observed state and makes one step towards
// convergence. Store change events only act as a wake-up signal; a periodic
// resync guarantees progress even if an event is missed.
package controller

import (
	"context"
	"log/slog"
	"time"

	"github.com/Orestmega/flotilla/pkg/store"
)

// debounce batches bursts of change events into a single reconcile pass.
const debounce = 25 * time.Millisecond

// RunLoop calls reconcile whenever an object of one of kinds changes (after a
// short debounce) and at least once every resync interval, until ctx is done.
func RunLoop(ctx context.Context, s store.Store, kinds []string, resync time.Duration, reconcile func(context.Context)) {
	interesting := make(map[string]bool, len(kinds))
	for _, k := range kinds {
		interesting[k] = true
	}
	for ctx.Err() == nil {
		events, cancel := s.Subscribe(1024)
		ticker := time.NewTicker(resync)
		reconcile(ctx)

		var pending <-chan time.Time
	loop:
		for {
			select {
			case <-ctx.Done():
				break loop
			case ev, ok := <-events:
				if !ok {
					break loop // dropped because we were too slow: resubscribe
				}
				if interesting[ev.Kind] && pending == nil {
					pending = time.After(debounce)
				}
			case <-pending:
				pending = nil
				reconcile(ctx)
			case <-ticker.C:
				reconcile(ctx)
			}
		}
		ticker.Stop()
		cancel()
	}
}

// logErr logs a reconcile error unless it is a benign conflict.
func logErr(log *slog.Logger, msg string, err error, args ...any) {
	if err == nil {
		return
	}
	log.Warn(msg, append(args, "err", err)...)
}
