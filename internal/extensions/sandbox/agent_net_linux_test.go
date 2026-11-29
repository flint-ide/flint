//go:build linux

package sandbox

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/egress"
)

func init() {
	// "connect": CONNECT through the proxy "proxy|target" and echo a line.
	extraOps["connect"] = func(arg string) (string, error) {
		proxy, target, _ := strings.Cut(arg, "|")
		c, err := net.DialTimeout("tcp", proxy, 2*time.Second)
		if err != nil {
			return "", err
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
		r := bufio.NewReader(c)
		status, err := r.ReadString('\n')
		if err != nil {
			return "", err
		}
		if !strings.Contains(status, "200") {
			return "", fmt.Errorf("proxy said %s", strings.TrimSpace(status))
		}
		for {
			l, err := r.ReadString('\n')
			if err != nil || strings.TrimSpace(l) == "" {
				break
			}
		}
		fmt.Fprint(c, "ping\n")
		line, err := r.ReadString('\n')
		return strings.TrimSpace(line), err
	}
	// "dial": a TCP connect that reads the greeting line the server sends.
	extraOps["greet"] = func(arg string) (string, error) {
		c, err := net.DialTimeout("tcp", arg, 2*time.Second)
		if err != nil {
			return "", err
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		line, err := bufio.NewReader(c).ReadString('\n')
		return strings.TrimSpace(line), err
	}
	extraOps["bind"] = func(arg string) (string, error) {
		l, err := net.Listen("tcp", arg)
		if err == nil {
			l.Close()
		}
		return "", err
	}
}

// serve accepts on the computer's loopback and runs handle on each connection.
func serve(t *testing.T, handle func(net.Conn)) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); handle(c) }()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

// A confined agent with the allowlist, for real: its namespace has a
// loopback and the two relayed ports and nothing else.
func TestAgentAllowlistLaunch(t *testing.T) {
	s := needLandlock(t)
	ok, why := ProbeLoopback()
	if !ok {
		if why == "" {
			t.Fatal("ProbeLoopback says no without a reason")
		}
		t.Skipf("no network namespace of its own here: %s", why)
	}
	if !s.SocketFilter {
		t.Skip("no seccomp socket filter here: the allowlist is refused")
	}
	s.Loopback = true

	echo := serve(t, func(c net.Conn) {
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			fmt.Fprintf(c, "echo: %s\n", sc.Text())
		}
	})
	mcp := serve(t, func(c net.Conn) { fmt.Fprint(c, "mcp here\n") })

	var mu sync.Mutex
	var refused []string
	rules, err := egress.ParseRules([]string{"allowed.test:" + strconv.Itoa(echo)})
	if err != nil {
		t.Fatal(err)
	}
	proxy := egress.New(egress.Options{
		Rules:   rules,
		Refused: func(r egress.Refusal) { mu.Lock(); refused = append(refused, r.Host); mu.Unlock() },
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+strconv.Itoa(echo))
		},
		AllowAddr: func(netip.Addr) bool { return true },
	})
	pport, err := proxy.Listen("127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener: %v", err)
	}
	t.Cleanup(proxy.Close)

	base, err := filepath.EvalSymlinks(sandboxTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	worktree := filepath.Join(base, "code", "app.worktrees", "fix")
	config := filepath.Join(home, ".config", "flint")
	for _, d := range []string{worktree, config, filepath.Join(base, "tmp")} {
		must(t, os.MkdirAll(d, 0o755))
	}
	program := filepath.Join(worktree, "program")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copyFile(t, self, program)
	p, _, err := BuildAgent(AgentRequest{
		GOOS: "linux", Home: home, ConfigDir: config,
		Worktrees: []AgentWorktree{{Path: worktree}}, TempDirs: []string{filepath.Join(base, "tmp")},
		Allowlist: true, Forward: []int{pport, mcp},
		Resolve: filepath.EvalSymlinks, ReadDir: DirNames,
	})
	if err != nil {
		t.Fatal(err)
	}
	proxyAddr := "127.0.0.1:" + strconv.Itoa(pport)
	ops := []op{
		{"connect", proxyAddr + "|allowed.test:" + strconv.Itoa(echo)}, // an allowed host, through the proxy
		{"connect", proxyAddr + "|refused.test:443"},                   // a refused one
		{"tcp", "127.0.0.1:" + strconv.Itoa(echo)},                     // the computer's service, directly
		{"tcp", "192.0.2.1:80"},                                        // anywhere else
		{"greet", "127.0.0.1:" + strconv.Itoa(mcp)},                    // Flint's MCP server
		{"bind", proxyAddr},                                            // impersonating the proxy
		{"listen", ""},                                                 // its own loopback
		{"udp", "10.255.255.1:9"},
		{"unix", "/run/does-not-matter.sock"}, // the session bus, the Docker socket: closed
	}
	results := tryAll(t, place{program: program}, p, s, ops...)
	expect(t, ops, results, "ok", "proxy said HTTP/1.1 403", "refused", "unreachable", "ok", "address already in use", "ok", "unreachable", "permission denied")
	if results[0].Out != "echo: ping" || results[4].Out != "mcp here" {
		t.Errorf("echo %q, mcp %q", results[0].Out, results[4].Out)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(refused) != 1 || refused[0] != "refused.test" {
		t.Errorf("refusals = %v", refused)
	}
}

// Forward without a namespace, or with Unix sockets open, is refused, not
// run open.
func TestWrapForwardNeedsNamespace(t *testing.T) {
	s := needLandlock(t)
	s.Loopback, s.SocketFilter = false, true
	p := Policy{GOOS: "linux", Loopback: true, Forward: []int{5000}}
	if _, err := wrap(p, s, []string{"/bin/true"}); err == nil {
		t.Error("forwarded ports without a loopback of its own were accepted")
	}
	s.Loopback = true
	spec, err := wrap(p, s, []string{"/bin/true"})
	if err != nil || len(spec.Linux.Forward) != 1 {
		t.Errorf("spec %+v, %v", spec.Linux, err)
	}
	s.SocketFilter = false
	if _, err := wrap(p, s, []string{"/bin/true"}); err == nil || !strings.Contains(err.Error(), "seccomp") {
		t.Errorf("forwarded ports without the socket filter: %v", err)
	}
	s.SocketFilter = true
	p.LocalSockets = true
	if _, err := wrap(p, s, []string{"/bin/true"}); err == nil || !strings.Contains(err.Error(), "seccomp") {
		t.Errorf("forwarded ports with local sockets open: %v", err)
	}
}
