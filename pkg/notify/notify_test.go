package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/secretbox"
	"github.com/Orestmega/flotilla/pkg/store"
)

type sink struct {
	mu       sync.Mutex
	requests []map[string]any
	paths    []string
}

func (s *sink) handler(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	s.requests = append(s.requests, body)
	s.paths = append(s.paths, r.URL.Path)
	s.mu.Unlock()
}

func (s *sink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func waitCount(t *testing.T, s *sink, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && s.count() < n {
		time.Sleep(20 * time.Millisecond)
	}
	if s.count() != n {
		t.Fatalf("expected %d deliveries, got %d", n, s.count())
	}
}

func TestDeliveryDedupeAndTelegram(t *testing.T) {
	st, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, _ := secretbox.LoadOrCreate(t.TempDir())
	s := &sink{}
	srv := httptest.NewServer(http.HandlerFunc(s.handler))
	defer srv.Close()

	hook := &api.NotificationChannel{Metadata: api.ObjectMeta{Name: "hook"},
		Spec: api.NotificationChannelSpec{Type: api.ChannelWebhook, URL: box.Seal(srv.URL + "/hook"), Events: []string{api.NotifyCrash}}}
	tg := &api.NotificationChannel{Metadata: api.ObjectMeta{Name: "tg"},
		Spec: api.NotificationChannelSpec{Type: api.ChannelTelegram, TelegramToken: box.Seal("123:secret"), TelegramChatID: "42", Events: []string{api.NotifyNodeDown}}}
	_ = st.Create(hook)
	_ = st.Create(tg)

	n := &Notifier{Store: st, Secrets: box, TelegramAPI: srv.URL}
	crash := api.Event{InvolvedObject: api.ObjectReference{Kind: api.KindPod, Name: "web-1"}, Reason: "BackOff", Message: "Process exited (code 1)"}
	n.Handle(crash)
	waitCount(t, s, 1)
	n.Handle(crash)                                                                                               // repeat within the quiet period: suppressed
	n.Handle(api.Event{InvolvedObject: api.ObjectReference{Kind: api.KindPod, Name: "web-1"}, Reason: "Started"}) // not notifiable
	time.Sleep(200 * time.Millisecond)
	if s.count() != 1 {
		t.Fatalf("duplicate or irrelevant event delivered: %d", s.count())
	}
	if s.requests[0]["category"] != api.NotifyCrash || !strings.Contains(s.requests[0]["text"].(string), "web-1") {
		t.Fatalf("webhook payload: %+v", s.requests[0])
	}

	n.Handle(api.Event{InvolvedObject: api.ObjectReference{Kind: api.KindNode, Name: "pc-2"}, Reason: "NodeNotReady", Message: "offline"})
	waitCount(t, s, 2)
	if s.paths[1] != "/bot123:secret/sendMessage" || s.requests[1]["chat_id"] != "42" {
		t.Fatalf("telegram request: %s %+v", s.paths[1], s.requests[1])
	}

	if err := n.Test(context.Background(), "hook"); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Get[api.NotificationChannel](st, "hook")
	if got.Status.LastSent == nil || got.Status.LastError != "" {
		t.Fatalf("status not recorded: %+v", got.Status)
	}
}

func TestCategory(t *testing.T) {
	cases := map[string]string{"BackOff": api.NotifyCrash, "NodeNotReady": api.NotifyNodeDown, "RolloutComplete": api.NotifyDeploy,
		"BackoffLimitExceeded": api.NotifyJob, "ScaledUp": api.NotifyScale, "Scheduled": ""}
	for reason, want := range cases {
		if got := Category(api.Event{Reason: reason}); got != want {
			t.Errorf("%s: %q, want %q", reason, got, want)
		}
	}
}
