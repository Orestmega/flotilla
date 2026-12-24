// Package notify forwards important cluster events (crashes, offline
// computers, finished rollouts, failed jobs, autoscaling) to Telegram,
// Discord, Slack or any webhook.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/secretbox"
	"github.com/Orestmega/flotilla/pkg/store"
)

// An app that crashes all night must not fill the chat. The same alert is
// repeated after quiet at the earliest, and then less and less often, down to
// once in longest. After a calm hour it is news again.
const (
	quiet   = 5 * time.Minute
	longest = 6 * time.Hour
	calm    = time.Hour
	retry   = time.Minute // after a message that did not get through
)

// Notifier delivers events to the configured channels.
type Notifier struct {
	Store   store.Store
	Secrets *secretbox.Box
	Log     *slog.Logger
	Client  *http.Client
	// TelegramAPI is the Bot API base URL (overridable in tests).
	TelegramAPI string

	mu     sync.Mutex
	alerts map[string]*alert
	now    func() time.Time // for tests; nil means time.Now
}

type alert struct {
	seen  time.Time     // when it was raised last
	next  time.Time     // when it may be sent again
	pause time.Duration // how long to wait after that
}

// Category maps an event to a notification category ("" = not notified).
func Category(ev api.Event) string {
	switch ev.Reason {
	case "BackOff", "OOMKilled", "FailedStart":
		return api.NotifyCrash
	case "Unhealthy":
		if strings.Contains(ev.Message, "Liveness") {
			return api.NotifyCrash
		}
	case "NodeNotReady":
		return api.NotifyNodeDown
	case "RolloutComplete":
		return api.NotifyDeploy
	case "BackoffLimitExceeded", "DeadlineExceeded":
		return api.NotifyJob
	case "ScaledUp", "ScaledDown":
		return api.NotifyScale
	}
	return ""
}

var icons = map[string]string{
	api.NotifyCrash: "🔴", api.NotifyNodeDown: "🖥️", api.NotifyDeploy: "✅", api.NotifyJob: "⚠️", api.NotifyScale: "📈",
}

// Handle is called for every recorded event. It returns immediately.
func (n *Notifier) Handle(ev api.Event) {
	cat := Category(ev)
	if cat == "" {
		return
	}
	go n.dispatch(cat, ev)
}

func (n *Notifier) dispatch(cat string, ev api.Event) {
	channels, err := store.List[api.NotificationChannel](n.Store)
	if err != nil {
		return
	}
	host, _ := os.Hostname()
	subject := cat + "|" + n.root(ev.InvolvedObject)
	if cat == api.NotifyDeploy {
		subject += "|" + ev.Message // every version is news
	}
	text := fmt.Sprintf("%s flotilla · %s %s\n%s\n(%s)", icons[cat], strings.ToLower(ev.InvolvedObject.Kind), ev.InvolvedObject.Name, ev.Message, host)
	for _, ch := range channels {
		if ch.Spec.Disabled || !contains(ch.Spec.Events, cat) {
			continue
		}
		key := ch.Metadata.Name + "|" + subject
		if !n.allow(key) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := n.send(ctx, ch, text, map[string]any{
			"category": cat, "reason": ev.Reason, "kind": ev.InvolvedObject.Kind, "name": ev.InvolvedObject.Name,
			"message": ev.Message, "type": ev.Type, "time": ev.LastTimestamp, "host": host,
		})
		cancel()
		if err != nil {
			n.failed(key)
		}
		n.recordResult(ch.Metadata.Name, err)
	}
}

// root names what an object belongs to: the app of an instance, the cron job
// of a run. All its instances and runs share their alerts.
func (n *Notifier) root(ref api.ObjectReference) string {
	kind, name := ref.Kind, ref.Name
	for {
		var o api.Object
		switch kind {
		case api.KindPod:
			o = &api.Pod{}
		case api.KindReplicaSet:
			o = &api.ReplicaSet{}
		case api.KindJob:
			o = &api.Job{}
		default:
			return kind + "/" + name
		}
		if err := n.Store.Get(kind, name, o); err != nil || len(o.GetObjectMeta().OwnerReferences) == 0 {
			return kind + "/" + name
		}
		owner := o.GetObjectMeta().OwnerReferences[0]
		kind, name = owner.Kind, owner.Name
	}
}

