package store

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/Orestmega/flotilla/pkg/api"
)

var (
	metaBucket = []byte("_meta")
	rvKey      = []byte("resourceVersion")
)

// BoltStore is a Store backed by an embedded bbolt database file.
type BoltStore struct {
	db *bolt.DB
	// mu serializes writes so that resource versions are broadcast in order.
	mu    sync.Mutex
	bcast *broadcaster
	kinds map[string]bool
}

var _ Store = (*BoltStore)(nil)

// OpenBolt opens (or creates) a bbolt database at path.
func OpenBolt(path string) (*BoltStore, error) {
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open state database %s: %w", path, err)
	}
	s := &BoltStore{db: db, bcast: newBroadcaster(), kinds: map[string]bool{}}
	err = db.Update(func(tx *bolt.Tx) error {
		if _, err := tx.CreateBucketIfNotExists(metaBucket); err != nil {
			return err
		}
		for _, k := range api.PersistedKinds() {
			s.kinds[k] = true
			if _, err := tx.CreateBucketIfNotExists([]byte(k)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database and all subscriptions.
func (s *BoltStore) Close() error {
	s.bcast.closeAll()
	return s.db.Close()
}

// CurrentResourceVersion returns the latest resource version.
func (s *BoltStore) CurrentResourceVersion() uint64 {
	var rv uint64
	_ = s.db.View(func(tx *bolt.Tx) error {
		if b := tx.Bucket(metaBucket).Get(rvKey); b != nil {
			rv = binary.BigEndian.Uint64(b)
		}
		return nil
	})
	return rv
}

func nextRV(tx *bolt.Tx) (uint64, error) {
	b := tx.Bucket(metaBucket)
	var rv uint64
	if v := b.Get(rvKey); v != nil {
		rv = binary.BigEndian.Uint64(v)
	}
	rv++
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, rv)
	return rv, b.Put(rvKey, buf)
}

func (s *BoltStore) bucket(tx *bolt.Tx, kind string) (*bolt.Bucket, error) {
	if !s.kinds[kind] {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	return tx.Bucket([]byte(kind)), nil
}

// Create implements Store.
func (s *BoltStore) Create(obj api.Object) error {
	kind := obj.GetKind()
	meta := obj.GetObjectMeta()
	if meta.Name == "" {
		return fmt.Errorf("object name is required")
	}
	tm := obj.GetTypeMeta()
	tm.Kind, tm.APIVersion = kind, api.APIVersion

	s.mu.Lock()
	defer s.mu.Unlock()

	saved := *meta
	var data []byte
	err := s.db.Update(func(tx *bolt.Tx) error {
		b, err := s.bucket(tx, kind)
		if err != nil {
			return err
		}
		if b.Get([]byte(meta.Name)) != nil {
			return fmt.Errorf("%s %q %w", kind, meta.Name, ErrAlreadyExists)
		}
		rv, err := nextRV(tx)
		if err != nil {
			return err
		}
		meta.ResourceVersion = rv
		if meta.UID == "" {
			meta.UID = newUID()
		}
		if meta.CreationTimestamp.IsZero() {
			meta.CreationTimestamp = time.Now().UTC()
		}
		if meta.Generation == 0 {
			meta.Generation = 1
		}
		if data, err = json.Marshal(obj); err != nil {
			return err
		}
		return b.Put([]byte(meta.Name), data)
	})
	if err != nil {
		*meta = saved
		return err
	}
	s.bcast.publish(api.WatchEvent{Type: api.Added, Kind: kind, Name: meta.Name, ResourceVersion: meta.ResourceVersion, Object: data})
	return nil
}

// Get implements Store.
func (s *BoltStore) Get(kind, name string, into api.Object) error {
	return s.db.View(func(tx *bolt.Tx) error {
		b, err := s.bucket(tx, kind)
		if err != nil {
			return err
		}
		v := b.Get([]byte(name))
		if v == nil {
			return fmt.Errorf("%s %q %w", kind, name, ErrNotFound)
		}
		return json.Unmarshal(v, into)
	})
}

// List implements Store.
func (s *BoltStore) List(kind string) ([][]byte, error) {
	var out [][]byte
	err := s.db.View(func(tx *bolt.Tx) error {
		b, err := s.bucket(tx, kind)
		if err != nil {
			return err
		}
		return b.ForEach(func(_, v []byte) error {
			// bbolt memory is only valid inside the transaction.
			out = append(out, append([]byte(nil), v...))
			return nil
		})
	})
	return out, err
}

// Update implements Store.
func (s *BoltStore) Update(obj api.Object) error {
	kind := obj.GetKind()
	meta := obj.GetObjectMeta()
	tm := obj.GetTypeMeta()
	tm.Kind, tm.APIVersion = kind, api.APIVersion

	s.mu.Lock()
	defer s.mu.Unlock()

	saved := meta.ResourceVersion
	var data []byte
	err := s.db.Update(func(tx *bolt.Tx) error {
		b, err := s.bucket(tx, kind)
		if err != nil {
			return err
		}
		cur := b.Get([]byte(meta.Name))
		if cur == nil {
			return fmt.Errorf("%s %q %w", kind, meta.Name, ErrNotFound)
		}
		var curMeta struct {
			Metadata api.ObjectMeta `json:"metadata"`
		}
		if err := json.Unmarshal(cur, &curMeta); err != nil {
			return err
		}
		if curMeta.Metadata.ResourceVersion != meta.ResourceVersion {
			return fmt.Errorf("%s %q: %w", kind, meta.Name, ErrConflict)
		}
		if curMeta.Metadata.UID != meta.UID {
			return fmt.Errorf("%s %q: UID mismatch: %w", kind, meta.Name, ErrConflict)
		}
		rv, err := nextRV(tx)
		if err != nil {
			return err
		}
		meta.ResourceVersion = rv
		if data, err = json.Marshal(obj); err != nil {
			return err
		}
		return b.Put([]byte(meta.Name), data)
	})
	if err != nil {
		meta.ResourceVersion = saved
		return err
	}
	s.bcast.publish(api.WatchEvent{Type: api.Modified, Kind: kind, Name: meta.Name, ResourceVersion: meta.ResourceVersion, Object: data})
	return nil
}

// Delete implements Store.
func (s *BoltStore) Delete(kind, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var data []byte
	var rv uint64
	err := s.db.Update(func(tx *bolt.Tx) error {
		b, err := s.bucket(tx, kind)
		if err != nil {
			return err
		}
		cur := b.Get([]byte(name))
		if cur == nil {
			return fmt.Errorf("%s %q %w", kind, name, ErrNotFound)
		}
		data = append([]byte(nil), cur...)
		if rv, err = nextRV(tx); err != nil {
			return err
		}
		return b.Delete([]byte(name))
	})
	if err != nil {
		return err
	}
	s.bcast.publish(api.WatchEvent{Type: api.Deleted, Kind: kind, Name: name, ResourceVersion: rv, Object: data})
	return nil
}

// Subscribe implements Store.
func (s *BoltStore) Subscribe(buffer int) (<-chan api.WatchEvent, func()) {
	return s.bcast.subscribe(buffer)
}

func newUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// broadcaster fans out watch events to subscribers without ever blocking
// the writer: a subscriber whose buffer is full is dropped.
type broadcaster struct {
	mu     sync.Mutex
	subs   map[int]chan api.WatchEvent
	nextID int
}

func newBroadcaster() *broadcaster {
	return &broadcaster{subs: map[int]chan api.WatchEvent{}}
}

func (b *broadcaster) subscribe(buffer int) (<-chan api.WatchEvent, func()) {
	if buffer <= 0 {
		buffer = 64
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.nextID
	b.nextID++
	ch := make(chan api.WatchEvent, buffer)
	b.subs[id] = ch
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if c, ok := b.subs[id]; ok {
			close(c)
			delete(b.subs, id)
		}
	}
}

func (b *broadcaster) publish(ev api.WatchEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, ch := range b.subs {
		select {
		case ch <- ev:
		default:
			close(ch)
			delete(b.subs, id)
		}
	}
}

func (b *broadcaster) closeAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, ch := range b.subs {
		close(ch)
		delete(b.subs, id)
	}
}
