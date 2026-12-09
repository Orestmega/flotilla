package cli

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Orestmega/flotilla/internal/logging"
	"github.com/Orestmega/flotilla/internal/sysinfo"
	"github.com/Orestmega/flotilla/internal/version"
	"github.com/Orestmega/flotilla/pkg/agent"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/server"
)

type upOptions struct {
	listen    string
	remote    bool
	dataDir   string
	noBrowser bool
	noNode    bool
	nodeName  string
	cpu       string
	memory    string
	logLevel  string
	tlsCert   string
	tlsKey    string
	noTLS     bool
}

func defaultUpOptions() *upOptions {
	return &upOptions{listen: "127.0.0.1:7070", dataDir: server.DefaultDataDir(), logLevel: "warn"}
}

func newUpCommand() *cobra.Command {
	o := defaultUpOptions()
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Start flotilla on this computer and open the dashboard (default)",
		Long: `Start the control plane and a node on this computer, then open the
dashboard in the browser. This is what happens when you run flotilla
without arguments or double-click it.`,
		Example: `  flotilla up
  flotilla up --remote          # let other computers join and reach the dashboard
  flotilla up --no-browser`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runUp(cmd, o) },
	}
	f := cmd.Flags()
	f.StringVar(&o.listen, "listen", o.listen, "address of the dashboard and API")
	f.BoolVar(&o.remote, "remote", false, "listen on all network interfaces so other computers can connect (over HTTPS)")
	f.StringVar(&o.tlsCert, "tls-cert", "", "HTTPS certificate file to use instead of flotilla's own CA")
	f.StringVar(&o.tlsKey, "tls-key", "", "private key of --tls-cert")
	f.BoolVar(&o.noTLS, "no-tls", false, "serve plain HTTP only (not recommended with --remote)")
	f.StringVar(&o.dataDir, "data-dir", o.dataDir, "where flotilla keeps its data")
	f.BoolVar(&o.noBrowser, "no-browser", false, "do not open the browser")
	f.BoolVar(&o.noNode, "no-local-node", false, "only run the control plane, do not run apps on this computer")
	f.StringVar(&o.nodeName, "node-name", "", "name of this computer in flotilla (default: host name)")
	f.StringVar(&o.cpu, "cpu", "", "CPU available to apps, e.g. 4 or 1500m (default: all cores)")
	f.StringVar(&o.memory, "memory", "", "memory available to apps, e.g. 8Gi (default: all memory)")
	f.StringVar(&o.logLevel, "log-level", o.logLevel, "log level: debug, info, warn, error")
	return cmd
}

func runUp(cmd *cobra.Command, o *upOptions) error {
	log := logging.New(o.logLevel)
	out := cmd.OutOrStdout()

	listen, proxyBind := o.listen, "127.0.0.1"
	if o.remote {
		_, port, err := net.SplitHostPort(listen)
		if err != nil {
			return err
		}
		listen, proxyBind = net.JoinHostPort("0.0.0.0", port), "0.0.0.0"
	}
	demo, err := demoCommand()
	if err != nil {
		return err
	}

	cp, err := server.New(server.Config{
		Listen: listen, DataDir: o.dataDir, ProxyBind: proxyBind, DemoCommand: demo, Log: log,
		TLSCertFile: o.tlsCert, TLSKeyFile: o.tlsKey, DisableTLS: o.noTLS,
	})
	if errors.Is(err, server.ErrAddressInUse) {
		// Most likely flotilla is already running: just show it.
		local := localURL(listen)
		if isFlotilla(local) {
			fmt.Fprintf(out, "flotilla is already running: %s\n", local)
			if !o.noBrowser {
				openBrowser(local)
			}
			return nil
		}
		return fmt.Errorf("%w\nanother program is using %s; start flotilla with --listen 127.0.0.1:<other port>", err, listen)
	}
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := cp.Run(ctx); err != nil {
			errCh <- fmt.Errorf("control plane: %w", err)
		}
	}()

	if !o.noNode {
		cfg, err := localNodeConfig(o, cp)
		if err != nil {
			stop()
			wg.Wait()
			return err
		}
		a, err := agent.New(cfg, log.With("component", "agent"))
		if err != nil {
			stop()
			wg.Wait()
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := a.Run(ctx); err != nil && ctx.Err() == nil {
				errCh <- fmt.Errorf("local node: %w", err)
			}
		}()
	}

	dashboard := localURL(cp.Addr())
	printBanner(out, dashboard, o, cp)
	if !o.noBrowser {
		openBrowser(dashboard)
	}

	select {
	case <-ctx.Done():
	case err := <-errCh:
		stop()
		wg.Wait()
		return err
	}
	fmt.Fprintln(out, "\nStopping flotilla and the apps it started...")
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		fmt.Fprintln(out, "Stopped. Your apps will start again next time you run flotilla.")
	case <-time.After(20 * time.Second):
		fmt.Fprintln(out, "Timed out while stopping.")
	}
	return nil
}

