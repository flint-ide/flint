package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Bounds of one proxy, security constants rather than settings: a confined
// agent may not use its proxy to exhaust Flint's descriptors or memory.
const (
	// MaxTunnels is how many tunnels one proxy carries at once.
	MaxTunnels = 64
	// MaxConns is how many connections one proxy holds at once, tunnels
	// included; the next ones wait in the kernel's backlog, unaccepted.
	MaxConns = 2 * MaxTunnels
	// HeaderTimeout bounds reading a request's headers.
	HeaderTimeout = 10 * time.Second
	// IdleTimeout closes a kept-alive connection that sends no new request.
	IdleTimeout = 30 * time.Second
	// TunnelIdle closes a tunnel through which nothing moved either way.
	TunnelIdle = 5 * time.Minute
)

// Refusal is one connection the proxy did not allow.
type Refusal struct {
	Host   string
	Port   int
	Reason string
	// Plain: a plain-HTTP request rather than a CONNECT.
	Plain bool
}

// Reasons of a Refusal.
const (
	ReasonNotListed = "not on the list"
	ReasonLocal     = "resolves to a local address"
	ReasonPlain     = "plain HTTP is not supported: only HTTPS through CONNECT"
)

// Options configure a Proxy.
type Options struct {
	Rules Rules
	// Refused is called for every refusal (from any goroutine).
	Refused func(Refusal)
	// Dial opens the upstream connection; the default is a net.Dialer with
	// a 10 s timeout whose Control checks AllowAddr on the address that is
	// actually connected.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// AllowAddr says whether an address may be dialled; the default is
	// DefaultAllowAddr.
	AllowAddr func(netip.Addr) bool
	// MaxConns, HeaderTimeout, IdleTimeout and TunnelIdle replace the
	// constants of the same names when set (tests).
	MaxConns      int
	HeaderTimeout time.Duration
	IdleTimeout   time.Duration
	TunnelIdle    time.Duration
}

// refusedPrefixes are the ranges a listed name must not lead to: the
// computer itself, the local network and the provider's (cloud metadata
// lives at 169.254.169.254 and fd00:ec2::254), and what is not a unicast
// address on the Internet.
var refusedPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",       // "this network", 0.0.0.0 among it
		"10.0.0.0/8",      // private (RFC 1918)
		"100.64.0.0/10",   // carrier-grade NAT, shared (RFC 6598)
		"127.0.0.0/8",     // loopback
		"169.254.0.0/16",  // link-local, cloud metadata
		"172.16.0.0/12",   // private
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // documentation
		"192.168.0.0/16",  // private
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // documentation
		"203.0.113.0/24",  // documentation
		"224.0.0.0/4",     // multicast
		"240.0.0.0/4",     // reserved, broadcast among it
		"::/96",           // unspecified, loopback, IPv4-compatible
		"64:ff9b:1::/48",  // local-use IPv4/IPv6 translation
		"100::/64",        // discard
		"2001:db8::/32",   // documentation
		"fc00::/7",        // unique local (ULA), fd00:ec2::254 among it
		"fe80::/10",       // link-local
		"fec0::/10",       // site-local (deprecated)
		"ff00::/8",        // multicast
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// The IPv6 ranges that carry an IPv4 address: NAT64's well-known prefix
// (in the last 32 bits) and 6to4 (in bits 16 to 47).
var (
	nat64     = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour = netip.MustParsePrefix("2002::/16")
)

// DefaultAllowAddr refuses the addresses a listed name must not lead to
// (refusedPrefixes), in IPv4 or in any IPv6 form that carries an IPv4
// address: IPv4-mapped (::ffff:a.b.c.d), NAT64 (64:ff9b::/96) and 6to4
// (2002::/16).
func DefaultAllowAddr(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.Zone() != "" {
		return false
	}
	for _, p := range refusedPrefixes {
		if p.Contains(a) {
			return false
		}
	}
	if a.Is6() {
		b := a.As16()
		switch {
		case nat64.Contains(a):
			return DefaultAllowAddr(netip.AddrFrom4([4]byte(b[12:16])))
		case sixToFour.Contains(a):
			return DefaultAllowAddr(netip.AddrFrom4([4]byte(b[2:6])))
		}
	}
	return true
}

// errLocal marks a dial refused by AllowAddr.
var errLocal = errors.New(ReasonLocal)

// Proxy is an HTTP CONNECT proxy that tunnels only to listed hosts.
type Proxy struct {
	opt  Options
	mu   sync.Mutex
	ln   net.Listener
	srv  *http.Server
	live map[net.Conn]struct{}
	n    int
	done bool
}

// New makes a proxy; Listen starts it.
func New(o Options) *Proxy {
	if o.AllowAddr == nil {
		o.AllowAddr = DefaultAllowAddr
	}
	if o.MaxConns <= 0 {
		o.MaxConns = MaxConns
	}
	if o.HeaderTimeout <= 0 {
		o.HeaderTimeout = HeaderTimeout
	}
	if o.IdleTimeout <= 0 {
		o.IdleTimeout = IdleTimeout
	}
	if o.TunnelIdle <= 0 {
		o.TunnelIdle = TunnelIdle
	}
	if o.Dial == nil {
		d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !o.AllowAddr(ap.Addr()) {
				return errLocal
			}
			return nil
		}}
		o.Dial = d.DialContext
	}
	return &Proxy{opt: o, live: map[net.Conn]struct{}{}}
}

