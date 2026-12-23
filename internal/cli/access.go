package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Orestmega/flotilla/internal/text"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/pki"
)

// ---------------------------------------------------------------- saved logins

// cliConfig is the CLI's equivalent of a kubeconfig: one saved login per
// server, written by "flotilla login".
type cliConfig struct {
	Servers map[string]savedLogin `json:"servers"`
}

type savedLogin struct {
	Username string `json:"username"`
	Token    string `json:"token"`
	CAHash   string `json:"caHash,omitempty"` // pinned certificate authority of an https server
}

func cliConfigPath() string {
	if p := os.Getenv("FLOTILLA_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flotilla", "cli.json")
}

func loadCLIConfig() cliConfig {
	cfg := cliConfig{Servers: map[string]savedLogin{}}
	if b, err := os.ReadFile(cliConfigPath()); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if cfg.Servers == nil {
		cfg.Servers = map[string]savedLogin{}
	}
	return cfg
}

func (c cliConfig) save() error {
	p := cliConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

// serverKey normalises a server URL so "http://host:7070/" and
// "http://host:7070" share a login.
func serverKey(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// ---------------------------------------------------------------- prompts

var stdin = bufio.NewReader(os.Stdin)

func prompt(w io.Writer, label string) (string, error) {
	fmt.Fprint(w, label)
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func promptPassword(w io.Writer, label string) (string, error) {
	fmt.Fprint(w, label)
	pw, err := withoutEcho(func() (string, error) {
		line, err := stdin.ReadString('\n')
		if err != nil && line == "" {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	})
	fmt.Fprintln(w)
	return pw, err
}

// newPassword asks for a password twice (or takes it from a flag).
func newPassword(w io.Writer, flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	pw, err := promptPassword(w, "Password: ")
	if err != nil {
		return "", err
	}
	again, err := promptPassword(w, "Repeat password: ")
	if err != nil {
		return "", err
	}
	if pw != again {
		return "", errors.New("the passwords do not match")
	}
	return pw, nil
}

// ---------------------------------------------------------------- login / logout

func newLoginCommand(opts *rootOptions) *cobra.Command {
	var username, password string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in to a flotilla server with your account",
		Long: `Sign in with your dashboard account. The CLI gets a personal token that
is saved on this computer, so later commands run with your role.`,
		Example: `  flotilla login
  flotilla login --server https://192.168.1.10:7070 --username olena`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			err := checkPlainHTTP(cmd, opts.server, "your password")
			if err != nil {
				return err
			}
			if username == "" {
				if username, err = prompt(out, "User name: "); err != nil {
					return err
				}
			}
			if password == "" {
				if password, err = promptPassword(out, "Password: "); err != nil {
					return err
				}
			}
			if err := trustServer(cmd, opts); err != nil {
				return err
			}
			host, _ := os.Hostname()
			var resp struct {
				Token    string `json:"token"`
				Username string `json:"username"`
			}
			body := map[string]string{"username": username, "password": password, "label": "CLI on " + host}
			if err := opts.anonymousClient().Do(cmd.Context(), "POST", "/api/auth/tokens", body, &resp); err != nil {
				return err
			}
			cfg := loadCLIConfig()
			cfg.Servers[serverKey(opts.server)] = savedLogin{Username: resp.Username, Token: resp.Token, CAHash: opts.caHash()}
			if err := cfg.save(); err != nil {
				return err
			}
			fmt.Fprintf(out, "Signed in to %s as %s.\n", opts.server, resp.Username)
			return nil
		},
	}
	cmd.Flags().StringVarP(&username, "username", "u", "", "your user name")
	cmd.Flags().StringVar(&password, "password", "", "your password (asked for when not given)")
	return cmd
}

// trustServer asks, the first time, whether to trust an https server that
// uses its own certificate authority (like SSH asks about a new host key).
func trustServer(cmd *cobra.Command, opts *rootOptions) error {
	if !strings.HasPrefix(strings.ToLower(opts.server), "https://") || opts.caHash() != "" {
		return nil
	}
	ca, err := pki.FetchCA(cmd.Context(), opts.server)
	if err != nil {
		return nil // no own CA: the server must have a publicly trusted certificate
	}
	out := cmd.OutOrStdout()
	fp := pki.Fingerprint(ca.Raw)
	fmt.Fprintf(out, "The server's certificate authority is %q.\nFingerprint: %s\n", ca.Subject.CommonName, fp)
	fmt.Fprintln(out, "Compare it with Settings → Computers in the dashboard (or the flotilla window on the server).")
	answer, err := prompt(out, "Trust this server? [y/N]: ")
	if err != nil {
		return err
	}
	if a := strings.ToLower(answer); a != "y" && a != "yes" && a != "т" && a != "так" {
		return errors.New("not trusted; nothing was sent to the server")
	}
	opts.ca = fp
	return nil
}

func newLogoutCommand(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Sign out and forget the saved token",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := loadCLIConfig()
			key := serverKey(opts.server)
			login, ok := cfg.Servers[key]
			if !ok {
				fmt.Fprintln(cmd.OutOrStdout(), "You are not signed in to", opts.server)
				return nil
			}
			// Revoke the token on the server; forget it locally either way.
			_ = opts.clientWithToken(login.Token).Do(cmd.Context(), "DELETE", "/api/auth/tokens/current", nil, nil)
			delete(cfg.Servers, key)
			if err := cfg.save(); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Signed out of %s.\n", opts.server)
			return nil
		},
	}
}

