package notify

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

// testNotifier has one webhook that gets everything. The returned function
// raises an alert, waits for it, and says how many messages have arrived.
func testNotifier(t *testing.T, clock *time.Time, broken *atomic.Bool) (*Notifier, func(reason, kind, name, msg string) int32) {
	t.Helper()
	var got atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if broken != nil && broken.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		got.Add(1)
	}))
	t.Cleanup(srv.Close)
	st, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ch := &api.NotificationChannel{Metadata: api.ObjectMeta{Name: "hook"}, Spec: api.NotificationChannelSpec{Type: api.ChannelWebhook, URL: srv.URL,
		Events: []string{api.NotifyCrash, api.NotifyDeploy, api.NotifyJob}}}
	if err := st.Create(ch); err != nil {
		t.Fatal(err)
	}
	n := &Notifier{Store: st, now: func() time.Time { return *clock }}
	return n, func(reason, kind, name, msg string) int32 {
		ev := api.Event{InvolvedObject: api.ObjectReference{Kind: kind, Name: name}, Reason: reason, Message: msg}
		n.dispatch(Category(ev), ev)
		return got.Load()
	}
}

// An app that kept crashing sent a message every five minutes, forever.
func TestCrashLoopIsReportedLessAndLessOften(t *testing.T) {
	clock := time.Now()
	n, _ := testNotifier(t, &clock, nil)
	start := clock
	var sent []time.Duration
	for clock.Sub(start) < 24*time.Hour {
		if n.allow("payments") {
			sent = append(sent, clock.Sub(start).Round(time.Minute))
		}
		clock = clock.Add(30 * time.Second)
	}
	want := []time.Duration{0, 5 * time.Minute, 20 * time.Minute, 65 * time.Minute, 200 * time.Minute, 560 * time.Minute, 920 * time.Minute, 1280 * time.Minute}
	if len(sent) != len(want) {
		t.Fatalf("%d messages in a day, want %d: %v", len(sent), len(want), sent)
	}
	for i := range want {
		if sent[i] != want[i] {
			t.Errorf("message %d after %s, want %s", i, sent[i], want[i])
		}
	}
	clock = clock.Add(2 * time.Hour)
	if !n.allow("payments") {
		t.Error("a crash after two good hours is not reported")
	}
}

func TestWhatSharesAnAlert(t *testing.T) {
	clock := time.Now()
	n, raise := testNotifier(t, &clock, nil)
	owned := func(o api.Object, kind, name string) {
		o.GetObjectMeta().OwnerReferences = []api.OwnerReference{{Kind: kind, Name: name}}
		if err := n.Store.Create(o); err != nil {
			t.Fatal(err)
		}
	}
	owned(&api.ReplicaSet{Metadata: api.ObjectMeta{Name: "web-1"}}, api.KindDeployment, "web")
	owned(&api.Pod{Metadata: api.ObjectMeta{Name: "web-1-a"}}, api.KindReplicaSet, "web-1")
	owned(&api.Pod{Metadata: api.ObjectMeta{Name: "web-1-b"}}, api.KindReplicaSet, "web-1")
	owned(&api.Job{Metadata: api.ObjectMeta{Name: "backup-1"}}, api.KindCronJob, "backup")
	owned(&api.Job{Metadata: api.ObjectMeta{Name: "backup-2"}}, api.KindCronJob, "backup")

	for _, c := range []struct {
		what, reason, kind, name, msg string
		want                          int32
	}{
		{"a crash", "BackOff", api.KindPod, "web-1-a", "Process exited", 1},
		{"another instance of the same app", "BackOff", api.KindPod, "web-1-b", "Process exited", 1},
		{"an instance that is gone already", "BackOff", api.KindPod, "old", "Process exited", 2},
		{"a run of a cron job", "BackoffLimitExceeded", api.KindJob, "backup-1", "Job failed", 3},
		{"its next run", "BackoffLimitExceeded", api.KindJob, "backup-2", "Job failed", 3},
		{"a new version", "RolloutComplete", api.KindDeployment, "web", "Revision 2 is available (2/2 ready)", 4},
		{"and one more a minute later", "RolloutComplete", api.KindDeployment, "web", "Revision 3 is available (2/2 ready)", 5},
	} {
		if got := raise(c.reason, c.kind, c.name, c.msg); got != c.want {
			t.Errorf("after %s: %d messages, want %d", c.what, got, c.want)
		}
	}
}

// A message that did not get through counted as sent.
func TestFailedMessageIsSentAgain(t *testing.T) {
	clock := time.Now()
	var broken atomic.Bool
	_, raise := testNotifier(t, &clock, &broken)
	broken.Store(true)
	raise("BackOff", api.KindPod, "web", "Process exited")
	broken.Store(false)
	if got := raise("BackOff", api.KindPod, "web", "Process exited"); got != 0 {
		t.Errorf("tried again at once")
	}
	clock = clock.Add(2 * time.Minute)
	if got := raise("BackOff", api.KindPod, "web", "Process exited"); got != 1 {
		t.Errorf("%d messages after the connection is back, want 1", got)
	}
}
