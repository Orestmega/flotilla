package notify

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/store"
)

// Whoever knows the address of a webhook can write to it. Errors are shown
// to everybody who may see the channels, and are written to the log.
func TestErrorsDoNotShowTheAddress(t *testing.T) {
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "Cannot POST "+r.URL.String()) // Express does this
	}))
	defer echo.Close()

	for name, c := range map[string]struct{ typ, url, want string }{
		"no contact":     {api.ChannelSlack, "http://127.0.0.1:1/services/s3cret", "send failed: "},
		"not an address": {api.ChannelDiscord, "http://127.0.0.1:x/s3cret", "send failed: "},
		"echoed":         {api.ChannelWebhook, echo.URL + "/hooks/s3cret?key=s3cret", "webhook answered 404: Cannot POST ***"},
		"telegram":       {api.ChannelTelegram, "", "send failed: "},
	} {
		t.Run(name, func(t *testing.T) {
			st, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			ch := &api.NotificationChannel{Metadata: api.ObjectMeta{Name: "team"}}
			ch.Spec.Type, ch.Spec.URL = c.typ, c.url
			if c.typ == api.ChannelTelegram {
				ch.Spec.TelegramToken = "123:s3cret"
			}
			if err := st.Create(ch); err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			n := &Notifier{Store: st, TelegramAPI: "http://127.0.0.1:1", Log: slog.New(slog.NewTextHandler(&log, nil))}
			err = n.Test(t.Context(), "team")
			if err == nil {
				t.Fatal("no error")
			}
			got, _ := store.Get[api.NotificationChannel](st, "team")
			if !strings.HasPrefix(err.Error(), c.want) || got.Status.LastError != err.Error() {
				t.Errorf("error %q, status %q; want %q", err, got.Status.LastError, c.want)
			}
			if all := err.Error() + got.Status.LastError + log.String(); strings.Contains(all, "s3cret") {
				t.Errorf("the secret address is shown: %s", all)
			}
		})
	}
}
