package egress

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// echoServer answers each line it reads with "echo: <line>".
func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					fmt.Fprintf(c, "echo: %s\n", sc.Text())
				}
			}()
		}
	}()
	return ln.Addr().String()
}

type fixture struct {
	proxy   *Proxy
	addr    string
	mu      sync.Mutex
	refused []Refusal
	dialled []string
}

func (f *fixture) refusals() []Refusal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Refusal(nil), f.refused...)
}

func newFixture(t *testing.T, rules []string, upstream string, o Options) *fixture {
	t.Helper()
	f := &fixture{}
	rs, err := ParseRules(rules)
	if err != nil {
		t.Fatal(err)
	}
	o.Rules = rs
	o.Refused = func(r Refusal) { f.mu.Lock(); f.refused = append(f.refused, r); f.mu.Unlock() }
	if o.Dial == nil && upstream != "" {
		o.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			f.mu.Lock()
			f.dialled = append(f.dialled, addr)
			f.mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, upstream)
		}
		o.AllowAddr = func(netip.Addr) bool { return true }
	}
	f.proxy = New(o)
	port, err := f.proxy.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.proxy.Close)
	f.addr = fmt.Sprintf("127.0.0.1:%d", port)
	return f
}

// connect sends a request line and returns the open connection, its reader
// and the status line.
func (f *fixture) connect(t *testing.T, request string) (net.Conn, *bufio.Reader, string) {
	t.Helper()
	c, err := net.Dial("tcp", f.addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(c, request)
	r := bufio.NewReader(c)
	status, _ := r.ReadString('\n')
	return c, r, strings.TrimSpace(status)
}

func connectReq(target string) string {
	return "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n"
}

func TestProxyTunnelsAllowedHost(t *testing.T) {
	f := newFixture(t, []string{"allowed.test"}, echoServer(t), Options{})
	c, r, status := f.connect(t, connectReq("allowed.test:443"))
	if !strings.Contains(status, "200") {
		t.Fatalf("status = %q", status)
	}
	for { // skip the headers
		l, _ := r.ReadString('\n')
		if strings.TrimSpace(l) == "" {
			break
		}
	}
	fmt.Fprint(c, "hello\n")
	if got, _ := r.ReadString('\n'); got != "echo: hello\n" {
		t.Fatalf("got %q", got)
	}
	if len(f.refusals()) != 0 {
		t.Errorf("refusals = %v", f.refusals())
	}
}

func TestProxyRefusals(t *testing.T) {
	tests := []struct {
		name, req, host, reason string
		plain                   bool
	}{
		{"unlisted", connectReq("evil.test:443"), "evil.test", ReasonNotListed, false},
		{"wrong port", connectReq("allowed.test:22"), "allowed.test", ReasonNotListed, false},
		{"ip", connectReq("1.2.3.4:443"), "", "host is an IP address: only host names are allowed", false},
		{"plain http", "GET http://example.com/x HTTP/1.1\r\nHost: example.com\r\n\r\n", "example.com", ReasonPlain, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, []string{"allowed.test"}, echoServer(t), Options{})
			_, _, status := f.connect(t, tc.req)
			if !strings.Contains(status, "403") {
				t.Fatalf("status = %q", status)
			}
			got := f.refusals()
			if len(got) != 1 || got[0].Reason != tc.reason || got[0].Plain != tc.plain || (tc.host != "" && got[0].Host != tc.host) {
				t.Fatalf("refusals = %+v", got)
			}
			if len(f.dialled) != 0 {
				t.Errorf("a refused name was dialled: %v", f.dialled)
			}
		})
	}
}

