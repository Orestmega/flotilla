package pki

import (
	"bufio"
	"crypto/tls"
	"net"
	"sync"
	"time"
)

// SniffListener serves HTTPS and plain HTTP on one port: it looks at the
// first byte of each connection (a TLS handshake starts with 0x16) and
// hands out a *tls.Conn or the plain connection. net/http recognises
// *tls.Conn and fills in Request.TLS, so a handler can refuse plain HTTP
// from the network while this computer keeps using http://127.0.0.1.
type SniffListener struct {
	net.Listener
	cfg   *tls.Config
	conns chan net.Conn
	errc  chan error
	done  chan struct{}
	once  sync.Once
}

// NewSniffListener wraps ln.
func NewSniffListener(ln net.Listener, cfg *tls.Config) *SniffListener {
	l := &SniffListener{Listener: ln, cfg: cfg, conns: make(chan net.Conn), errc: make(chan error, 1), done: make(chan struct{})}
	go l.acceptLoop()
	return l
}

func (l *SniffListener) acceptLoop() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			l.errc <- err
			return
		}
		go l.classify(c)
	}
}

// classify peeks at the first byte without blocking other connections.
func (l *SniffListener) classify(c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(c)
	first, err := br.Peek(1)
	_ = c.SetReadDeadline(time.Time{})
	if err != nil {
		_ = c.Close()
		return
	}
	var out net.Conn = &peekedConn{Conn: c, r: br}
	if first[0] == 0x16 {
		out = tls.Server(out, l.cfg)
	}
	select {
	case l.conns <- out:
	case <-l.done:
		_ = c.Close()
	}
}

// Accept returns the next classified connection.
func (l *SniffListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case err := <-l.errc:
		return nil, err
	}
}

// Close stops accepting.
func (l *SniffListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