func localNodeConfig(o *upOptions, cp *server.ControlPlane) (agent.Config, error) {
	name := o.nodeName
	if name == "" {
		h, _ := os.Hostname()
		name = sanitizeNodeName(h)
	}
	cpu := api.CPU(runtime.NumCPU() * 1000)
	if o.cpu != "" {
		v, err := api.ParseCPU(o.cpu)
		if err != nil {
			return agent.Config{}, err
		}
		cpu = v
	}
	mem := api.Memory(sysinfo.TotalMemory())
	if o.memory != "" {
		v, err := api.ParseMemory(o.memory)
		if err != nil {
			return agent.Config{}, err
		}
		mem = v
	}
	if mem == 0 {
		mem = 4 << 30
	}
	hostIP := "127.0.0.1"
	if o.remote {
		if ips := server.LANAddresses(); len(ips) > 0 {
			hostIP = ips[0]
		}
	}
	return agent.Config{
		Server:   cp.LocalURL(),
		NodeName: name,
		CPU:      cpu,
		Memory:   mem,
		HostIP:   hostIP,
		DataDir:  filepath.Join(o.dataDir, "node"),
		Token:    cp.Token,
	}, nil
}

// sanitizeNodeName turns a host name into a valid object name.
func sanitizeNodeName(h string) string {
	h = strings.ToLower(h)
	var b strings.Builder
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-.")
	if name == "" {
		return "local"
	}
	return name
}

func printBanner(out io.Writer, dashboard string, o *upOptions, cp *server.ControlPlane) {
	fmt.Fprintf(out, "\n  ⛵ flotilla %s is running\n\n", version.Version)
	fmt.Fprintf(out, "  Dashboard:   %s\n", dashboard)
	if !cp.PasswordConfigured() {
		fmt.Fprintln(out, "               (first visit: create your account in the browser)")
	}
	if o.remote {
		for _, ip := range server.LANAddresses() {
			fmt.Fprintf(out, "  On network:  %s\n", cp.NetworkURL(ip))
		}
		if fp := cp.CAFingerprint(); fp != "" {
			fmt.Fprintf(out, "  Certificate: %s\n", fp)
			fmt.Fprintln(out, "               (browsers warn once: flotilla made this certificate itself)")
		} else if !cp.TLSEnabled() {
			fmt.Fprintln(out, "  WARNING:     HTTPS is off; passwords cross the network unencrypted")
		}
	}
	fmt.Fprintf(out, "  Data folder: %s\n\n", o.dataDir)
	fmt.Fprintln(out, "  Keep this window open while you use flotilla.")
	fmt.Fprintln(out, "  Press Ctrl+C or close the window to stop it.")
	fmt.Fprintln(out)
}

// demoCommand is the command that runs the built-in demo app.
func demoCommand() ([]string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return []string{exe, "demo-app"}, nil
}

func localURL(listen string) string {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "http://127.0.0.1:7070"
	}
	return "http://127.0.0.1:" + port
}

func isFlotilla(base string) bool {
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(base + "/version")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return resp.StatusCode == http.StatusOK && strings.Contains(string(b), "version")
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
