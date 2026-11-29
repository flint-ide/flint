package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// MaxTunnels is how many tunnels one proxy carries at once.
const MaxTunnels = 64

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
	// AllowAddr says whether an address may be dialled; the default refuses
	// loopback, unspecified, link-local and multicast ones.
	AllowAddr func(netip.Addr) bool
}

// DefaultAllowAddr refuses the addresses a name must not lead to: the
// computer's own services, cloud metadata endpoints, multicast.
func DefaultAllowAddr(a netip.Addr) bool {
	a = a.Unmap()
	return !(a.IsLoopback() || a.IsUnspecified() || a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() || a.IsMulticast())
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
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return 0, err
	}
	srv := &http.Server{Handler: http.HandlerFunc(p.serve), ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 8 << 10}
	p.mu.Lock()
	p.ln, p.srv = ln, srv
	p.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().(*net.TCPAddr).Port, nil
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
	pipe(c, up)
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

// pipe copies both ways until either side ends.
func pipe(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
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
