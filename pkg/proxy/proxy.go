// Package proxy implements the service load balancer: for every service
// port it listens on a TCP port and forwards connections round-robin to the
// ready endpoints of the service (similar to kube-proxy's userspace mode).
package proxy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/controller"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

const (
	dialTimeout = 2 * time.Second
	acceptRetry = 200 * time.Millisecond
)

// Proxy load-balances service ports.
type Proxy struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
	// BindAddress is the IP the service ports listen on (e.g. 127.0.0.1).
	BindAddress string

	mu        sync.Mutex
	listeners map[string]*listener // key: service/portKey
	failed    map[string]int       // ports that are taken; this is reported only once
}

type listener struct {
	ln        net.Listener
	port      int
	endpoints atomic.Pointer[[]string]
	next      atomic.Uint64
	log       *slog.Logger
}

// Run starts the proxy and blocks until ctx is done.
func (p *Proxy) Run(ctx context.Context) {
	p.mu.Lock()
	p.listeners = map[string]*listener{}
	p.failed = map[string]int{}
	p.mu.Unlock()
	controller.RunLoop(ctx, p.Store, []string{api.KindService}, 10*time.Second, p.Sync)
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, l := range p.listeners {
		_ = l.ln.Close()
		delete(p.listeners, key)
	}
}

// Sync reconciles listeners with the current services.
func (p *Proxy) Sync(context.Context) {
	svcs, err := store.List[api.Service](p.Store)
	if err != nil {
		p.Log.Error("list services", "err", err)
		return
	}
	type want struct {
		svc   string
		port  int
		addrs []string
	}
	wanted := map[string]want{}
	for _, svc := range svcs {
		for _, sp := range svc.Spec.Ports {
			var addrs []string
			for _, ep := range svc.Status.Endpoints {
				if a := ep.Addresses[sp.Key()]; a != "" {
					addrs = append(addrs, a)
				}
			}
			wanted[svc.Metadata.Name+"/"+sp.Key()] = want{svc: svc.Metadata.Name, port: sp.Port, addrs: addrs}
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	for key, l := range p.listeners {
		if w, ok := wanted[key]; !ok || w.port != l.port {
			_ = l.ln.Close()
			delete(p.listeners, key)
			p.Log.Info("closed service port", "service", key, "port", l.port)
		}
	}
	for key := range p.failed {
		if w, ok := wanted[key]; !ok || w.port != p.failed[key] {
			delete(p.failed, key)
		}
	}
	for key, w := range wanted {
		l := p.listeners[key]
		if l == nil {
			addr := net.JoinHostPort(p.BindAddress, strconv.Itoa(w.port))
			ln, err := net.Listen("tcp", addr)
			if err != nil { // tried again with every sync: the other program may end
				if p.failed[key] != w.port {
					p.failed[key] = w.port
					p.Log.Error("cannot listen on service port", "service", key, "addr", addr, "err", err)
					p.Recorder.Eventf(api.KindService, w.svc, api.EventWarning, "PortUnavailable", "Cannot listen on %s: %v", addr, err)
				}
				continue
			}
			delete(p.failed, key)
			l = &listener{ln: ln, port: w.port, log: p.Log.With("service", key)}
			p.listeners[key] = l
			go l.serve()
			p.Log.Info("serving service port", "service", key, "addr", addr)
		}
		addrs := w.addrs
		l.endpoints.Store(&addrs)
	}
}

// Addr returns the listening address of a service port (for tests).
func (p *Proxy) Addr(service, portKey string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if l := p.listeners[service+"/"+portKey]; l != nil {
		return l.ln.Addr().String()
	}
	return ""
}

func (l *listener) serve() {
	for {
		conn, err := l.ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // too many open files, for example; this passes
			l.log.Warn("cannot accept connections, trying again", "err", err)
			time.Sleep(acceptRetry)
			continue
		}
		go l.handle(conn)
	}
}

func (l *listener) handle(client net.Conn) {
	defer client.Close()
	eps := l.endpoints.Load()
	if eps == nil || len(*eps) == 0 {
		return // no ready backends: refuse by closing
	}
	list := *eps
	start := l.next.Add(1)
	for i := 0; i < len(list); i++ {
		addr := list[(int(start)+i)%len(list)]
		backend, err := net.DialTimeout("tcp", addr, dialTimeout)
		if err != nil {
			l.log.Debug("backend unreachable, trying next", "backend", addr, "err", err)
			continue
		}
		pipe(client, backend)
		return
	}
	l.log.Warn("no reachable backend")
}

// pipe copies data in both directions until both sides are done.
func pipe(a, b net.Conn) {
	defer b.Close()
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if tc, ok := dst.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	go cp(b, a)
	go cp(a, b)
	wg.Wait()
}
