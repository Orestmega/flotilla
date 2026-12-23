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

// quiet suppresses repeats of the same alert for this long.
const quiet = 5 * time.Minute

// Notifier delivers events to the configured channels.
type Notifier struct {
	Store   store.Store
	Secrets *secretbox.Box
	Log     *slog.Logger
	Client  *http.Client
	// TelegramAPI is the Bot API base URL (overridable in tests).
	TelegramAPI string

	mu       sync.Mutex
	lastSent map[string]time.Time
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
	text := fmt.Sprintf("%s flotilla · %s %s\n%s\n(%s)", icons[cat], strings.ToLower(ev.InvolvedObject.Kind), ev.InvolvedObject.Name, ev.Message, host)
	for _, ch := range channels {
		if ch.Spec.Disabled || !contains(ch.Spec.Events, cat) {
			continue
		}
		key := ch.Metadata.Name + "|" + ev.InvolvedObject.Kind + "|" + ev.InvolvedObject.Name + "|" + cat
		if !n.allow(key) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := n.send(ctx, ch, text, map[string]any{
			"category": cat, "reason": ev.Reason, "kind": ev.InvolvedObject.Kind, "name": ev.InvolvedObject.Name,
			"message": ev.Message, "type": ev.Type, "time": ev.LastTimestamp, "host": host,
		})
		cancel()
		n.recordResult(ch.Metadata.Name, err)
	}
}

func (n *Notifier) allow(key string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.lastSent == nil {
		n.lastSent = map[string]time.Time{}
	}
	if t, ok := n.lastSent[key]; ok && time.Since(t) < quiet {
		return false
	}
	n.lastSent[key] = time.Now()
	return true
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
