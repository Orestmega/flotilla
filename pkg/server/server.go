// Package server assembles the flotilla control plane: state store, auth,
// API server, scheduler, controllers, service proxy and web UI.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/apiserver"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/proxy"
	"github.com/Orestmega/flotilla/pkg/scheduler"
	"github.com/Orestmega/flotilla/pkg/store"
	"github.com/Orestmega/flotilla/pkg/ui"
)

// Config configures the control plane.
type Config struct {
	Listen             string // e.g. 127.0.0.1:7070
	DataDir            string
	ProxyBind          string // IP the service ports listen on
	DisableProxy       bool
	DisableAuth        bool // only for tests and trusted setups
	NodeGracePeriod    time.Duration
	PodEvictionTimeout time.Duration
	DemoCommand        []string
	Log                *slog.Logger
}

// ControlPlane is a configured, listening control plane.
type ControlPlane struct {
	cfg   Config
	store *store.BoltStore
	auth  *auth.Store
	rec   *events.Recorder
	ln    net.Listener
	log   *slog.Logger
}

// ErrAddressInUse is returned when the listen address is taken.
var ErrAddressInUse = errors.New("address already in use")

// New opens the state and binds the listen address.
func New(cfg Config) (*ControlPlane, error) {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.NodeGracePeriod == 0 {
		cfg.NodeGracePeriod = 15 * time.Second
	}
	if cfg.PodEvictionTimeout == 0 {
		cfg.PodEvictionTimeout = 20 * time.Second
	}
	if cfg.ProxyBind == "" {
		cfg.ProxyBind = "127.0.0.1"
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w (%v)", cfg.Listen, ErrAddressInUse, err)
	}
	st, err := store.OpenBolt(filepath.Join(cfg.DataDir, "state.db"))
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	as, err := auth.Open(cfg.DataDir)
	if err != nil {
		_ = ln.Close()
		_ = st.Close()
		return nil, err
	}
	return &ControlPlane{cfg: cfg, store: st, auth: as, rec: events.NewRecorder(2000), ln: ln, log: cfg.Log}, nil
}

// Addr returns the actual listen address.
func (cp *ControlPlane) Addr() string { return cp.ln.Addr().String() }

// LocalURL returns a URL that reaches the API from this machine.
func (cp *ControlPlane) LocalURL() string {
	_, port, _ := net.SplitHostPort(cp.Addr())
	return "http://127.0.0.1:" + port
}

// Token returns the cluster token (used by local agents and the CLI).
func (cp *ControlPlane) Token() string {
	if cp.cfg.DisableAuth {
		return ""
	}
	return cp.auth.Token()
}

// PasswordConfigured reports whether the web UI password has been set.
func (cp *ControlPlane) PasswordConfigured() bool { return cp.auth.Configured() }

// Handler builds the HTTP handler (exposed for tests).
func (cp *ControlPlane) Handler() http.Handler {
	api := apiserver.New(cp.store, cp.rec, cp.log.With("component", "apiserver"), apiserver.Options{
		UI:          ui.Handler(),
		AgentToken:  cp.Token,
		DemoCommand: cp.cfg.DemoCommand,
		Info:        cp.info,
	})
	if cp.cfg.DisableAuth {
		return api
	}
	h := auth.NewHTTP(cp.auth)
	mux := http.NewServeMux()
	mux.Handle("/api/auth/", h.Handler())
	mux.Handle("/", h.Middleware(api))
	return securityHeaders(mux)
}

func (cp *ControlPlane) info() map[string]any {
	host, port, _ := net.SplitHostPort(cp.Addr())
	ip := net.ParseIP(host)
	remote := ip == nil || !ip.IsLoopback()
	var urls []string
	if remote {
		for _, a := range LANAddresses() {
			urls = append(urls, "http://"+net.JoinHostPort(a, port))
		}
	}
	return map[string]any{
		"listen":       cp.Addr(),
		"remoteAccess": remote,
		"serverURLs":   urls,
		"dataDir":      cp.cfg.DataDir,
		"proxyBind":    cp.cfg.ProxyBind,
	}
}

// Run serves the API and runs all control loops until ctx is cancelled.
func (cp *ControlPlane) Run(ctx context.Context) error {
	defer cp.store.Close()
	httpSrv := &http.Server{Handler: cp.Handler(), ReadHeaderTimeout: 10 * time.Second}

	var wg sync.WaitGroup
	start := func(fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(ctx)
		}()
	}
	opts := controller.Options{NodeGracePeriod: cp.cfg.NodeGracePeriod, PodEvictionTimeout: cp.cfg.PodEvictionTimeout}
	start(func(ctx context.Context) { controller.RunAll(ctx, cp.store, cp.rec, cp.log, opts) })
	start((&scheduler.Scheduler{Store: cp.store, Recorder: cp.rec, Log: cp.log.With("component", "scheduler")}).Run)
	if !cp.cfg.DisableProxy {
		start((&proxy.Proxy{Store: cp.store, Recorder: cp.rec, Log: cp.log.With("component", "proxy"), BindAddress: cp.cfg.ProxyBind}).Run)
	}

	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.Serve(cp.ln) }()

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = err
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go func() { <-shutdownCtx.Done(); _ = httpSrv.Close() }() // long-lived watch streams
	_ = httpSrv.Shutdown(shutdownCtx)
	wg.Wait()
	return runErr
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// LANAddresses returns the non-loopback IPv4 addresses of this machine.
func LANAddresses() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLinkLocalUnicast() {
				out = append(out, ipn.IP.String())
			}
		}
	}
	return out
}

// DefaultDataDir returns the per-user data directory, e.g.
// %AppData%\flotilla on Windows or ~/.config/flotilla on Linux.
func DefaultDataDir() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "flotilla")
	}
	return "flotilla-data"
}