// ---------------------------------------------------------------- auth whoami / can-i

type whoami struct {
	Kind      string       `json:"kind"`
	Name      string       `json:"name"`
	Superuser bool         `json:"superuser"`
	Grants    []auth.Grant `json:"grants"`
}

func newAuthCommand(opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Check who you are and what you may do",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "whoami",
		Short: "Show your identity and roles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var me whoami
			if err := opts.client().Do(cmd.Context(), "GET", "/api/auth/whoami", nil, &me); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s %s\n", me.Kind, me.Name)
			if me.Superuser {
				fmt.Fprintln(out, "Full access (cluster token).")
				return nil
			}
			if len(me.Grants) == 0 {
				fmt.Fprintln(out, "No roles yet: ask an admin to give you one.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
			fmt.Fprintln(tw, "ROLE\tWHERE\tBINDING")
			for _, g := range me.Grants {
				where := "whole cluster"
				if g.Project != "" {
					where = "project " + g.Project
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\n", g.Role, where, g.Binding)
			}
			return tw.Flush()
		},
	})
	var project string
	canI := &cobra.Command{
		Use:     "can-i VERB RESOURCE",
		Short:   "Check whether you may do something",
		Example: "  flotilla auth can-i delete deployments\n  flotilla auth can-i create secrets --project shop",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			q := url.Values{"verb": {args[0]}, "resource": {args[1]}, "project": {project}}
			var resp struct {
				Allowed bool `json:"allowed"`
			}
			if err := opts.client().Do(cmd.Context(), "GET", "/api/auth/can-i?"+q.Encode(), nil, &resp); err != nil {
				return err
			}
			if resp.Allowed {
				fmt.Fprintln(cmd.OutOrStdout(), "yes")
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), "no")
			}
			return nil
		},
	}
	canI.Flags().StringVarP(&project, "project", "p", "", "ask about objects of this project")
	cmd.AddCommand(canI)
	return cmd
}

// ---------------------------------------------------------------- create user / serviceaccount / invite

