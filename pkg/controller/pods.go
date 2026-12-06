package controller

import (
	"crypto/rand"
	"errors"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

var errDeleteNow = errors.New("delete immediately")

// TerminatePod requests graceful deletion of a pod: it sets the deletion
// timestamp, the agent stops the process and then removes the object.
// Pods that were never scheduled are deleted right away.
func TerminatePod(s store.Store, name string) error {
	_, err := store.Mutate[api.Pod](s, name, func(p *api.Pod) error {
		if p.Metadata.DeletionTimestamp != nil {
			return store.ErrNoChange
		}
		if p.Spec.NodeName == "" || p.IsTerminal() {
			return errDeleteNow
		}
		now := time.Now().UTC()
		p.Metadata.DeletionTimestamp = &now
		return nil
	})
	if errors.Is(err, errDeleteNow) {
		return store.IgnoreNotFound(s.Delete(api.KindPod, name))
	}
	return store.IgnoreNotFound(err)
}

const nameAlphabet = "bcdfghjklmnpqrstvwxz2456789"

// randomSuffix returns a short random string for generated object names.
func randomSuffix(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = nameAlphabet[int(b[i])%len(nameAlphabet)]
	}
	return string(b)
}
