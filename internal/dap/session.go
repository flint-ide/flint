package dap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	startTimeout = 30 * time.Second // dlv builds the program during launch
	stopTimeout  = 3 * time.Second
)

// Session is one debug session: a running adapter and the program it debugs.
// Events reach the callback given to StartDelve, StartAdapter or StartServer
// one at a time, in order — the callback must not block or make requests
// itself.
//
// A session speaks to its adapter over one root connection. An adapter that
// hands each debugged process to a child session (js-debug's startDebugging)
// adds child connections; requests about the program then go to target().
type Session struct {
	cmd  *exec.Cmd
	conn *conn
	// closeIO closes Flint's end of the adapter's transport (Delve's TCP
	// connection, an adapter's pipes), which ends the read loop.
	closeIO func()

	initialized chan struct{}
	initOnce    sync.Once
	// launched: the handshake is over, output is no longer kept for errors.
	launched atomic.Bool

	stderrMu sync.Mutex
	stderr   bytes.Buffer

	exited chan struct{} // closed when the adapter process ends

	stopOnce sync.Once
	stopped  chan struct{} // closed when Stop finished

	eventMu sync.Mutex
	onEvent func(Event)

	// adapterID is sent in initialize, on the root and on children.
	adapterID string
	// files are the file extensions whose breakpoints the adapter takes
	// (empty: all); filters are its exception breakpoint filters.
	files   []string
	filters []string
	// lenient: breakpoint and exception filter requests may fail on the root
	// (js-debug's root session only hands processes out).
	lenient bool
	// rootInit is added to the root's initialize arguments.
	rootInit map[string]any

	childMu sync.Mutex
	// dial opens a child connection (nil: children are refused).
	dial     func() (net.Conn, error)
	children []*child
	focus    *child
	live     int // children started and not yet ended, bounded by maxChildren
	bps      map[string][]SourceBreakpoint
}

// child is a child session's connection (one debugged Node process).
type child struct {
	conn        *conn
	nc          net.Conn
	initialized chan struct{}
	initOnce    sync.Once
}

func newSession() *Session {
	return &Session{
		initialized: make(chan struct{}), exited: make(chan struct{}), stopped: make(chan struct{}),
		closeIO: func() {}, onEvent: func(Event) {}, bps: map[string][]SourceBreakpoint{},
	}
}

// startProcess starts the adapter in its own process group (the debuggee
// dies with it) and closes s.exited once it ended.
func (s *Session) startProcess(cmd *exec.Cmd) error {
	s.cmd = cmd
	cmd.Stderr = (*tailWriter)(s)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second // a child holding stderr must not keep Wait (and exited) open
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
		close(s.exited)
	}()
	return nil
}

// connect speaks DAP over r and w, passing events on to onEvent; reverse
// requests go to onRequest (nil: refused).
func (s *Session) connect(r io.Reader, w io.Writer, onEvent func(Event), onRequest func(string, json.RawMessage) error) {
	s.onEvent = onEvent
	s.conn = newConn(r, w, func(name string, body json.RawMessage) {
		switch name {
		case "initialized":
			s.initOnce.Do(func() { close(s.initialized) })
		case "terminated":
			// Adapters stay up after the program ends until they are told to
			// disconnect; end the session so the adapter and what it made go away.
			go s.Stop()
		case "output":
			// Build errors arrive as console output before launch fails; keep
			// them for the error message.
			var o OutputEvent
			if !s.launched.Load() && json.Unmarshal(body, &o) == nil && o.Category != "stdout" {
				_, _ = (*tailWriter)(s).Write([]byte(o.Output))
			}
		}
		s.emit(Event{Name: name, Body: body})
	}, onRequest)
}

// emit passes an event on, one at a time (children have read loops of their own).
func (s *Session) emit(e Event) {
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	s.onEvent(e)
}

