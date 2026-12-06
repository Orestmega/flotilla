package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

func openTest(t *testing.T) (*BoltStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := OpenBolt(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func TestCRUD(t *testing.T) {
	s, _ := openTest(t)
	svc := &api.Service{Metadata: api.ObjectMeta{Name: "web"}}
	if err := s.Create(svc); err != nil {
		t.Fatal(err)
	}
	if svc.Metadata.UID == "" || svc.Metadata.ResourceVersion == 0 || svc.Kind != api.KindService {
		t.Fatalf("system fields not set: %+v", svc)
	}
	if err := s.Create(&api.Service{Metadata: api.ObjectMeta{Name: "web"}}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("duplicate create: %v", err)
	}

	got, err := Get[api.Service](s, "web")
	if err != nil || got.Metadata.UID != svc.Metadata.UID {
		t.Fatalf("get: %v %+v", err, got)
	}

	got.Spec.Selector = map[string]string{"app": "web"}
	if err := s.Update(got); err != nil {
		t.Fatal(err)
	}
	if got.Metadata.ResourceVersion <= svc.Metadata.ResourceVersion {
		t.Fatal("resource version did not increase")
	}

	// A stale write must fail.
	svc.Spec.Selector = map[string]string{"app": "stale"}
	if err := s.Update(svc); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update: %v", err)
	}

	list, err := List[api.Service](s)
	if err != nil || len(list) != 1 || list[0].Spec.Selector["app"] != "web" {
		t.Fatalf("list: %v %+v", err, list)
	}

	if err := s.Delete(api.KindService, "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := Get[api.Service](s, "web"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
	if err := s.Delete(api.KindService, "web"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("double delete: %v", err)
	}
}

func TestMutateRetriesAndNoChange(t *testing.T) {
	s, _ := openTest(t)
	if err := s.Create(&api.Pod{Metadata: api.ObjectMeta{Name: "p"}}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, err := Mutate[api.Pod](s, "p", func(p *api.Pod) error {
		calls++
		if calls == 1 {
			// Simulate a concurrent writer between our read and write.
			other, _ := Get[api.Pod](s, "p")
			other.Status.RestartCount = 7
			if err := s.Update(other); err != nil {
				t.Fatal(err)
			}
		}
		p.Spec.NodeName = "n1"
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("mutate: err=%v calls=%d", err, calls)
	}
	p, _ := Get[api.Pod](s, "p")
	if p.Spec.NodeName != "n1" || p.Status.RestartCount != 7 {
		t.Fatalf("lost update: %+v", p)
	}

	rv := p.Metadata.ResourceVersion
	if _, err := Mutate[api.Pod](s, "p", func(*api.Pod) error { return ErrNoChange }); err != nil {
		t.Fatal(err)
	}
	p, _ = Get[api.Pod](s, "p")
	if p.Metadata.ResourceVersion != rv {
		t.Fatal("ErrNoChange still wrote")
	}
}

func TestWatchEvents(t *testing.T) {
	s, _ := openTest(t)
	events, cancel := s.Subscribe(10)
	defer cancel()

	n := &api.Node{Metadata: api.ObjectMeta{Name: "n1"}}
	_ = s.Create(n)
	n.Spec.Unschedulable = true
	_ = s.Update(n)
	_ = s.Delete(api.KindNode, "n1")

	want := []string{api.Added, api.Modified, api.Deleted}
	var lastRV uint64
	for _, typ := range want {
		select {
		case ev := <-events:
			if ev.Type != typ || ev.Kind != api.KindNode || ev.Name != "n1" {
				t.Fatalf("got %+v, want %s", ev, typ)
			}
			if ev.ResourceVersion <= lastRV {
				t.Fatal("events out of order")
			}
			lastRV = ev.ResourceVersion
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %s", typ)
		}
	}
}

func TestSlowSubscriberIsDropped(t *testing.T) {
	s, _ := openTest(t)
	events, cancel := s.Subscribe(1)
	defer cancel()
	for _, name := range []string{"a", "b", "c"} {
		_ = s.Create(&api.Node{Metadata: api.ObjectMeta{Name: name}})
	}
	<-events // the one buffered event
	if _, ok := <-events; ok {
		t.Fatal("expected channel to be closed for slow subscriber")
	}
}

func TestPersistence(t *testing.T) {
	s, path := openTest(t)
	_ = s.Create(&api.Deployment{Metadata: api.ObjectMeta{Name: "web"}})
	rv := s.CurrentResourceVersion()
	_ = s.Close()

	s2, err := OpenBolt(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if _, err := Get[api.Deployment](s2, "web"); err != nil {
		t.Fatalf("object lost after reopen: %v", err)
	}
	if s2.CurrentResourceVersion() != rv {
		t.Fatal("resource version not persisted")
	}
}
