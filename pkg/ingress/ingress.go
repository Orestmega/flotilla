// Package ingress is the HTTP gateway: it routes requests to services by
// host name and path prefix, like a Kubernetes ingress controller.
package ingress

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/store"
)

// Route is one compiled routing rule.
type Route struct {
	Ingress   string
	Host      string // "" = any, "*.example.com" = wildcard
	Path      string
	Service   string
	Strip     bool
	Endpoints []string // host:port of ready instances
}

type table struct {
	routes []*Route
	next   []atomic.Uint64
}

// Gateway serves HTTP and proxies to service endpoints.
type Gateway struct {
	Store store.Store
	Log   *slog.Logger

	table     atomic.Pointer[table]
	transport http.RoundTripper
}

// New creates a gateway.
func New(s store.Store, log *slog.Logger) *Gateway {
	g := &Gateway{Store: s, Log: log, transport: &http.Transport{
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
	}}
	g.table.Store(&table{})
	return g
}

// Serve accepts connections on ln until ctx is done.
func (g *Gateway) Serve(ctx context.Context, ln net.Listener) {
	srv := &http.Server{Handler: g, ReadHeaderTimeout: 15 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	go controller.RunLoop(ctx, g.Store, []string{api.KindIngress, api.KindService}, 10*time.Second, func(context.Context) { g.Rebuild() })
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		g.Log.Error("ingress gateway stopped", "err", err)
	}
}

// Rebuild recompiles the routing table from the store.
func (g *Gateway) Rebuild() {
	ings, err1 := store.List[api.Ingress](g.Store)
	svcs, err2 := store.List[api.Service](g.Store)
	if err1 != nil || err2 != nil {
		return
	}
	byName := map[string]*api.Service{}
	for _, s := range svcs {
		byName[s.Metadata.Name] = s
	}
	t := &table{}
	for _, ing := range ings {
		for _, rule := range ing.Spec.Rules {
			for _, p := range rule.Paths {
				r := &Route{Ingress: ing.Metadata.Name, Host: strings.ToLower(rule.Host), Path: p.Path, Service: p.Service, Strip: p.StripPrefix}
				if r.Host == "*" {
					r.Host = ""
				}
				if svc := byName[p.Service]; svc != nil {
					key := portKey(svc, p.Port)
					for _, ep := range svc.Status.Endpoints {
						if a := ep.Addresses[key]; a != "" {
							r.Endpoints = append(r.Endpoints, a)
						}
					}
				}
				t.routes = append(t.routes, r)
			}
		}
	}
	// Most specific first: exact host > wildcard > any; then longest path.
	sort.SliceStable(t.routes, func(i, j int) bool {
		a, b := t.routes[i], t.routes[j]
		if hostRank(a.Host) != hostRank(b.Host) {
			return hostRank(a.Host) > hostRank(b.Host)
		}
		return len(a.Path) > len(b.Path)
	})
	t.next = make([]atomic.Uint64, len(t.routes))
	g.table.Store(t)
}

// Routes returns the current routing table (for the dashboard).
func (g *Gateway) Routes() []Route {
	t := g.table.Load()
	out := make([]Route, len(t.routes))
	for i, r := range t.routes {
		out[i] = *r
	}
	return out
}

func portKey(svc *api.Service, port string) string {
	if len(svc.Spec.Ports) == 0 {
		return ""
	}
	if port == "" {
		return svc.Spec.Ports[0].Key()
	}
	for _, p := range svc.Spec.Ports {
		if p.Name == port || strconv.Itoa(p.Port) == port {
			return p.Key()
		}
	}
	return port
}

func hostRank(h string) int {
	switch {
	case h == "":
		return 0
	case strings.HasPrefix(h, "*."):
		return 1
	default:
		return 2
	}
}

func hostMatches(pattern, host string) bool {
	switch {
	case pattern == "":
		return true
	case strings.HasPrefix(pattern, "*."):
		return strings.HasSuffix(host, pattern[1:]) && len(host) > len(pattern)-1
	default:
		return pattern == host
	}
}

// pathMatches is segment-aware: "/api" matches "/api" and "/api/x", not "/apix".
func pathMatches(prefix, path string) bool {
	if prefix == "/" || prefix == path {
		return true
	}
	p := strings.TrimSuffix(prefix, "/")
	return strings.HasPrefix(path, p+"/") || path == p
}

// match finds the route for a host and path, and the counter that spreads its
// requests over the instances. Both have to come from the same table: the
// next one may have fewer routes.
func (t *table) match(host, path string) (*Route, *atomic.Uint64) {
	host = strings.ToLower(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	for i, r := range t.routes {
		if hostMatches(r.Host, host) && pathMatches(r.Path, path) {
			return r, &t.next[i]
		}
	}
	return nil, nil
}

// ServeHTTP proxies a request to a ready instance of the matching service.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route, next := g.table.Load().match(r.Host, r.URL.Path)
	if route == nil {
		page(w, http.StatusNotFound, "No route", fmt.Sprintf("No ingress rule matches %s%s.", r.Host, r.URL.Path))
		return
	}
	if len(route.Endpoints) == 0 {
		page(w, http.StatusServiceUnavailable, "Service unavailable", fmt.Sprintf("Service %q has no ready instances right now.", route.Service))
		return
	}
	target := route.Endpoints[next.Add(1)%uint64(len(route.Endpoints))]
	proxy := &httputil.ReverseProxy{
		Transport: g.transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: target})
			if route.Strip && route.Path != "/" {
				p := strings.TrimPrefix(pr.In.URL.Path, strings.TrimSuffix(route.Path, "/"))
				if !strings.HasPrefix(p, "/") {
					p = "/" + p
				}
				pr.Out.URL.Path, pr.Out.URL.RawPath = p, ""
			}
			pr.SetXForwarded()
			pr.Out.Host = pr.In.Host
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			g.Log.Debug("ingress upstream error", "service", route.Service, "target", target, "err", err)
			page(w, http.StatusBadGateway, "Bad gateway", fmt.Sprintf("Instance %s of service %q did not answer.", target, route.Service))
		},
	}
	proxy.ServeHTTP(w, r)
}

func page(w http.ResponseWriter, code int, title, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><title>%d %s</title>
<style>body{font-family:system-ui,sans-serif;background:#0a0a0a;color:#ededed;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}
.c{text-align:center}.n{font-size:64px;font-weight:700;letter-spacing:-2px}.m{color:#a1a1a1;margin-top:8px}.f{color:#666;margin-top:32px;font-size:13px}</style></head>
<body><div class="c"><div class="n">%d</div><div>%s</div><div class="m">%s</div><div class="f">⛵ flotilla gateway</div></div></body></html>`,
		code, html.EscapeString(title), code, html.EscapeString(title), html.EscapeString(msg))
}
