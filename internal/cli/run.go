package cli

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Orestmega/flotilla/internal/demoapp"
	"github.com/Orestmega/flotilla/internal/logging"
	"github.com/Orestmega/flotilla/internal/version"
	"github.com/Orestmega/flotilla/pkg/agent"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/server"
)

func newServerCommand() *cobra.Command {
	var (
		cfg      server.Config
		logLevel string
	)
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run only the control plane (for clusters of several computers)",
		Long: `Run only the control plane: API, dashboard, scheduler, controllers and
service proxy. Computers join it with "flotilla agent".`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			log := logging.New(logLevel)
			cfg.Log = log
			demo, err := demoCommand()
			if err != nil {
				return err
			}
			cfg.DemoCommand = demo
			cp, err := server.New(cfg)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			log.Info("flotilla control plane started", append(addresses(cp), "version", version.Version, "data", cfg.DataDir)...)
			if !cp.PasswordConfigured() {
				log.Info("open the dashboard on this computer to create the first account", "url", cp.LocalURL())
			}
			return cp.Run(ctx)
		},
	}
	f := cmd.Flags()
	f.StringVar(&cfg.Listen, "listen", "127.0.0.1:7070", "address of the API server and dashboard (use 0.0.0.0:7070 for other computers)")
	f.StringVar(&cfg.DataDir, "data-dir", server.DefaultDataDir(), "directory for the state database")
	f.StringVar(&cfg.ProxyBind, "proxy-bind", "127.0.0.1", "IP address service ports listen on")
	f.BoolVar(&cfg.DisableProxy, "disable-proxy", false, "do not run the service load balancer")
	f.BoolVar(&cfg.DisableAuth, "insecure-no-auth", false, "disable authentication (only for trusted test setups)")
	f.StringVar(&cfg.TLSCertFile, "tls-cert", "", "HTTPS certificate file to use instead of flotilla's own CA (e.g. from Let's Encrypt)")
	f.StringVar(&cfg.TLSKeyFile, "tls-key", "", "private key of --tls-cert")
	f.BoolVar(&cfg.DisableTLS, "no-tls", false, "serve plain HTTP only (passwords and tokens then cross the network unencrypted)")
	f.DurationVar(&cfg.NodeGracePeriod, "node-grace-period", 15*time.Second, "missed-heartbeat time after which a node becomes NotReady")
	f.DurationVar(&cfg.PodEvictionTimeout, "pod-eviction-timeout", 20*time.Second, "time pods stay on a NotReady node before being rescheduled")
	f.StringVar(&logLevel, "log-level", "info", "log level: debug, info, warn, error")
	_ = f.MarkHidden("insecure-no-auth")
	return cmd
}

// addresses says where the control plane can be reached, and what "flotilla
// login" on another computer asks to compare.
func addresses(cp *server.ControlPlane) []any {
	out := []any{"dashboard", cp.LocalURL()}
	if host, _, _ := net.SplitHostPort(cp.Addr()); !isLocalURL("http://" + net.JoinHostPort(host, "0")) {
		for _, ip := range server.LANAddresses() {
			out = append(out, "network", cp.NetworkURL(ip))
		}
	}
	if fp := cp.CAFingerprint(); fp != "" {
		out = append(out, "ca-hash", fp)
	}
	return out
}