// StartDelve debugs cfg with `dlv dap` from dlvPath (env is the environment for
// both dlv and the program). Breakpoints are set before the program runs.
func StartDelve(ctx context.Context, dlvPath string, env []string, cfg LaunchConfig, breakpoints map[string][]SourceBreakpoint, onEvent func(Event)) (*Session, error) {
	// dlv dials us (--client-addr) instead of us parsing its "listening at" line.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for dlv: %w", err)
	}
	defer ln.Close()

	s := newSession()
	cmd := exec.Command(dlvPath, "dap", "--client-addr="+ln.Addr().String())
	cmd.Dir = cfg.Cwd
	cmd.Env = env
	if err := s.startProcess(cmd); err != nil {
		return nil, fmt.Errorf("start dlv: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	nc, err := accept(ctx, ln, s.exited)
	if err != nil {
		s.kill()
		return nil, fmt.Errorf("dlv did not connect: %w%s", err, s.stderrTail())
	}
	s.closeIO = func() { _ = nc.Close() }
	if cfg.OutputMode == "" {
		cfg.OutputMode = "remote" // program output as "output" events, not dlv's stdout
	}
	if cfg.Output == "" && cfg.Mode != "exec" {
		// Delve builds into the working directory by default, which litters the
		// project (and its file tree) with __debug_bin files.
		dir := filepath.Join(os.TempDir(), "flint-debug")
		if err := os.MkdirAll(dir, 0o700); err == nil {
			cfg.Output = filepath.Join(dir, fmt.Sprintf("__debug_bin%d", time.Now().UnixNano()))
		}
	}
	s.adapterID = "go"
	s.connect(nc, nc, onEvent, nil)
	if err := s.launch(ctx, cfg, breakpoints); err != nil {
		s.kill()
		return nil, fmt.Errorf("%w%s", err, s.stderrTail())
	}
	return s, nil
}

func accept(ctx context.Context, ln net.Listener, exited <-chan struct{}) (net.Conn, error) {
	type result struct {
		c   net.Conn
		err error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := ln.Accept()
		ch <- result{c, err}
	}()
	select {
	case r := <-ch:
		return r.c, r.err
	case <-exited:
		return nil, errors.New("dlv exited")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// launch runs the DAP handshake on the root connection.
func (s *Session) launch(ctx context.Context, args any, breakpoints map[string][]SourceBreakpoint) error {
	defer s.launched.Store(true)
	breakpoints = ForFiles(breakpoints, s.files)
	s.childMu.Lock()
	for path, bps := range breakpoints {
		s.bps[path] = bps
	}
	s.childMu.Unlock()
	return s.handshake(ctx, s.conn, s.initialized, "launch", args, breakpoints, s.rootInit, s.lenient)
}

// handshake runs the DAP handshake on c: initialize → request (launch or
// attach) → (initialized event) → breakpoints → exception filters →
// configurationDone. Some adapters (Delve) answer the request before the
// initialized event, others only after configurationDone, so the answer is
// awaited alongside. With lenient, failed breakpoint and filter requests are
// ignored.
func (s *Session) handshake(ctx context.Context, c *conn, initializedCh <-chan struct{}, request string, args any, breakpoints map[string][]SourceBreakpoint, extraInit map[string]any, lenient bool) error {
	init := map[string]any{
		"clientID":                     "flint",
		"clientName":                   "Flint",
		"adapterID":                    s.adapterID,
		"linesStartAt1":                true,
		"columnsStartAt1":              true,
		"pathFormat":                   "path",
		"supportsVariableType":         true,
		"supportsRunInTerminalRequest": false,
	}
	for k, v := range extraInit {
		init[k] = v
	}
	if err := c.Request(ctx, "initialize", init, nil); err != nil {
		return err
	}
	// launch (or attach, for a child session) is written here, before the
	// configuration below, on every connection: adapters may
	// send initialized as soon as they answer initialize, and one that sees
	// configurationDone first (debugpy) never answers launch. Only its answer
	// is awaited concurrently: some adapters hold it until configurationDone.
	call, err := c.start(request, args)
	if err != nil {
		return err
	}
	launched := make(chan error, 1)
	go func() { launched <- call.wait(ctx, nil) }()
	answered := false
	for initialized := false; !initialized; {
		select {
		case <-initializedCh:
			initialized = true
		case err := <-launched:
			if err != nil {
				return err
			}
			answered = true
			launched = nil // a nil channel never fires again
		case <-ctx.Done():
			return fmt.Errorf("waiting for initialized: %w", ctx.Err())
		case <-c.Done():
			return ErrClosed
		}
	}
	for path, bps := range breakpoints {
		if _, err := setBreakpoints(ctx, c, path, bps); err != nil && !lenient {
			return err
		}
	}
	if len(s.filters) > 0 {
		err := c.Request(ctx, "setExceptionBreakpoints", map[string]any{"filters": s.filters}, nil)
		if err != nil && !lenient {
			return err
		}
	}
	if err := c.Request(ctx, "configurationDone", nil, nil); err != nil {
		return err
	}
	if answered {
		return nil
	}
	return <-launched
}

// ForFiles keeps the breakpoints of files with one of the extensions exts
// (".py"); with no extensions, all of them.
func ForFiles(bps map[string][]SourceBreakpoint, exts []string) map[string][]SourceBreakpoint {
	if len(exts) == 0 {
		return bps
	}
	out := map[string][]SourceBreakpoint{}
	for path, list := range bps {
		if slices.Contains(exts, strings.ToLower(filepath.Ext(path))) {
			out[path] = list
		}
	}
	return out
}

// takes reports whether the adapter takes breakpoints in path.
func (s *Session) takes(path string) bool {
	return len(s.files) == 0 || slices.Contains(s.files, strings.ToLower(filepath.Ext(path)))
}

// target is the connection requests about the program go to: the child that
// stopped last, else the newest child, else the root.
func (s *Session) target() *conn {
	s.childMu.Lock()
	defer s.childMu.Unlock()
	if s.focus != nil {
		return s.focus.conn
	}
	if n := len(s.children); n > 0 {
		return s.children[n-1].conn
	}
	return s.conn
}

// connections are the root and the children, root first.
func (s *Session) connections() []*conn {
	s.childMu.Lock()
	defer s.childMu.Unlock()
	out := []*conn{s.conn}
	for _, ch := range s.children {
		out = append(out, ch.conn)
	}
	return out
}

// SetBreakpoints replaces all breakpoints in path; the result matches bps by
// index. With child sessions every connection gets them and the answer is
// target()'s. A file the adapter doesn't debug gets no answer.
func (s *Session) SetBreakpoints(ctx context.Context, path string, bps []SourceBreakpoint) ([]Breakpoint, error) {
	if !s.takes(path) {
		return []Breakpoint{}, nil
	}
	s.childMu.Lock()
	s.bps[path] = bps
	s.childMu.Unlock()
	conns := s.connections()
	if len(conns) == 1 {
		return setBreakpoints(ctx, s.conn, path, bps)
	}
	target := s.target()
	var out []Breakpoint
	var outErr error
	for _, c := range conns {
		got, err := setBreakpoints(ctx, c, path, bps)
		if c == target {
			out, outErr = got, err
		}
	}
	return out, outErr
}

func setBreakpoints(ctx context.Context, c *conn, path string, bps []SourceBreakpoint) ([]Breakpoint, error) {
	if bps == nil {
		bps = []SourceBreakpoint{}
	}
	var out struct {
		Breakpoints []Breakpoint `json:"breakpoints"`
	}
	err := c.Request(ctx, "setBreakpoints", map[string]any{
		"source":      Source{Path: path},
		"breakpoints": bps,
	}, &out)
	return out.Breakpoints, err
}

func (s *Session) Continue(ctx context.Context, threadID int) error {
	return s.target().Request(ctx, "continue", map[string]any{"threadId": threadID}, nil)
}

func (s *Session) Next(ctx context.Context, threadID int) error {
	return s.target().Request(ctx, "next", map[string]any{"threadId": threadID}, nil)
}

func (s *Session) StepIn(ctx context.Context, threadID int) error {
	return s.target().Request(ctx, "stepIn", map[string]any{"threadId": threadID}, nil)
}

func (s *Session) StepOut(ctx context.Context, threadID int) error {
	return s.target().Request(ctx, "stepOut", map[string]any{"threadId": threadID}, nil)
}

func (s *Session) Pause(ctx context.Context, threadID int) error {
	return s.target().Request(ctx, "pause", map[string]any{"threadId": threadID}, nil)
}

func (s *Session) Threads(ctx context.Context) ([]Thread, error) {
	var out struct {
		Threads []Thread `json:"threads"`
	}
	err := s.target().Request(ctx, "threads", nil, &out)
	return out.Threads, err
}

// StackTrace returns up to levels frames of threadID, innermost first.
func (s *Session) StackTrace(ctx context.Context, threadID, levels int) ([]StackFrame, error) {
	var out struct {
		StackFrames []StackFrame `json:"stackFrames"`
	}
	err := s.target().Request(ctx, "stackTrace", map[string]any{"threadId": threadID, "startFrame": 0, "levels": levels}, &out)
	return out.StackFrames, err
}

func (s *Session) Scopes(ctx context.Context, frameID int) ([]Scope, error) {
	var out struct {
		Scopes []Scope `json:"scopes"`
	}
	err := s.target().Request(ctx, "scopes", map[string]any{"frameId": frameID}, &out)
	return out.Scopes, err
}

func (s *Session) Variables(ctx context.Context, ref int) ([]Variable, error) {
	var out struct {
		Variables []Variable `json:"variables"`
	}
	err := s.target().Request(ctx, "variables", map[string]any{"variablesReference": ref}, &out)
	return out.Variables, err
}

// ExceptionInfo asks why threadID stopped on an exception; an adapter that
// does not support it answers with an error.
func (s *Session) ExceptionInfo(ctx context.Context, threadID int) (ExceptionInfo, error) {
	var out ExceptionInfo
	err := s.target().Request(ctx, "exceptionInfo", map[string]any{"threadId": threadID}, &out)
	return out, err
}

// Evaluate evaluates expr in frameID ("repl" context: also accepts dlv
// commands); a negative frameID evaluates without a frame (js-debug numbers
// frames from 0, so 0 is a frame).
func (s *Session) Evaluate(ctx context.Context, expr string, frameID int) (EvaluateResult, error) {
	var out EvaluateResult
	args := map[string]any{"expression": expr, "context": "repl"}
	if frameID >= 0 {
		args["frameId"] = frameID
	}
	err := s.target().Request(ctx, "evaluate", args, &out)
	return out, err
}

// Stop ends the session and the debugged program; it never blocks for long.
// Safe to call more than once.
func (s *Session) Stop() {
	s.stopOnce.Do(s.stop)
	<-s.stopped
}

func (s *Session) stop() {
	defer close(s.stopped)
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	s.childMu.Lock()
	children := slices.Clone(s.children)
	s.dial = nil // no new children while stopping
	s.childMu.Unlock()
	for _, ch := range children {
		_ = ch.conn.Request(ctx, "disconnect", map[string]any{"terminateDebuggee": true}, nil)
		_ = ch.nc.Close()
	}
	_ = s.conn.Request(ctx, "disconnect", map[string]any{"terminateDebuggee": true}, nil)
	select {
	case <-s.exited:
	case <-ctx.Done():
	}
	s.kill()
}

// Done is closed when the adapter process has exited.
func (s *Session) Done() <-chan struct{} { return s.exited }

func (s *Session) kill() {
	s.closeIO()
	select {
	case <-s.exited:
		return // reaped: its process group id may already belong to someone else
	default:
	}
	if s.cmd.Process != nil {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	}
}

// tailWriter keeps the last few KB of the adapter's stderr for error messages.
type tailWriter Session

func (t *tailWriter) Write(p []byte) (int, error) {
	s := (*Session)(t)
	s.stderrMu.Lock()
	defer s.stderrMu.Unlock()
	s.stderr.Write(p)
	if over := s.stderr.Len() - 4096; over > 0 {
		s.stderr.Next(over)
	}
	return len(p), nil
}

func (s *Session) stderrTail() string {
	s.stderrMu.Lock()
	defer s.stderrMu.Unlock()
	if out := bytes.TrimSpace(s.stderr.Bytes()); len(out) > 0 {
		return ": " + string(out)
	}
	return ""
}
