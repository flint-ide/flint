package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Bounds of a server adapter (js-debug).
const (
	// maxListenOutput bounds what is read from the server's stdout while
	// waiting for the line that says where it listens.
	maxListenOutput = 64 << 10
	// maxChildren bounds the live child sessions (debugged processes) of a
	// session; an ended child frees its slot.
	maxChildren = 16
	dialTimeout = 5 * time.Second
)

// listeningLine is how js-debug's dapDebugServer.js says where it listens:
// "Debug server listening at 127.0.0.1:41231".
var listeningLine = regexp.MustCompile(`listening at (\S+)`)

// StartServer debugs with an adapter that listens on TCP and hands each
// debugged process to a child session (js-debug's DAP server). a.Argv is
// started with "0 127.0.0.1" added (any free port, loopback only); Flint
// dials the address it prints, launches with args and answers its
// startDebugging requests with child connections that get the breakpoints.
func StartServer(ctx context.Context, a Adapter, args json.RawMessage, breakpoints map[string][]SourceBreakpoint, onEvent func(Event)) (*Session, error) {
	if len(a.Argv) == 0 {
		return nil, fmt.Errorf("no debug adapter program")
	}
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	s := newSession()
	s.adapterID, s.files, s.filters = a.ID, a.Files, a.ExceptionFilters
	s.lenient = true
	s.rootInit = map[string]any{"supportsStartDebuggingRequest": true}
	argv := append(slices.Clone(a.Argv), "0", "127.0.0.1")
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = a.Dir, a.Env
	cmd.Stdout = outW
	err = s.startProcess(cmd)
	_ = outW.Close() // the adapter has its own copy
	if err != nil {
		_ = outR.Close()
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	addr, err := s.listenAddress(ctx, outR)
	if err != nil {
		s.kill()
		_ = outR.Close()
		return nil, fmt.Errorf("%w%s", err, s.stderrTail())
	}
	dial := func() (net.Conn, error) { return net.DialTimeout("tcp", addr, dialTimeout) }
	nc, err := dial()
	if err != nil {
		s.kill()
		_ = outR.Close()
		return nil, fmt.Errorf("connect to the debug server at %s: %w%s", addr, err, s.stderrTail())
	}
	s.childMu.Lock()
	s.dial = dial
	s.childMu.Unlock()
	s.closeIO = func() {
		_ = nc.Close()
		_ = outR.Close()
		s.childMu.Lock()
		defer s.childMu.Unlock()
		for _, ch := range s.children {
			_ = ch.nc.Close()
		}
	}
	s.connect(nc, nc, onEvent, s.startDebugging)
	if err := s.launch(ctx, args, breakpoints); err != nil {
		s.kill()
		return nil, fmt.Errorf("%w%s", err, s.stderrTail())
	}
	return s, nil
}

// listenAddress reads the server's stdout until it says where it listens,
// then keeps draining it into the output tail. Only a loopback address is
// accepted: Flint never dials elsewhere.
func (s *Session) listenAddress(ctx context.Context, out io.Reader) (string, error) {
	type result struct {
		addr string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		r := bufio.NewReaderSize(io.LimitReader(out, maxListenOutput), 4096)
		for {
			line, err := r.ReadString('\n')
			if m := listeningLine.FindStringSubmatch(line); m != nil {
				addr, aerr := loopbackAddress(m[1])
				ch <- result{addr, aerr}
				_, _ = io.Copy((*tailWriter)(s), out) // until the server exits
				return
			}
			_, _ = (*tailWriter)(s).Write([]byte(line))
			if err != nil {
				ch <- result{err: errors.New("the debug server did not say where it listens")}
				return
			}
		}
	}()
	select {
	case r := <-ch:
		return r.addr, r.err
	case <-s.exited:
		select {
		case r := <-ch:
			return r.addr, r.err
		case <-time.After(100 * time.Millisecond):
		}
		return "", errors.New("the debug server exited")
	case <-ctx.Done():
		return "", fmt.Errorf("waiting for the debug server to listen: %w", ctx.Err())
	}
}

// loopbackAddress checks a printed host:port ("127.0.0.1:4711", "[::1]:4711",
// "::1:4711") and returns it for dialing.
func loopbackAddress(printed string) (string, error) {
	i := strings.LastIndexByte(printed, ':')
	if i < 0 {
		return "", fmt.Errorf("the debug server printed an address without a port: %q", printed)
	}
	host, port := strings.Trim(printed[:i], "[]"), printed[i+1:]
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", fmt.Errorf("the debug server listens at %s, not on this machine only: Flint connects to loopback addresses only", printed)
	}
	if _, err := net.LookupPort("tcp", port); err != nil || port == "0" {
		return "", fmt.Errorf("the debug server printed a bad port: %q", printed)
	}
	return net.JoinHostPort(host, port), nil
}

