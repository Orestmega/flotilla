package controller

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// Options configures the controller manager.
type Options struct {
	NodeGracePeriod    time.Duration
	PodEvictionTimeout time.Duration
}

// RunAll starts every controller and blocks until ctx is cancelled.
func RunAll(ctx context.Context, s store.Store, rec *events.Recorder, log *slog.Logger, opts Options) {
	runners := map[string]func(context.Context){
		"replicaset": (&ReplicaSetController{Store: s, Recorder: rec, Log: log.With("controller", "replicaset")}).Run,
		"deployment": (&DeploymentController{Store: s, Recorder: rec, Log: log.With("controller", "deployment")}).Run,
		"endpoints":  (&EndpointsController{Store: s, Log: log.With("controller", "endpoints")}).Run,
		"nodelifecycle": (&NodeLifecycleController{
			Store: s, Recorder: rec, Log: log.With("controller", "nodelifecycle"),
			GracePeriod: opts.NodeGracePeriod, EvictionTimeout: opts.PodEvictionTimeout,
		}).Run,
		"gc": (&GarbageCollector{Store: s, Recorder: rec, Log: log.With("controller", "gc"), StuckTimeout: time.Minute}).Run,
	}
	var wg sync.WaitGroup
	for name, run := range runners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			log.Debug("starting controller", "controller", name)
			run(ctx)
		}()
	}
	wg.Wait()
}
