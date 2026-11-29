package egress

import (
	"bufio"
	"context"
	"fmt"
	"net"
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
