// Package server assembles the flotilla control plane: state store, auth,
// API server, scheduler, controllers, service proxy and web UI.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/apiserver"
	"github.com/Orestmega/flotilla/pkg/audit"
	"github.com/Orestmega/flotilla/pkg/auth"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/ingress"
	"github.com/Orestmega/flotilla/pkg/metrics"
	"github.com/Orestmega/flotilla/pkg/notify"
	"github.com/Orestmega/flotilla/pkg/pki"
	"github.com/Orestmega/flotilla/pkg/proxy"
	"github.com/Orestmega/flotilla/pkg/rbac"
	"github.com/Orestmega/flotilla/pkg/scheduler"
	"github.com/Orestmega/flotilla/pkg/secretbox"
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
	// IngressAddr is the HTTP gateway address. Empty = <proxy bind>:80,
	// falling back to :8000 if port 80 is taken; "off" disables it.
	IngressAddr string
	// TLSCertFile and TLSKeyFile use your own certificate instead of
	// flotilla's CA. DisableTLS serves plain HTTP only (not recommended
	// with remote access).
	TLSCertFile string
	TLSKeyFile  string
	DisableTLS  bool
}

// ControlPlane is a configured, listening control plane.
type ControlPlane struct {
	cfg       Config
	store     *store.BoltStore
	auth      *auth.Store
	authz     *rbac.Authorizer
	audit     *audit.Log
	rec       *events.Recorder
	ln        net.Listener
	https     *httpsSetup // nil = plain HTTP only
	ingressLn net.Listener
	log       *slog.Logger
	secrets   *secretbox.Box
	metrics   *metrics.Store
	git       *controller.GitController
	notifier  *notify.Notifier
	gateway   *ingress.Gateway

	certInterval time.Duration // see certCheckInterval
}

// ErrAddressInUse is returned when the listen address is taken.
var ErrAddressInUse = errors.New("address already in use")

// New opens the state and binds the listen address.
func New(cfg Config) (_ *ControlPlane, err error) {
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

	// Whatever is open is closed again if a later step fails.
	var opened []io.Closer
	defer func() {
		if err != nil {
			for _, c := range opened {
				_ = c.Close()
			}
		}
	}()

	// The address and the database lock come first. Once we hold them, no
	// other flotilla uses this data directory, so it is safe to create keys
	// and certificates in it (people do double-click the program twice).
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w (%v)", cfg.Listen, ErrAddressInUse, err)
	}
	opened = append(opened, ln)
	st, err := store.OpenBolt(filepath.Join(cfg.DataDir, "state.db"))
	if err != nil {
		return nil, err
	}
	opened = append(opened, st)
	https, err := setupTLS(cfg)
	if err != nil {
		return nil, err
	}
	as, err := auth.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	box, err := secretbox.LoadOrCreate(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	authz := &rbac.Authorizer{Store: st}
	if err := rbac.EnsureBuiltins(st); err != nil {
		return nil, fmt.Errorf("create built-in roles: %w", err)
	}
	if as.Migrated() {
		// The single password of an older version became the "admin"
		// account: it keeps full control.
		if err := authz.Bind(auth.Identity{Kind: auth.KindUser, Name: auth.LegacyAdmin}, api.RoleClusterAdmin, ""); err != nil {
			return nil, err
		}
	}
	al, err := audit.Open(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("open audit log: %w", err)
	}

	if https != nil {
		ln = pki.NewSniffListener(ln, https.config) // HTTPS and (local-only) HTTP on one port
	}
	cp := &ControlPlane{cfg: cfg, store: st, auth: as, authz: authz, audit: al, rec: events.Open(cfg.DataDir, 2000, cfg.Log),
		ln: ln, https: https, certInterval: certCheckInterval, log: cfg.Log, secrets: box, metrics: metrics.NewStore()}
	cp.git = &controller.GitController{Store: st, Recorder: cp.rec, Log: cfg.Log.With("controller", "git")}
	cp.notifier = &notify.Notifier{Store: st, Secrets: box, Log: cfg.Log.With("component", "notify")}
	cp.rec.OnEvent(cp.notifier.Handle)
	cp.gateway = ingress.New(st, cfg.Log.With("component", "ingress"))
	cp.ingressLn = cp.listenIngress()
	return cp, nil
}