// startDebugging answers the adapter's reverse request for a child session:
// a new connection gets the request (launch or attach) with the given
// configuration, the breakpoints and the exception filters. Children may ask
// for children of their own.
func (s *Session) startDebugging(command string, raw json.RawMessage) error {
	if command != "startDebugging" {
		return errors.New("not supported")
	}
	var req struct {
		Request       string          `json:"request"`
		Configuration json.RawMessage `json:"configuration"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return fmt.Errorf("bad startDebugging arguments: %w", err)
	}
	if req.Request != "launch" && req.Request != "attach" {
		return fmt.Errorf("unknown startDebugging request %q", req.Request)
	}
	if len(req.Configuration) == 0 {
		req.Configuration = json.RawMessage("{}")
	}
	s.childMu.Lock()
	dial := s.dial
	full := s.live >= maxChildren
	if dial != nil && !full {
		s.live++ // the slot is given back when the child's connection ends
	}
	bps := make(map[string][]SourceBreakpoint, len(s.bps))
	for path, list := range s.bps {
		bps[path] = list
	}
	s.childMu.Unlock()
	if dial == nil {
		return errors.New("the session is ending")
	}
	if full {
		body, _ := json.Marshal(OutputEvent{Category: "console", Output: fmt.Sprintf("Flint debugs at most %d processes of one session at a time: a further one runs without the debugger.\n", maxChildren)})
		s.emit(Event{Name: "output", Body: body})
		return fmt.Errorf("at most %d child sessions", maxChildren)
	}
	nc, err := dial()
	if err != nil {
		s.release()
		return err
	}
	ch := &child{nc: nc, initialized: make(chan struct{})}
	ch.conn = newConn(nc, nc, func(name string, body json.RawMessage) { s.childEvent(ch, name, body) }, s.startDebugging)
	s.childMu.Lock()
	if s.dial == nil { // Stop began meanwhile
		s.live--
		s.childMu.Unlock()
		_ = nc.Close()
		return errors.New("the session is ending")
	}
	s.children = append(s.children, ch)
	s.childMu.Unlock()
	go func() {
		<-ch.conn.Done()
		s.dropChild(ch)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	if err := s.handshake(ctx, ch.conn, ch.initialized, req.Request, req.Configuration, bps, nil, true); err != nil {
		_ = nc.Close()
		return err
	}
	return nil
}

// childEvent handles an event of a child session: its end ends only that
// child; what it says about the program is passed on.
func (s *Session) childEvent(ch *child, name string, body json.RawMessage) {
	switch name {
	case "initialized":
		ch.initOnce.Do(func() { close(ch.initialized) })
		return
	case "terminated", "exited":
		if name == "terminated" {
			_ = ch.nc.Close()
		}
		return
	case "stopped":
		s.childMu.Lock()
		if slices.Contains(s.children, ch) {
			s.focus = ch
		}
		s.childMu.Unlock()
	}
	s.emit(Event{Name: name, Body: body})
}

// release gives back a child slot reserved by startDebugging.
func (s *Session) release() {
	s.childMu.Lock()
	s.live--
	s.childMu.Unlock()
}

// dropChild forgets a child whose connection ended and gives its slot back:
// the bound is on live children, so test runners that start and end workers
// (jest, vitest) keep the debugger on new ones.
func (s *Session) dropChild(ch *child) {
	s.childMu.Lock()
	defer s.childMu.Unlock()
	s.live--
	s.children = slices.DeleteFunc(s.children, func(c *child) bool { return c == ch })
	if s.focus == ch {
		s.focus = nil
	}
}