// Listen starts serving on addr (127.0.0.1:0) and returns the port.
func (p *Proxy) Listen(addr string) (int, error) {
	inner, err := net.Listen("tcp", addr)
	if err != nil {
		return 0, err
	}
	ln := newLimitListener(inner, p.opt.MaxConns)
	srv := &http.Server{
		Handler:           http.HandlerFunc(p.serve),
		ReadHeaderTimeout: p.opt.HeaderTimeout,
		IdleTimeout:       p.opt.IdleTimeout,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	p.mu.Lock()
	p.ln, p.srv = ln, srv
	p.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return inner.Addr().(*net.TCPAddr).Port, nil
}

// listener is the limit listener Listen serves (tests).
func (p *Proxy) listener() *limitListener {
	p.mu.Lock()
	defer p.mu.Unlock()
	l, _ := p.ln.(*limitListener)
	return l
}

// Close stops the listener and ends every tunnel.
func (p *Proxy) Close() {
	p.mu.Lock()
	p.done = true
	srv := p.srv
	conns := make([]net.Conn, 0, len(p.live))
	for c := range p.live {
		conns = append(conns, c)
	}
	p.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
}

func (p *Proxy) refuse(w http.ResponseWriter, r Refusal) {
	if p.opt.Refused != nil {
		p.opt.Refused(r)
	}
	http.Error(w, "refused by Flint's sandbox: "+r.Reason, http.StatusForbidden)
}

func (p *Proxy) serve(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodConnect {
		host := req.URL.Hostname()
		if host == "" {
			host = req.Host
		}
		h, _, _ := net.SplitHostPort(host)
		if h != "" {
			host = h
		}
		p.refuse(w, Refusal{Host: host, Reason: ReasonPlain, Plain: true})
		return
	}
	host, port, err := NormalizeTarget(req.Host)
	if err != nil {
		p.refuse(w, Refusal{Host: req.Host, Reason: err.Error()})
		return
	}
	if !p.opt.Rules.Allows(host, port) {
		p.refuse(w, Refusal{Host: host, Port: port, Reason: ReasonNotListed})
		return
	}
	if !p.reserve() {
		http.Error(w, "too many tunnels", http.StatusServiceUnavailable)
		return
	}
	defer p.release()
	up, err := p.opt.Dial(req.Context(), "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		if errors.Is(err, errLocal) {
			p.refuse(w, Refusal{Host: host, Port: port, Reason: ReasonLocal})
			return
		}
		http.Error(w, "cannot reach "+host, http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = up.Close()
		http.Error(w, "cannot tunnel", http.StatusInternalServerError)
		return
	}
	c, buf, err := hj.Hijack()
	if err != nil {
		_ = up.Close()
		return
	}
	if !p.track(c, up) {
		_ = c.Close()
		_ = up.Close()
		return
	}
	defer p.untrack(c, up)
	_ = c.SetDeadline(time.Time{})
	if _, err := fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	if n := buf.Reader.Buffered(); n > 0 { // bytes the client sent right behind the request
		b, _ := buf.Reader.Peek(n)
		_, _ = up.Write(b)
	}
	pipe(c, up, p.opt.TunnelIdle)
}

// reserve takes one of the MaxTunnels places (before the dial).
func (p *Proxy) reserve() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done || p.n >= MaxTunnels {
		return false
	}
	p.n++
	return true
}

func (p *Proxy) release() {
	p.mu.Lock()
	p.n--
	p.mu.Unlock()
}

// track registers the two ends so Close can end them; false after Close.
func (p *Proxy) track(conns ...net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done {
		return false
	}
	for _, c := range conns {
		p.live[c] = struct{}{}
	}
	return true
}

func (p *Proxy) untrack(conns ...net.Conn) {
	p.mu.Lock()
	for _, c := range conns {
		delete(p.live, c)
		_ = c.Close()
	}
	p.mu.Unlock()
}

// pipe copies both ways until either side ends, or until nothing moved
// either way for idle: then it closes both.
func pipe(a, b net.Conn, idle time.Duration) {
	var last atomic.Int64 // when bytes last moved, either way
	last.Store(time.Now().UnixNano())
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		buf := make([]byte, 32<<10)
		for {
			_ = src.SetReadDeadline(time.Now().Add(idle))
			n, err := src.Read(buf)
			if n > 0 {
				last.Store(time.Now().UnixNano())
				_ = dst.SetWriteDeadline(time.Now().Add(idle))
				if _, werr := dst.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err == nil {
				continue
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				if time.Since(time.Unix(0, last.Load())) < idle {
					continue // the other way is busy
				}
				_ = a.Close() // idle both ways: end the tunnel
				_ = b.Close()
			}
			break
		}
		if t, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = t.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
}

// limitListener accepts at most n connections at once (as
// golang.org/x/net/netutil.LimitListener, standard library only): Accept
// waits for a place before it takes the next connection from the kernel,
// so the ones over the cap hold no descriptor in Flint.
type limitListener struct {
	net.Listener
	sem  chan struct{}
	done chan struct{}
	once sync.Once
}

func newLimitListener(l net.Listener, n int) *limitListener {
	return &limitListener{Listener: l, sem: make(chan struct{}, n), done: make(chan struct{})}
}

func (l *limitListener) Accept() (net.Conn, error) {
	select {
	case l.sem <- struct{}{}:
	case <-l.done:
		return nil, net.ErrClosed
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.sem
		return nil, err
	}
	return &limitConn{Conn: c, release: func() { <-l.sem }}, nil
}

func (l *limitListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}

// limitConn gives its place back once, when it is closed.
type limitConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

// CloseWrite half-closes the connection under it (a tunnel's end).
func (c *limitConn) CloseWrite() error {
	if t, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return t.CloseWrite()
	}
	return c.Conn.Close()
}
