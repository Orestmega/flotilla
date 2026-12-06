// Package store persists cluster state and broadcasts changes to watchers.
//
// The store is the single source of truth of the control plane, similar to
// etcd in Kubernetes. Every write bumps a cluster-wide resource version, which
// is used for optimistic concurrency control: an Update only succeeds if the
// caller saw the latest version of the object.
package store

import (
	"encoding/json"
	"errors"

	"github.com/Orestmega/flotilla/pkg/api"
)

// Errors returned by Store implementations.
var (
	ErrNotFound      = errors.New("not found")
	ErrAlreadyExists = errors.New("already exists")
	ErrConflict      = errors.New("conflict: object was modified, please retry")
	ErrUnknownKind   = errors.New("unknown kind")
	// ErrNoChange may be returned by a Mutate callback to skip the write.
	ErrNoChange = errors.New("no change")
)

// Store is a versioned object store with change notifications.
type Store interface {
	// Create stores a new object. It assigns UID, creation time and
	// resource version, writing them back into obj.
	Create(obj api.Object) error
	// Get loads the object of the given kind and name into into.
	Get(kind, name string, into api.Object) error
	// List returns the JSON encoding of every object of a kind.
	List(kind string) ([][]byte, error)
	// Update replaces an object. obj's resource version must match the
	// stored one, otherwise ErrConflict is returned.
	Update(obj api.Object) error
	// Delete removes an object.
	Delete(kind, name string) error
	// Subscribe returns a channel of change events. If the subscriber falls
	// behind, the channel is closed and the caller should re-list and
	// subscribe again. cancel releases the subscription.
	Subscribe(buffer int) (events <-chan api.WatchEvent, cancel func())
	// Close releases resources.
	Close() error
}

// ObjectPtr is the constraint used by the generic helpers: a pointer to a
// struct type that implements api.Object.
type ObjectPtr[T any] interface {
	*T
	api.Object
}

func kindOf[T any, P ObjectPtr[T]]() string {
	var p P = new(T)
	return p.GetKind()
}

// Get loads a typed object.
func Get[T any, P ObjectPtr[T]](s Store, name string) (P, error) {
	var p P = new(T)
	if err := s.Get(p.GetKind(), name, p); err != nil {
		return nil, err
	}
	return p, nil
}

// List loads all objects of a type.
func List[T any, P ObjectPtr[T]](s Store) ([]P, error) {
	raws, err := s.List(kindOf[T, P]())
	if err != nil {
		return nil, err
	}
	out := make([]P, 0, len(raws))
	for _, raw := range raws {
		var p P = new(T)
		if err := json.Unmarshal(raw, p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Mutate reads an object, applies fn and writes it back, retrying on
// conflicts. If fn returns ErrNoChange the write is skipped.
func Mutate[T any, P ObjectPtr[T]](s Store, name string, fn func(P) error) (P, error) {
	for attempt := 0; attempt < 10; attempt++ {
		obj, err := Get[T, P](s, name)
		if err != nil {
			return nil, err
		}
		if err := fn(obj); err != nil {
			if errors.Is(err, ErrNoChange) {
				return obj, nil
			}
			return nil, err
		}
		err = s.Update(obj)
		if err == nil {
			return obj, nil
		}
		if !errors.Is(err, ErrConflict) {
			return nil, err
		}
	}
	return nil, ErrConflict
}

// IgnoreNotFound returns nil if err is ErrNotFound.
func IgnoreNotFound(err error) error {
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