// listenIngress binds the HTTP gateway port, trying :80 then :8000.
func (cp *ControlPlane) listenIngress() net.Listener {
	addr := cp.cfg.IngressAddr
	if addr == "off" {
		return nil
	}
	candidates := []string{addr}
	if addr == "" {
		candidates = []string{net.JoinHostPort(cp.cfg.ProxyBind, "80"), net.JoinHostPort(cp.cfg.ProxyBind, "8000")}
	}
	for _, a := range candidates {
		if ln, err := net.Listen("tcp", a); err == nil {
			return ln
		}
	}
	cp.log.Warn("ingress gateway disabled: no free port", "tried", candidates)
	return nil
}

// IngressAddr returns the gateway address (empty if disabled).
func (cp *ControlPlane) IngressAddr() string {
	if cp.ingressLn == nil {
		return ""
	}
	return cp.ingressLn.Addr().String()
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

// PasswordConfigured reports whether a dashboard account exists.
func (cp *ControlPlane) PasswordConfigured() bool { return cp.auth.Configured() }

// Handler builds the HTTP handler (exposed for tests).
func (cp *ControlPlane) Handler() http.Handler {
	h := auth.NewHTTP(cp.auth, cp.authz)
	stillValid := h.StillValid
	if cp.cfg.DisableAuth {
		stillValid = nil
	}
	api := apiserver.New(cp.store, cp.rec, cp.log.With("component", "apiserver"), apiserver.Options{
		UI:          ui.Handler(),
		AgentToken:  cp.Token,
		DemoCommand: cp.cfg.DemoCommand,
		Info:        cp.info,
		Secrets:     cp.secrets,
		Metrics:     cp.metrics,
		GitPull:     func(ctx context.Context, name string) (string, error) { return cp.git.Pull(ctx, name, "manual") },
		NotifyTest:  cp.notifier.Test,
		Access:      cp.access,
		StillValid:  stillValid,
		KeepAdmin: func(kind, name string, next api.Object, change func() error) error {
			return h.KeepAdmin(func() []string { return cp.authz.ClusterAdminsAfter(kind, name, next) }, change)
		},
		Audit: cp.audit,
	})
	if cp.cfg.DisableAuth {
		// The dashboard asks whether a login is needed: it is not.
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/auth/status", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"configured":true,"authenticated":true,"setupAllowed":false,"minPasswordLength":8}`)
		})
		mux.HandleFunc("GET /api/auth/whoami", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"kind":"System","name":"anonymous","superuser":true,"insecure":true,"grants":[]}`)
		})
		mux.HandleFunc("GET /ca.crt", cp.serveCA)
		mux.Handle("/", api)
		return securityHeaders(cp.requireTLSFromNetwork(refuseWebsites(cp.auditRequests(mux))))
	}
	mux := http.NewServeMux()
	mux.Handle("/api/auth/", h.Handler())
	mux.HandleFunc("GET /ca.crt", cp.serveCA)
	mux.Handle("/", h.Middleware(api))
	return securityHeaders(cp.requireTLSFromNetwork(refuseWebsites(cp.auditRequests(mux))))
}

// refuseWebsites rejects changes that another website, open in a browser on
// this computer or in this network, tries to make. A session cookie is
// protected anyway (see auth.RequestHeader), but some requests need no
// session: creating the first account, and all of them with
// --insecure-no-auth.
func refuseWebsites(next http.Handler) http.Handler {
	guard := http.NewCrossOriginProtection()
	guard.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"kind":"Status","code":403,"reason":"Forbidden","message":"requests from other websites are not accepted"}`)
	}))
	return guard.Handler(next)
}