func TestProxyRefusesLocalAddress(t *testing.T) {
	// The default dialler with the default AllowAddr: localhost-like names
	// that are on the list still may not lead to the computer itself.
	f := newFixture(t, []string{"allowed.test"}, "", Options{
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) { return nil, errLocal },
	})
	_, _, status := f.connect(t, connectReq("allowed.test:443"))
	if !strings.Contains(status, "403") {
		t.Fatalf("status = %q", status)
	}
	if got := f.refusals(); len(got) != 1 || got[0].Reason != ReasonLocal {
		t.Fatalf("refusals = %+v", got)
	}
}

func TestDefaultAllowAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34": true, "10.0.0.5": true, "192.168.1.1": true, "fc00::1": true,
		"127.0.0.1": false, "::1": false, "0.0.0.0": false, "169.254.169.254": false,
		"fe80::1": false, "224.0.0.1": false, "::ffff:127.0.0.1": false,
	} {
		if got := DefaultAllowAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("DefaultAllowAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestProxyDefaultDialRefusesLoopback(t *testing.T) {
	// A listed name that resolves to loopback (built by hand: ParseRule
	// refuses localhost) never connects, with the default dialler.
	_, port, _ := net.SplitHostPort(echoServer(t))
	n, _ := strconv.Atoi(port)
	f := &fixture{}
	f.proxy = New(Options{
		Rules:   Rules{{Host: "localhost", Port: n}},
		Refused: func(r Refusal) { f.mu.Lock(); f.refused = append(f.refused, r); f.mu.Unlock() },
	})
	p, err := f.proxy.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.proxy.Close)
	f.addr = fmt.Sprintf("127.0.0.1:%d", p)
	_, _, status := f.connect(t, connectReq("localhost:"+port))
	if !strings.Contains(status, "403") {
		t.Fatalf("status = %q", status)
	}
	if got := f.refusals(); len(got) != 1 || got[0].Reason != ReasonLocal {
		t.Fatalf("refusals = %+v", got)
	}
}

func TestProxyTunnelLimit(t *testing.T) {
	up := echoServer(t)
	f := newFixture(t, []string{"allowed.test"}, up, Options{})
	for i := 0; i < MaxTunnels; i++ {
		_, _, status := f.connect(t, connectReq("allowed.test:443"))
		if !strings.Contains(status, "200") {
			t.Fatalf("tunnel %d: %q", i, status)
		}
	}
	_, _, status := f.connect(t, connectReq("allowed.test:443"))
	if !strings.Contains(status, "503") {
		t.Fatalf("over the limit: %q", status)
	}
	if len(f.refusals()) != 0 {
		t.Errorf("503 must not count as a refusal: %v", f.refusals())
	}
}

func TestProxyCloseEndsTunnels(t *testing.T) {
	f := newFixture(t, []string{"allowed.test"}, echoServer(t), Options{})
	c, r, status := f.connect(t, connectReq("allowed.test:443"))
	if !strings.Contains(status, "200") {
		t.Fatal(status)
	}
	f.proxy.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	for {
		if _, err := r.ReadString('\n'); err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatal("tunnel still open after Close")
			}
			return
		}
	}
}

// readUntilClosed reads c until it ends: false when a read times out after
// within, so c stayed open.
func readUntilClosed(c net.Conn, r *bufio.Reader, within time.Duration) (closed bool) {
	_ = c.SetReadDeadline(time.Now().Add(within))
	for {
		if _, err := r.ReadByte(); err != nil {
			var ne net.Error
			return !(errors.As(err, &ne) && ne.Timeout())
		}
	}
}

// plainReq is refused with the connection kept alive (a refused CONNECT
// closes it).
const plainReq = "GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\n\r\n"

