package apiserver_test

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/apiserver"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/secretbox"
	"github.com/Orestmega/flotilla/pkg/store"
)

// sealedSetup is an API server that encrypts, and its store.
func sealedSetup(t *testing.T) (*client.Client, store.Store) {
	t.Helper()
	box, err := secretbox.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenBolt(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(apiserver.New(s, events.NewRecorder(10), slog.New(slog.NewTextHandler(io.Discard, nil)), apiserver.Options{Secrets: box}))
	t.Cleanup(func() {
		srv.Close()
		_ = s.Close()
	})
	return client.New(srv.URL), s
}

func listSecrets(t *testing.T, c *client.Client) map[string]*api.Secret {
	t.Helper()
	var list api.List[*api.Secret]
	if err := c.List(context.Background(), "secrets", client.ListOptions{}, &list); err != nil {
		t.Fatalf("nobody can list secrets any more: %v", err)
	}
	out := map[string]*api.Secret{}
	for _, s := range list.Items {
		out[s.Metadata.Name] = s
	}
	return out
}

func newSecret(name string, data map[string]string) *api.Secret {
	return &api.Secret{Metadata: api.ObjectMeta{Name: name}, Data: data}
}

// A value may look like one that flotilla has encrypted itself. It was
// stored as it is, could not be decrypted later, and took the list of all
// secrets with it.
func TestValueThatLooksEncrypted(t *testing.T) {
	c, s := sealedSetup(t)
	ctx := context.Background()
	const odd = "enc:v1:zzz"
	if err := c.Create(ctx, "secrets", newSecret("odd", map[string]string{"K": odd}), nil); err != nil {
		t.Fatal(err)
	}
	stored, err := store.Get[api.Secret](s, "odd")
	if err != nil || stored.Data["K"] == odd {
		t.Errorf("stored as %q (%v), want it encrypted", stored.Data["K"], err)
	}
	if err := s.Create(newSecret("from-0.1.0", map[string]string{"K": odd})); err != nil {
		t.Fatal(err)
	}
	for name, secret := range listSecrets(t, c) {
		if secret.Data["K"] != odd {
			t.Errorf("%s: the value became %q", name, secret.Data["K"])
		}
	}
}

// After the key file was replaced, old values are lost. The rest must stay
// usable, and it must be possible to enter the value again.
func TestUnreadableValueHarmsNothingElse(t *testing.T) {
	c, s := sealedSetup(t)
	ctx := context.Background()
	other, err := secretbox.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Create(ctx, "secrets", newSecret("good", map[string]string{"K": "v"}), nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Create(newSecret("lost", map[string]string{"A": other.Seal("a"), "B": "plain", "C": other.Seal("c")})); err != nil {
		t.Fatal(err)
	}
	all := listSecrets(t, c)
	if got := all["good"]; got.Data["K"] != "v" || got.Unreadable != nil {
		t.Errorf("another secret: %+v", got)
	}
	lost := all["lost"]
	if want := map[string]string{"A": "", "B": "plain", "C": ""}; !reflect.DeepEqual(lost.Data, want) {
		t.Errorf("values = %v, want %v", lost.Data, want)
	}
	if want := []string{"A", "C"}; !reflect.DeepEqual(lost.Unreadable, want) {
		t.Errorf("unreadable = %v, want %v", lost.Unreadable, want)
	}
	// An app must not start with an empty password.
	if err := c.Get(ctx, "secrets", "lost", &api.Secret{}); err == nil {
		t.Error("reading the secret itself did not report the lost values")
	}

	lost.Data["A"], lost.Data["C"] = "new a", "new c"
	if err := c.Update(ctx, "secrets", "lost", lost, nil); err != nil {
		t.Fatalf("the values cannot be entered again: %v", err)
	}
	var got api.Secret
	if err := c.Get(ctx, "secrets", "lost", &got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"A": "new a", "B": "plain", "C": "new c"}; !reflect.DeepEqual(got.Data, want) || got.Unreadable != nil {
		t.Errorf("after entering them again: %+v", got)
	}
}

func TestUnreadableChannelIsListed(t *testing.T) {
	c, s := sealedSetup(t)
	other, err := secretbox.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ch := &api.NotificationChannel{Metadata: api.ObjectMeta{Name: "team"}}
	ch.Spec.Type, ch.Spec.URL = api.ChannelSlack, other.Seal("https://hooks.slack.com/x")
	if err := s.Create(ch); err != nil {
		t.Fatal(err)
	}
	var list api.List[*api.NotificationChannel]
	if err := c.List(context.Background(), "notificationchannels", client.ListOptions{}, &list); err != nil {
		t.Fatalf("nobody can list channels any more: %v", err)
	}
	if got := list.Items[0]; got.Spec.URL != "" || got.Status.LastError == "" {
		t.Errorf("url = %q, last error = %q; want no address and the reason", got.Spec.URL, got.Status.LastError)
	}
}