func (n *Notifier) time() time.Time {
	if n.now != nil {
		return n.now()
	}
	return time.Now()
}

// allow tells whether an alert that was just raised is to be sent.
func (n *Notifier) allow(key string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.time()
	a := n.alerts[key]
	if a == nil || now.Sub(a.seen) > calm {
		if n.alerts == nil {
			n.alerts = map[string]*alert{}
		}
		for k, old := range n.alerts { // the ones that are over
			if now.Sub(old.seen) > calm {
				delete(n.alerts, k)
			}
		}
		n.alerts[key] = &alert{seen: now, next: now.Add(quiet), pause: 3 * quiet}
		return true
	}
	a.seen = now
	if now.Before(a.next) {
		return false
	}
	a.next, a.pause = now.Add(a.pause), min(3*a.pause, longest)
	return true
}

// failed lets an alert that did not get through be sent again soon.
func (n *Notifier) failed(key string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if a := n.alerts[key]; a != nil {
		a.next, a.pause = n.time().Add(retry), quiet
	}
}

// Test sends a test message through the named channel.
func (n *Notifier) Test(ctx context.Context, name string) error {
	ch, err := store.Get[api.NotificationChannel](n.Store, name)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	err = n.send(ctx, ch, "✅ flotilla: test notification from "+host+". Alerts will arrive here.",
		map[string]any{"category": "test", "message": "test notification", "host": host, "time": time.Now().UTC()})
	n.recordResult(name, err)
	return err
}

func (n *Notifier) send(ctx context.Context, ch *api.NotificationChannel, text string, payload map[string]any) error {
	open := func(s string) (string, error) { return n.Secrets.Open(s) }
	var address string
	var body any
	switch ch.Spec.Type {
	case api.ChannelTelegram:
		tok, err := open(ch.Spec.TelegramToken)
		if err != nil {
			return err
		}
		base := n.TelegramAPI
		if base == "" {
			base = "https://api.telegram.org"
		}
		address = base + "/bot" + tok + "/sendMessage"
		body = map[string]any{"chat_id": ch.Spec.TelegramChatID, "text": text, "disable_web_page_preview": true}
	case api.ChannelDiscord:
		u, err := open(ch.Spec.URL)
		if err != nil {
			return err
		}
		address, body = u, map[string]any{"content": text}
	case api.ChannelSlack:
		u, err := open(ch.Spec.URL)
		if err != nil {
			return err
		}
		address, body = u, map[string]any{"text": text}
	default:
		u, err := open(ch.Spec.URL)
		if err != nil {
			return err
		}
		payload["text"] = text
		address, body = u, payload
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("send failed: %w", withoutAddress(err))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "flotilla-notify")
	client := n.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("send failed: %w", withoutAddress(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(b))
		if len(req.URL.Path) > 1 { // some servers repeat it: "Cannot POST /hooks/..."
			msg = strings.NewReplacer(req.URL.RequestURI(), "***", req.URL.Path, "***").Replace(msg)
		}
		return fmt.Errorf("%s answered %d: %s", ch.Spec.Type, resp.StatusCode, msg)
	}
	return nil
}

// withoutAddress returns what went wrong, but not where. The address is a
// secret: it contains the token of the bot, or lets anybody write to the
// webhook. The error is shown in the dashboard and written to the log.
func withoutAddress(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (n *Notifier) recordResult(name string, sendErr error) {
	_, err := store.Mutate[api.NotificationChannel](n.Store, name, func(cur *api.NotificationChannel) error {
		if sendErr != nil {
			cur.Status.LastError = sendErr.Error()
			return nil
		}
		now := time.Now().UTC()
		cur.Status.LastSent, cur.Status.LastError = &now, ""
		return nil
	})
	if err != nil && n.Log != nil {
		n.Log.Debug("record notification result", "err", err)
	}
	if sendErr != nil && n.Log != nil {
		n.Log.Warn("notification failed", "channel", name, "err", sendErr)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