// access returns the RBAC checker for the caller of a request.
func (cp *ControlPlane) access(r *http.Request) apiserver.Checker {
	if cp.cfg.DisableAuth {
		return cp.authz.For(auth.System)
	}
	id, _ := auth.IdentityFrom(r.Context())
	return cp.authz.For(id)
}

func (cp *ControlPlane) info() map[string]any {
	host, _, _ := net.SplitHostPort(cp.Addr())
	ip := net.ParseIP(host)
	remote := ip == nil || !ip.IsLoopback()
	var urls []string
	if remote {
		for _, a := range LANAddresses() {
			urls = append(urls, cp.NetworkURL(a))
		}
	}
	return map[string]any{
		"listen":       cp.Addr(),
		"remoteAccess": remote,
		"serverURLs":   urls,
		"tls":          map[string]any{"enabled": cp.TLSEnabled(), "caHash": cp.CAFingerprint(), "custom": cp.TLSEnabled() && cp.CAFingerprint() == ""},
		"dataDir":      cp.cfg.DataDir,
		"proxyBind":    cp.cfg.ProxyBind,
		"ingress":      cp.IngressAddr(),
	}
}

// Run serves the API and runs all control loops until ctx is cancelled or
// the API cannot go on.
func (cp *ControlPlane) Run(ctx context.Context) error {
	defer cp.store.Close()
	defer cp.audit.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	httpSrv := &http.Server{
		Handler:           cp.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Only connections without a request in progress are idle, so open
		// event and log streams are not cut off.
		IdleTimeout: 2 * time.Minute,
		// Those streams end when flotilla stops. Without this it would wait
		// for every open dashboard to hang up.
		BaseContext: func(net.Listener) context.Context { return ctx },
		ErrorLog:    log.New(httpErrors{cp.log}, "", 0),
	}

	var wg sync.WaitGroup
	start := func(fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(ctx)
		}()
	}
	opts := controller.Options{NodeGracePeriod: cp.cfg.NodeGracePeriod, PodEvictionTimeout: cp.cfg.PodEvictionTimeout, Metrics: cp.metrics, Git: cp.git}
	start(cp.rec.Run)
	start(func(ctx context.Context) { controller.RunAll(ctx, cp.store, cp.rec, cp.log, opts) })
	start((&scheduler.Scheduler{Store: cp.store, Recorder: cp.rec, Log: cp.log.With("component", "scheduler")}).Run)
	if !cp.cfg.DisableProxy {
		start((&proxy.Proxy{Store: cp.store, Recorder: cp.rec, Log: cp.log.With("component", "proxy"), BindAddress: cp.cfg.ProxyBind}).Run)
	}
	if cp.https != nil {
		start(cp.keepCertificateFresh)
	}
	if cp.ingressLn != nil {
		ln := cp.ingressLn
		start(func(ctx context.Context) { cp.gateway.Serve(ctx, ln) })
	}

	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.Serve(cp.ln) }()

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errCh:
		cancel() // nobody can reach us any more: stop everything else too
	}
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelShutdown()
	if httpSrv.Shutdown(shutdownCtx) != nil {
		_ = httpSrv.Close() // somebody is still in the middle of a request
	}
	wg.Wait()
	cp.rec.Save() // what was recorded while everything stopped
	return runErr
}

// httpErrors passes the messages of net/http on to our log. Failed TLS
// handshakes are everyday noise (a browser that does not trust the
// certificate yet, a port scanner); anything else deserves attention.
type httpErrors struct{ log *slog.Logger }

func (h httpErrors) Write(p []byte) (int, error) {
	msg, level := strings.TrimSpace(string(p)), slog.LevelWarn
	if strings.Contains(msg, "TLS handshake error") {
		level = slog.LevelDebug
	}
	h.log.Log(context.Background(), level, msg)
	return len(p), nil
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
