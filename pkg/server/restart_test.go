package server

import (
	"context"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

// The dashboard's event log must not be empty after every restart, and old
// crashes must not be sent to Telegram a second time.
func TestEventLogSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	sameDir := func(c *Config) { c.DataDir = dir }

	cp, stop := startControlPlane(t, sameDir)
	cp.rec.Eventf(api.KindPod, "web-1", api.EventWarning, "BackOff", "crashed 3 times")
	stop()

	cp, _ = startControlPlane(t, sameDir)
	notified := make(chan api.Event, 1)
	cp.rec.OnEvent(func(ev api.Event) { notified <- ev })
	c := client.New(cp.LocalURL()).WithStaticToken(cp.Token())
	var list api.List[api.Event]
	if err := c.List(context.Background(), "events", client.ListOptions{}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Reason != "BackOff" || list.Items[0].Count != 1 {
		t.Fatalf("events after a restart: %+v", list.Items)
	}
	select {
	case ev := <-notified:
		t.Fatalf("notified again about %+v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}
