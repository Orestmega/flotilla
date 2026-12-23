// Package cli implements the flotilla command: running the control plane
// and nodes, and controlling a cluster from the command line.
package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Orestmega/flotilla/internal/version"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/pki"
	"github.com/Orestmega/flotilla/pkg/server"
)

type rootOptions struct {
	server string
	token  string
	ca     string // --ca-hash
}

// client returns an API client. The token comes from --token (or
// FLOTILLA_TOKEN), else from "flotilla login", else - for a flotilla on this
// computer - from its data directory, so local commands just work.
func (o *rootOptions) client() *client.Client {
	tok := tokenOrEnv(o.token)
	if tok == "" {
		tok = loadCLIConfig().Servers[serverKey(o.server)].Token
	}
	if tok == "" && isLocalURL(o.server) {
		tok, _ = auth.TokenFile(localDataDir())
	}
	return o.secure(client.New(o.server).WithStaticToken(tok))
}

// tokenOrEnv returns the value of a --token flag, or else FLOTILLA_TOKEN.
// The variable must not be the default of the flag: --help prints defaults.
func tokenOrEnv(flag string) string {
	if flag != "" {
		return flag
	}
	return os.Getenv("FLOTILLA_TOKEN")
}

// anonymousClient talks to the server without credentials (to log in).
func (o *rootOptions) anonymousClient() *client.Client { return o.secure(client.New(o.server)) }

func (o *rootOptions) clientWithToken(tok string) *client.Client {
	return o.secure(client.New(o.server).WithStaticToken(tok))
}

// caHash finds the pin of an https server: --ca-hash, the one saved by
// "flotilla login", or the CA of a flotilla running on this computer.
func (o *rootOptions) caHash() string {
	if o.ca != "" {
		return o.ca
	}
	if h := loadCLIConfig().Servers[serverKey(o.server)].CAHash; h != "" {
		return h
	}
	if isLocalURL(o.server) {
		return localCAHash()
	}
	return ""
}

// secure makes the client verify an https server against its pinned CA.
// Without a pin, the system's certificate authorities are used (for a
// server with a publicly trusted certificate).
func (o *rootOptions) secure(c *client.Client) *client.Client {
	if !strings.HasPrefix(strings.ToLower(o.server), "https://") {
		return c
	}
	if h := o.caHash(); h != "" {
		c.WithTLS(pki.PinnedCA(h))
	}
	return c
}

// checkPlainHTTP must run before the first request with a password or token.
//
// A flotilla server accepts plain http:// only from its own computer. But it
// can refuse a request only after it has received it, and by then everybody
// on the network could have read it. So ask first, without the secret.
func checkPlainHTTP(cmd *cobra.Command, server, secret string) error {
	rest, plain := strings.CutPrefix(strings.ToLower(server), "http://")
	if !plain || isLocalURL(server) {
		return nil
	}
	err := client.New(server).Do(cmd.Context(), http.MethodGet, "/api/auth/status", nil, nil)
	var ae *client.APIError
	if errors.As(err, &ae) && ae.Reason == "HTTPSRequired" {
		return fmt.Errorf("the server accepts only encrypted connections from other computers: use --server https://%s", rest)
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "warning: plain http:// to another computer sends %s unencrypted\n", secret)
	return nil
}

// localCAHash is the fingerprint of the CA of a flotilla on this computer.
func localCAHash() string {
	b, err := os.ReadFile(filepath.Join(localDataDir(), pki.Dir, "ca.crt"))
	if err != nil {
		return ""
	}
	cert, err := pki.ParseCertPEM(b)
	if err != nil {
		return ""
	}
	return pki.Fingerprint(cert.Raw)
}

// localDataDir is the data directory of a flotilla running on this computer
// (FLOTILLA_DATA_DIR or the per-user default).
func localDataDir() string {
	if dir := os.Getenv("FLOTILLA_DATA_DIR"); dir != "" {
		return dir
	}
	return server.DefaultDataDir()
}

func isLocalURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// NewRootCommand builds the flotilla command tree.
func NewRootCommand() *cobra.Command {
	opts := &rootOptions{}
	cmd := &cobra.Command{
		Use:   "flotilla",
		Short: "flotilla runs and looks after your apps",
		Long: `flotilla runs your programs, keeps them healthy and spreads them across computers.

Run "flotilla" without arguments (or double-click it) to start everything on
this computer and open the dashboard in your browser.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runUp(cmd, defaultUpOptions())
		},
	}
	def := os.Getenv("FLOTILLA_SERVER")
	if def == "" {
		def = "http://127.0.0.1:7070"
	}
	cmd.PersistentFlags().StringVarP(&opts.server, "server", "s", def, "flotilla API server URL (env FLOTILLA_SERVER)")
	cmd.PersistentFlags().StringVar(&opts.token, "token", "", "cluster token (env FLOTILLA_TOKEN; found automatically on this computer)")
	cmd.PersistentFlags().StringVar(&opts.ca, "ca-hash", os.Getenv("FLOTILLA_CA_HASH"), "fingerprint of an https server's certificate authority (env FLOTILLA_CA_HASH; saved by \"flotilla login\")")

	cmd.AddGroup(
		&cobra.Group{ID: "run", Title: "Running flotilla:"},
		&cobra.Group{ID: "apps", Title: "Managing apps:"},
		&cobra.Group{ID: "cluster", Title: "Cluster and computers:"},
		&cobra.Group{ID: "access", Title: "Accounts and access:"},
	)
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			cmd.AddCommand(c)
		}
	}
	add("run", newUpCommand(), newServerCommand(), newAgentCommand(), newResetPasswordCommand(), newDemoAppCommand())
	add("apps",
		newApplyCommand(opts), newGetCommand(opts), newDescribeCommand(opts), newDeleteCommand(opts),
		newLogsCommand(opts), newScaleCommand(opts), newRolloutCommand(opts), newTriggerCommand(opts), newPullCommand(opts),
	)
	add("access", newLoginCommand(opts), newLogoutCommand(opts), newAuthCommand(opts), newCreateCommand(opts), newAuditCommand(opts))
	add("cluster", newTopCommand(opts), newEventsCommand(opts), newCordonCommand(opts, true), newCordonCommand(opts, false), newDrainCommand(opts))
	cmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print client and server versions",
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintf(cmd.OutOrStdout(), "Client: %s (%s)\n", version.Version, version.Commit)
			var v map[string]string
			if err := opts.client().Do(cmd.Context(), "GET", "/version", nil, &v); err != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "Server: unreachable (%v)\n", err)
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Server: %s (%s)\n", v["version"], v["commit"])
			return nil
		},
	})
	return cmd
}

// Execute runs flotilla.
func Execute() {
	// cobra refuses to run when started from Explorer ("This is a command
	// line tool...") on Windows. Double-clicking flotilla is the main way to
	// start it, so turn that check off.
	cobra.MousetrapHelpText = ""
	cmd := NewRootCommand()
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		var ae *client.APIError
		if errors.As(err, &ae) && ae.Code == http.StatusUnauthorized {
			fmt.Fprintln(os.Stderr, "hint: run \"flotilla login\", run this on the computer where flotilla runs, or pass --token")
		}
		if strings.Contains(err.Error(), "certificate") {
			fmt.Fprintln(os.Stderr, "hint: the server's HTTPS certificate could not be verified; run \"flotilla login\" or pass --ca-hash (shown in the dashboard under Settings → Computers)")
		}
		if errors.As(err, &ae) && ae.Code == http.StatusForbidden {
			fmt.Fprintln(os.Stderr, "hint: your role does not allow this; \"flotilla auth whoami\" shows your roles")
		}
		pauseIfDoubleClicked()
		os.Exit(1)
	}
}

// parseTarget accepts "kind/name", "kind name" or (with a default kind) "name".
func parseTarget(args []string, defaultKind string) (api.ResourceInfo, string, error) {
	var res, name string
	switch {
	case len(args) == 1 && strings.Contains(args[0], "/"):
		parts := strings.SplitN(args[0], "/", 2)
		res, name = parts[0], parts[1]
	case len(args) == 2:
		res, name = args[0], args[1]
	case len(args) == 1 && defaultKind != "":
		res, name = defaultKind, args[0]
	default:
		return api.ResourceInfo{}, "", fmt.Errorf("expected RESOURCE/NAME or RESOURCE NAME")
	}
	ri, ok := api.LookupResource(res)
	if !ok {
		return api.ResourceInfo{}, "", fmt.Errorf("unknown resource type %q", res)
	}
	return ri, name, nil
}

func humanAge(t time.Time) string {
	if t.IsZero() {
		return "<unknown>"
	}
	return humanDuration(time.Since(t))
}

func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < 2*time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < 10*time.Minute:
		return fmt.Sprintf("%dm%ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 3*time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}