func newCreateCommand(opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create accounts, service accounts and invite links",
	}
	var role, project, password, description string
	var hours int
	roleFlags := func(c *cobra.Command, def string) {
		c.Flags().StringVarP(&role, "role", "r", def, "role to give: view, edit, admin, cluster-admin or your own")
		c.Flags().StringVarP(&project, "project", "p", "", "limit the role to one project (default: whole cluster)")
	}

	user := &cobra.Command{
		Use:     "user NAME",
		Short:   "Create a dashboard account",
		Example: "  flotilla create user olena --role edit --project shop",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pw, err := newPassword(cmd.OutOrStdout(), password)
			if err != nil {
				return err
			}
			body := map[string]string{"username": args[0], "password": pw, "role": role, "project": project}
			if err := opts.client().Do(cmd.Context(), "POST", "/api/auth/users", body, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "user/%s created with role %s %s\n", args[0], role, scope(project))
			return nil
		},
	}
	roleFlags(user, "view")
	user.Flags().StringVar(&password, "password", "", "the password (asked for when not given)")

	sa := &cobra.Command{
		Use:     "serviceaccount NAME",
		Aliases: []string{"sa"},
		Short:   "Create a service account and print its API token",
		Example: "  flotilla create serviceaccount ci --role edit\n  FLOTILLA_TOKEN=flu_... flotilla apply -f app.yaml",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var resp struct {
				Token string `json:"token"`
			}
			body := map[string]string{"name": args[0], "description": description, "role": role, "project": project}
			if err := opts.client().Do(cmd.Context(), "POST", "/api/auth/serviceaccounts", body, &resp); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "serviceaccount/%s created with role %s %s\n\n", args[0], role, scope(project))
			fmt.Fprintf(out, "Token (shown only once, keep it secret):\n  %s\n\nUse it with --token or FLOTILLA_TOKEN.\n", resp.Token)
			return nil
		},
	}
	roleFlags(sa, "edit")
	sa.Flags().StringVar(&description, "description", "", "what the account is for")

	invite := &cobra.Command{
		Use:     "invite",
		Short:   "Create a one-time sign-up link",
		Example: "  flotilla create invite --role view\n  flotilla create invite --role edit --project shop --hours 24",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var resp struct {
				Token string `json:"token"`
			}
			body := map[string]any{"role": role, "project": project, "hours": hours}
			if err := opts.client().Do(cmd.Context(), "POST", "/api/auth/invites", body, &resp); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Send this link (works once, for %d hours) to give role %s %s:\n  %s/#/join/%s\n",
				hours, role, scope(project), strings.TrimRight(opts.server, "/"), resp.Token)
			return nil
		},
	}
	roleFlags(invite, "view")
	invite.Flags().IntVar(&hours, "hours", 168, "how long the link works")

	cmd.AddCommand(user, sa, invite)
	return cmd
}

func scope(project string) string {
	if project == "" {
		return "in the whole cluster"
	}
	return "in project " + project
}

// ---------------------------------------------------------------- audit

func newAuditCommand(opts *rootOptions) *cobra.Command {
	var user, resource string
	var limit int
	cmd := &cobra.Command{
		Use:     "audit [NAME]",
		Short:   "Show who changed what (the audit log)",
		Example: "  flotilla audit\n  flotilla audit --user olena\n  flotilla audit web --resource deployments",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			q := url.Values{"limit": {fmt.Sprint(limit)}}
			if user != "" {
				q.Set("user", user)
			}
			if resource != "" {
				q.Set("resource", resource)
			}
			if len(args) == 1 {
				q.Set("name", args[0])
			}
			var resp struct {
				Items []struct {
					Time                                          string
					User, Action, Resource, Name, Project, Detail string
					Code                                          int
					Allowed                                       bool
				}
			}
			if err := opts.client().Do(cmd.Context(), "GET", "/api/v1/audit?"+q.Encode(), nil, &resp); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
			fmt.Fprintln(tw, "TIME\tUSER\tACTION\tOBJECT\tDETAIL\tRESULT")
			for _, e := range resp.Items {
				obj := e.Resource
				if e.Name != "" {
					obj += "/" + e.Name
				}
				if e.Project != "" {
					obj += " (" + e.Project + ")"
				}
				result := "ok"
				switch {
				case !e.Allowed:
					result = "forbidden"
				case e.Code >= 400: // a wrong password
					result = "failed"
				}
				ts := e.Time
				if len(ts) >= 19 {
					ts = strings.Replace(ts[:19], "T", " ", 1)
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", ts, e.User, e.Action, obj, text.Shorten(e.Detail, 50), result)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "only this user or service account")
	cmd.Flags().StringVar(&resource, "resource", "", "only this kind of object, e.g. deployments")
	cmd.Flags().IntVar(&limit, "limit", 50, "how many entries")
	return cmd
}
