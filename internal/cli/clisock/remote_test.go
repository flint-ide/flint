//go:build darwin || linux

package clisock

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/agenthost/hostmode"
	"flint/internal/cli"
	"flint/internal/remoteproto"
)

// fakeSession answers every request with its method and params, and
// records what it saw.
type fakeSession struct {
	mu     sync.Mutex
	seen   []string
	closed chan struct{}
	once   sync.Once
}

func (f *fakeSession) Request(_ context.Context, method string, params json.RawMessage) (any, error) {
	f.mu.Lock()
	f.seen = append(f.seen, method)
	f.mu.Unlock()
	return map[string]string{"method": method, "params": string(params)}, nil
}
func (f *fakeSession) Notify(string, json.RawMessage) {}
func (f *fakeSession) Close()                         { f.once.Do(func() { close(f.closed) }) }

func startRemoteServer(t *testing.T, o func(*Options)) (*Server, Paths, *fakeSession) {
	t.Helper()
	paths := PathsIn(shortDir(t))
	reg, err := cli.NewRegistry([]cli.Command{{Path: "task list", Summary: "x", Kind: cli.Reads, Run: func(context.Context, *cli.Call) (cli.Result, error) {
		return cli.Result{Text: "one task"}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	sess := &fakeSession{closed: make(chan struct{})}
	opts := Options{
		Paths: paths, Registry: reg, Classify: func(int) cli.Caller { return cli.Caller{} },
		Remote:    func(RemoteOpen) RemoteSession { return sess },
		RemoteWho: func(int) (cli.Caller, error) { return cli.Caller{Remote: true, What: RemoteWhat}, nil },
	}
	if o != nil {
		o(&opts)
	}
	srv, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv, paths, sess
}

// rawConn dials the socket and writes lines; read returns the next line.
type rawConn struct {
	net.Conn
	r *bufio.Reader
}

func dialRaw(t *testing.T, p Paths) *rawConn {
	t.Helper()
	c, err := net.Dial("unix", p.Sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &rawConn{Conn: c, r: bufio.NewReader(c)}
}

func (c *rawConn) send(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(c, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

// read returns the next line, or "" when the connection closed without one.
func (c *rawConn) read(t *testing.T) string {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	line, err := c.r.ReadString('\n')
	if err != nil && line == "" {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatal("timed out waiting for the daemon")
		}
		return ""
	}
	return strings.TrimSpace(line)
}

func openLine(token string) string {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": remoteproto.MethodOpen, "params": remoteproto.Open{Token: token}})
	return string(b)
}

func tokenOf(t *testing.T, p Paths) string {
	t.Helper()
	tok, err := hostmode.ReadToken(p.Token)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestRemoteOpenReachesTheSession(t *testing.T) {
	_, p, sess := startRemoteServer(t, nil)
	c := dialRaw(t, p)
	c.send(t, openLine(tokenOf(t, p)))
	c.send(t, `{"jsonrpc":"2.0","id":1,"method":"remote.hello","params":{"protocol":1}}`)
	got := c.read(t)
	if !strings.Contains(got, `"method":"remote.hello"`) || !strings.Contains(got, `"id":1`) {
		t.Fatalf("reply = %q", got)
	}
	// The connection stays open for the next request (a cli.run connection closes).
	c.send(t, `{"jsonrpc":"2.0","id":2,"method":"remote.cli","params":{}}`)
	if got := c.read(t); !strings.Contains(got, `"method":"remote.cli"`) {
		t.Fatalf("second reply = %q", got)
	}
	_ = c.Close()
	select {
	case <-sess.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("the session was not closed with the connection")
	}
}

func TestRemoteOpenWrongTokenClosesSilently(t *testing.T) {
	_, p, sess := startRemoteServer(t, nil)
	c := dialRaw(t, p)
	c.send(t, openLine("not-the-token"))
	if got := c.read(t); got != "" {
		t.Errorf("a wrong token got a reply: %q", got)
	}
	if len(sess.seen) != 0 {
		t.Error("the session saw a request")
	}
}

func TestRemoteRefusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		opt  func(*Options)
		want string
	}{
		{"the desktop app", func(o *Options) { o.Remote, o.RemoteWho = nil, nil }, RefusedDesktop},
		{"a daemon without the flag", func(o *Options) { o.Remote, o.RemoteWho, o.RemoteOff = nil, nil, RefusedNoFlag }, RefusedNoFlag},
		{"not from sshd", func(o *Options) {
			o.RemoteWho = func(int) (cli.Caller, error) { return cli.Caller{}, errors.New("the bridge runs under an agent") }
		}, "the bridge runs under an agent"},
		{"a bridge that cannot be pinned", func(o *Options) {
			o.PinPeer = func(*net.UnixConn, int) (Pinned, error) {
				return nil, errors.New("Flint cannot pin the bridge's process")
			}
		}, "cannot pin"},
		{"a bridge that ends during the walk", func(o *Options) {
			pin := &fakePin{}
			o.PinPeer = func(*net.UnixConn, int) (Pinned, error) { return pin, nil }
			o.RemoteWho = func(int) (cli.Caller, error) { pin.end(); return cli.Caller{Remote: true}, nil }
		}, "has ended"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, p, _ := startRemoteServer(t, tc.opt)
			c := dialRaw(t, p)
			c.send(t, openLine(tokenOf(t, p)))
			var msg struct {
				Method string
				Params remoteproto.Refused
			}
			line := c.read(t)
			if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.Method != remoteproto.NotifyRefused || !strings.Contains(msg.Params.Reason, tc.want) {
				t.Fatalf("line = %q (%v)", line, err)
			}
			if c.read(t) != "" {
				t.Error("the connection stayed open after the refusal")
			}
		})
	}
}

func TestRemoteTooManySessions(t *testing.T) {
	_, p, _ := startRemoteServer(t, nil)
	var open []*rawConn
	for i := 0; i < remoteproto.MaxSessions; i++ {
		c := dialRaw(t, p)
		c.send(t, openLine(tokenOf(t, p)))
		c.send(t, `{"jsonrpc":"2.0","id":1,"method":"remote.hello"}`)
		if !strings.Contains(c.read(t), "remote.hello") {
			t.Fatalf("session %d not served", i)
		}
		open = append(open, c)
	}
	c := dialRaw(t, p)
	c.send(t, openLine(tokenOf(t, p)))
	if line := c.read(t); !strings.Contains(line, RefusedBusy) {
		t.Errorf("fifth session = %q", line)
	}
	_ = open
}

func TestFirstLineDecides(t *testing.T) {
	_, p, _ := startRemoteServer(t, nil)
	// cli.run is served as before.
	var out, errb bytes.Buffer
	if code := RunIn(t.Context(), p, []string{"task", "list"}, "/work", strings.NewReader(""), &out, &errb); code != 0 || out.String() != "one task\n" {
		t.Fatalf("cli.run = %d %q %q", code, out.String(), errb.String())
	}
	// Another first notification closes the connection.
	c := dialRaw(t, p)
	c.send(t, `{"jsonrpc":"2.0","method":"remote.hello","params":{}}`)
	if c.read(t) != "" {
		t.Error("a first notification other than remote.open was answered")
	}
	// A request before remote.open that is not cli.run is refused, and closes.
	c = dialRaw(t, p)
	c.send(t, `{"jsonrpc":"2.0","id":1,"method":"remote.hello"}`)
	if line := c.read(t); !strings.Contains(line, "one cli.run per connection") {
		t.Errorf("reply = %q", line)
	}
	// remote.open after a cli.run closes it.
	c = dialRaw(t, p)
	c.send(t, `{"jsonrpc":"2.0","id":1,"method":"cli.run","params":{"token":"`+tokenOf(t, p)+`","args":["task","list"]}}`)
	if !strings.Contains(c.read(t), `"result"`) {
		t.Error("cli.run not served")
	}
	_, _ = io.WriteString(c, openLine(tokenOf(t, p))+"\n") // the connection closed after its answer
	if c.read(t) != "" {
		t.Error("remote.open after cli.run was served")
	}
}

func TestBridgeRelaysBothWays(t *testing.T) {
	_, p, sess := startRemoteServer(t, nil)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- Bridge(t.Context(), p, inR, outW, &stderr) }()
	out := bufio.NewReader(outR)
	// The open line went first with the token from the file: a request is
	// served, which it could not be if the session were not open.
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":7,"method":"remote.hello","params":{"x":"é"}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	line, err := out.ReadString('\n')
	if err != nil || !strings.Contains(line, `"id":7`) || !strings.Contains(line, `remote.hello`) || !strings.Contains(line, "é") {
		t.Fatalf("reply = %q, %v", line, err)
	}
	_ = inW.Close() // the desktop ends: the bridge closes the daemon's side
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit %d, stderr %q", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the bridge did not end with its input")
	}
	select {
	case <-sess.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("the session stayed open")
	}
}

func TestBridgeWithoutDaemonExits3(t *testing.T) {
	p := PathsIn(shortDir(t))
	var stderr bytes.Buffer
	code := Bridge(t.Context(), p, strings.NewReader(""), io.Discard, &stderr)
	if code != remoteproto.ExitNoDaemon || !strings.Contains(stderr.String(), "no Flint daemon runs on this machine") ||
		!strings.Contains(stderr.String(), "flint daemon --allow-desktop --trust <folder>") {
		t.Errorf("exit %d, stderr %q", code, stderr.String())
	}
}

func TestViaSSH(t *testing.T) {
	facts := Facts{Self: 100, UID: me, Agents: AgentNames()}
	sshd := user(1, "/usr/sbin/sshd")
	sshd.uid = root
	priv := user(1, "sshd: alice [priv]")
	priv.uid = root
	for _, tc := range []struct {
		name string
		tree fakeTree
		want string // "" accepted, else a part of the refusal
	}{
		{"sshd, a shell, the bridge", fakeTree{10: sshd, 11: {ppid: 10, uid: me, args: []string{"sshd: alice@notty"}}, 12: user(11, "-bash", "-c", "flint --remote-stdio"), 13: user(12, "/usr/bin/flint", "--remote-stdio")}, ""},
		{"sshd-session directly", fakeTree{10: {ppid: 1, uid: root, args: []string{"/usr/lib/openssh/sshd-session"}}, 13: user(10, "/usr/bin/flint", "--remote-stdio")}, ""},
		{"a privileged [priv] sshd", fakeTree{10: priv, 13: user(10, "flint", "--remote-stdio")}, ""},
		{"an agent CLI between", fakeTree{10: sshd, 11: user(10, "claude"), 13: user(11, "flint", "--remote-stdio")}, "agent"},
		{"Flint (the daemon) between", fakeTree{10: sshd, 100: user(10, "flint", "daemon"), 13: user(100, "flint", "--remote-stdio")}, "agent"},
		{"another flint between", fakeTree{10: sshd, 11: user(10, "/opt/flint", "daemon"), 13: user(11, "flint", "--remote-stdio")}, "flint"},
		{"no sshd (a cron job)", fakeTree{10: user(1, "/usr/sbin/cron"), 13: user(10, "flint", "--remote-stdio")}, "not started by an ssh server"},
		{"init above a shell", fakeTree{13: user(1, "flint", "--remote-stdio")}, "not started by an ssh server"},
		{"another user's process that is not sshd", fakeTree{10: {ppid: 1, uid: root, args: []string{"/usr/bin/login"}}, 13: user(10, "flint", "--remote-stdio")}, "not an ssh server"},
		{"an unreadable ancestor", fakeTree{10: sshd, 11: {ppid: 10, uid: me}, 13: user(11, "flint", "--remote-stdio")}, "cannot be read"},
		{"an ancestor that vanished", fakeTree{13: user(77, "flint", "--remote-stdio")}, "could not tell"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller, err := ViaSSH(13, tc.tree, facts)
			switch {
			case tc.want == "" && (err != nil || !caller.Remote || caller.PID != 13 || caller.What != RemoteWhat):
				t.Errorf("ViaSSH = %+v, %v", caller, err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("ViaSSH error = %v, want %q", err, tc.want)
			}
		})
	}
}

// A daemon that runs as root refuses every bridge: a root login runs under the
// server's uid, and any root process can rename itself sshd.
func TestViaSSHAsRoot(t *testing.T) {
	facts := Facts{Self: 100, UID: root, Agents: AgentNames()}
	sshd := fakeProc{ppid: 1, uid: root, args: []string{"/usr/sbin/sshd"}}
	ok := fakeTree{10: sshd, 13: {ppid: 10, uid: root, args: []string{"flint", "--remote-stdio"}}}
	if c, err := ViaSSH(13, ok, facts); err == nil || c.Remote || !strings.Contains(err.Error(), "runs as root") {
		t.Errorf("root under sshd: %+v, %v", c, err)
	}
	// The renamed process of an agent: detached, named sshd, child of init.
	forged := fakeTree{10: {ppid: 1, uid: root, args: []string{"sshd"}}, 13: {ppid: 10, uid: root, args: []string{"flint", "--remote-stdio"}}}
	if c, err := ViaSSH(13, forged, facts); err == nil || c.Remote {
		t.Errorf("a root process renamed sshd was accepted: %+v", c)
	}
	noSSH := fakeTree{10: {ppid: 1, uid: root, args: []string{"/usr/sbin/cron"}}, 13: {ppid: 10, uid: root, args: []string{"flint", "--remote-stdio"}}}
	if _, err := ViaSSH(13, noSSH, facts); err == nil {
		t.Error("root under cron was accepted")
	}
	agent := fakeTree{10: sshd, 11: {ppid: 10, uid: root, args: []string{"claude"}}, 13: {ppid: 11, uid: root, args: []string{"flint", "--remote-stdio"}}}
	if _, err := ViaSSH(13, agent, facts); err == nil {
		t.Error("root, under an agent under sshd, was accepted")
	}
}

func TestSSHServerNames(t *testing.T) {
	for args, want := range map[string]bool{
		"/usr/sbin/sshd": true, "sshd: alice@notty": true, "sshd-session": true, "/usr/lib/openssh/sshd-session": true,
		"sshd: alice [priv]": true, "bash": false, "sshdfake": false, "": false, "/tmp/sshd-x": false,
	} {
		if got := sshServer([]string{args}); got != want {
			t.Errorf("sshServer(%q) = %v", args, got)
		}
	}
	if sshServer(nil) {
		t.Error("no args")
	}
}
