package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Orestmega/flotilla/pkg/server"
)

// "flotilla login" on another computer asks to compare a fingerprint with
// the one in the window of the server.
func TestServerShowsAddressAndFingerprint(t *testing.T) {
	cp, err := server.New(server.Config{
		Listen: "127.0.0.1:0", DataDir: t.TempDir(), IngressAddr: "off", DisableProxy: true,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	shown := fmt.Sprintln(addresses(cp)...)
	for _, want := range []string{"http://" + cp.Addr(), "ca-hash " + cp.CAFingerprint()} {
		if !strings.Contains(shown, want) {
			t.Errorf("%q is missing in %q", want, shown)
		}
	}
	if strings.Contains(shown, "network") {
		t.Errorf("not reachable from the network, but shows %q", shown)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := cp.Run(ctx); err != nil { // closes everything
		t.Error(err)
	}
}