func newAgentCommand() *cobra.Command {
	hostname, _ := os.Hostname()
	var (
		serverURL, token, name, labels, cpu, memory, caHash string
		hostIP, listen, dataDir, portRange, logLevel        string
	)
	cmd := &cobra.Command{
		Use:   "agent",
		Short: "Join this computer to a flotilla cluster as a node",
		Example: `  flotilla agent --server https://192.168.1.10:7070 --token flt_... --ca-hash sha256:...
  flotilla agent --server https://192.168.1.10:7070 --token flt_... --ca-hash sha256:... --labels zone=b --cpu 2`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			log := logging.New(logLevel)
			cfg := agent.Config{Server: serverURL, NodeName: name, ListenAddr: listen, DataDir: dataDir, CAHash: caHash}
			if strings.HasPrefix(serverURL, "https://") && cfg.CAHash == "" && isLocalURL(serverURL) {
				cfg.CAHash = localCAHash()
			}
			err := checkPlainHTTP(cmd, serverURL, "the cluster token")
			if err != nil {
				return fmt.Errorf("%w --ca-hash ... (the dashboard shows the whole command under Settings → Computers)", err)
			}
			if cfg.Labels, err = api.ParseLabels(labels); err != nil {
				return fmt.Errorf("invalid --labels: %w", err)
			}
			if cfg.CPU, err = api.ParseCPU(cpu); err != nil {
				return fmt.Errorf("invalid --cpu: %w", err)
			}
			if cfg.Memory, err = api.ParseMemory(memory); err != nil {
				return fmt.Errorf("invalid --memory: %w", err)
			}
			if cfg.PortRangeStart, cfg.PortRangeEnd, err = parseRange(portRange); err != nil {
				return fmt.Errorf("invalid --port-range: %w", err)
			}
			cfg.HostIP = hostIP
			if cfg.HostIP == "" {
				cfg.HostIP = outboundIP(serverURL)
			}
			tok := tokenOrEnv(token)
			if tok == "" && isLocalURL(serverURL) {
				tok, _ = auth.TokenFile(localDataDir())
			}
			cfg.Token = func() string { return tok }
			if cfg.DataDir == "" {
				cfg.DataDir = agentDataDir(name, log)
			}
			a, err := agent.New(cfg, log)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := a.Run(ctx); err != nil && ctx.Err() == nil {
				return err
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&serverURL, "server", envOr("FLOTILLA_SERVER", "http://127.0.0.1:7070"), "control plane URL")
	f.StringVar(&caHash, "ca-hash", os.Getenv("FLOTILLA_CA_HASH"), "fingerprint of the server's certificate authority (sha256:..., shown in Settings → Computers)")
	f.StringVar(&token, "token", "", "cluster token (env FLOTILLA_TOKEN; shown in the dashboard under Settings)")
	f.StringVar(&name, "name", sanitizeNodeName(hostname), "node name")
	f.StringVar(&labels, "labels", "", "node labels, e.g. zone=a,disk=ssd")
	f.StringVar(&cpu, "cpu", "", "CPU available to apps, e.g. 2 or 1500m (default: all cores)")
	f.StringVar(&memory, "memory", "", "memory available to apps, e.g. 8Gi (default: all memory)")
	f.StringVar(&hostIP, "host-ip", "", "IP address the apps are reachable on (default: detected)")
	f.StringVar(&listen, "listen", "", "address of the agent API (default: <host-ip>:<random port>)")
	f.StringVar(&dataDir, "data-dir", "", "directory for the logs and persistent folders of apps (default: in flotilla's data directory)")
	f.StringVar(&portRange, "port-range", "20000-29999", "range of ports given to apps")
	f.StringVar(&logLevel, "log-level", "info", "log level: debug, info, warn, error")
	// --server and --token are also persistent root flags; the local ones win.
	return cmd
}

func newResetPasswordCommand() *cobra.Command {
	var dataDir, user string
	cmd := &cobra.Command{
		Use:   "reset-password",
		Short: "Forget an account's password so a new one can be chosen",
		Long: `Forget the password of a dashboard account. Then open the dashboard on
this computer to choose a new one. Without --user it resets "admin", or the
only account.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			name, err := auth.ResetPassword(dataDir, user)
			if err != nil {
				return err
			}
			if name == "" {
				fmt.Fprintln(cmd.OutOrStdout(), "Password removed. Open the dashboard on this computer to create an account.")
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Password of %s removed. Open the dashboard on this computer to choose a new one.\n", name)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", server.DefaultDataDir(), "flotilla data directory")
	cmd.Flags().StringVar(&user, "user", "", "account whose password to reset")
	return cmd
}

func newDemoAppCommand() *cobra.Command {
	return &cobra.Command{
		Use:                "demo-app",
		Short:              "Run the built-in demo web app (used by the dashboard's demo)",
		DisableFlagParsing: true,
		RunE: func(_ *cobra.Command, args []string) error {
			return demoapp.Run(args)
		},
	}
}

func parseRange(s string) (int, int, error) {
	parts := strings.SplitN(s, "-", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("expected START-END, got %q", s)
	}
	lo, err1 := strconv.Atoi(parts[0])
	hi, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || lo < 1 || hi > 65535 || lo > hi {
		return 0, 0, fmt.Errorf("invalid port range %q", s)
	}
	return lo, hi, nil
}

// outboundIP returns the local IP used to reach the server: that is the
// address the server (and its proxy) can use to reach our apps.
func outboundIP(serverURL string) string {
	u, err := url.Parse(serverURL)
	if err != nil || isLocalURL(serverURL) {
		return "127.0.0.1"
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	conn, err := net.Dial("udp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