func TestProxyClosesIdleConnections(t *testing.T) {
	tests := []struct {
		name   string
		req    string
		within time.Duration
	}{
		{"kept alive after a refusal", plainReq, 3 * time.Second},
		{"no request at all", "", 3 * time.Second}, // the header timeout
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, []string{"allowed.test"}, echoServer(t), Options{IdleTimeout: 200 * time.Millisecond, HeaderTimeout: 200 * time.Millisecond})
			c, err := net.Dial("tcp", f.addr)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			r := bufio.NewReader(c)
			if tt.req != "" {
				fmt.Fprint(c, tt.req)
				resp, err := http.ReadResponse(r, nil)
				if err != nil || resp.StatusCode != http.StatusForbidden || resp.Close {
					t.Fatalf("response %+v, %v", resp, err)
				}
				_, _ = io.Copy(io.Discard, resp.Body)
			}
			if !readUntilClosed(c, r, tt.within) {
				t.Fatal("an idle connection stays open")
			}
		})
	}
}

func TestProxyClosesIdleTunnels(t *testing.T) {
	f := newFixture(t, []string{"allowed.test"}, echoServer(t), Options{TunnelIdle: 300 * time.Millisecond})
	c, r, status := f.connect(t, connectReq("allowed.test:443"))
	if !strings.Contains(status, "200") {
		t.Fatal(status)
	}
	if l, _ := r.ReadString('\n'); strings.TrimSpace(l) != "" {
		t.Fatalf("header %q", l)
	}
	// Traffic keeps it open past the idle time.
	var lastPing time.Time
	for i := 0; i < 6; i++ {
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		fmt.Fprintf(c, "ping %d\n", i)
		if got, err := r.ReadString('\n'); err != nil || got != fmt.Sprintf("echo: ping %d\n", i) {
			t.Fatalf("round %d: %q, %v", i, got, err)
		}
		lastPing = time.Now()
		time.Sleep(100 * time.Millisecond)
	}
	// Then silence closes it.
	if !readUntilClosed(c, r, 3*time.Second) {
		t.Fatal("an idle tunnel stays open")
	}
	if d := time.Since(lastPing); d < 250*time.Millisecond {
		t.Errorf("closed after %v, before it was idle", d)
	}
}

// The tunnel's idle time counts both ways: a download the client does not
// answer is not idle.
func TestProxyTunnelOneWayIsNotIdle(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		for i := 0; i < 8; i++ {
			fmt.Fprintf(c, "tick %d\n", i)
			time.Sleep(100 * time.Millisecond)
		}
	}()
	f := newFixture(t, []string{"allowed.test"}, ln.Addr().String(), Options{TunnelIdle: 300 * time.Millisecond})
	c, r, status := f.connect(t, connectReq("allowed.test:443"))
	if !strings.Contains(status, "200") {
		t.Fatal(status)
	}
	_, _ = r.ReadString('\n')
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	for i := 0; i < 8; i++ {
		if got, err := r.ReadString('\n'); err != nil || got != fmt.Sprintf("tick %d\n", i) {
			t.Fatalf("tick %d: %q, %v", i, got, err)
		}
	}
}

func TestProxyConnectionCap(t *testing.T) {
	f := newFixture(t, []string{"allowed.test"}, echoServer(t), Options{MaxConns: 2})
	var held []net.Conn
	for i := 0; i < 2; i++ {
		c, err := net.Dial("tcp", f.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		held = append(held, c)
	}
	// Each held connection is served, and kept alive...
	for i, c := range held {
		fmt.Fprint(c, plainReq)
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if resp, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("held %d: %v", i, err)
		}
	}
	// ...the third waits unaccepted, holding no descriptor in the proxy...
	extra, err := net.Dial("tcp", f.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	fmt.Fprint(extra, connectReq("evil.test:443"))
	er := bufio.NewReader(extra)
	_ = extra.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, err := er.ReadByte(); err == nil {
		t.Fatal("a connection over the cap was served")
	}
	if n := len(f.proxy.listener().sem); n != 2 {
		t.Errorf("%d connections accepted, want 2", n)
	}
	// ...until a place is free.
	held[0].Close()
	_ = extra.SetReadDeadline(time.Now().Add(3 * time.Second))
	if resp, err := http.ReadResponse(er, nil); err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("after a place was freed: %v", err)
	}
}
