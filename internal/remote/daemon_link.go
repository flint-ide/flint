package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"flint/internal/jsonrpc"
	"flint/internal/redact"
	"flint/internal/remoteproto"
	"flint/internal/settings"
)

// DaemonLink is the desktop's end of a remote workspace
// (docs/design/remote-workspaces.md): one ssh process per machine that runs
// the remote Flint's bridge (flint --remote-stdio, DaemonArgv), the remote
// protocol over its standard input and output, and the reconnection while the
// workspace is open. It is beside Conn, which speaks the background host's
// protocol to the same machine; the supervision loop is copied from Conn's
// (conn.go) because the two protocols have different things to restore, and
// each refers to the other.
//
// It never queues an action: a call while the link is down returns
// ErrNotConnected. Nothing is rendered or run from what the remote says: the
// callers decode replies with remoteproto's checked types.
type DaemonLink struct {
	cfg    DaemonConfig
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	statusMu  sync.Mutex // orders OnStatus calls
	confirmMu sync.Mutex // one native question at a time

	mu          sync.Mutex
	state       State
	lastErr     string
	kind        string
	retryIn     time.Duration
	attempt     int
	tail        *tail
	cur         *daemonConn
	hello       remoteproto.HelloResult
	supervising bool
	dialing     bool
	kick        chan struct{} // cuts a backoff wait short
	closed      bool
	calls       int

	// slots bounds the calls in flight to what the daemon serves per session
	// (remoteproto.MaxInFlight); interactive bounds the ones that can wait on
	// a native dialog, so that they leave room for reads.
	slots       chan struct{}
	interactive chan struct{}
}

// DaemonConfig makes a DaemonLink.
type DaemonConfig struct {
	// Machine must pass settings.CheckMachine.
	Machine settings.Machine
	// Version is Flint's version, sent in hello.
	Version string
	// OnStatus is told of every change, in order, from a goroutine of the link.
	OnStatus func(DaemonStatus)
	// OnChanged receives the remote's remote.changed, checked and bounded.
	OnChanged func(remoteproto.Changed)
	// Confirm shows the remote's question in the desktop's native dialog and
	// reports a yes. It must not be answerable by the web view; nil answers no.
	// ctx ends when the link drops.
	Confirm func(ctx context.Context, q remoteproto.ConfirmParams) bool
	// Clock, Jitter and HelloTimeout are for tests (see Config).
	Clock        Clock
	Jitter       func() float64
	HelloTimeout time.Duration
}

// DaemonStatus is what the UI shows about a machine's remote workspace link.
type DaemonStatus struct {
	Status
	// Kind classifies a failure (the Kind… constants of DaemonError), ""
	// when there is none.
	Kind string
	// Version is the remote Flint's version while connected.
	Version string
}

type daemonConn struct {
	rpc     *jsonrpc.Conn
	proc    *sshProc
	since   time.Time
	refused *refusal
}

// refusal keeps the reason of a remote.refused.
type refusal struct {
	mu     sync.Mutex
	reason string
}

func (r *refusal) set(s string) {
	r.mu.Lock()
	if r.reason == "" {
		r.reason = s
	}
	r.mu.Unlock()
}

func (r *refusal) get() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reason
}

// Kinds of DaemonError.
const (
	KindSSH      = "ssh"       // ssh could not log in or reach the machine
	KindNoDaemon = "no-daemon" // Flint is there, no daemon runs
	KindTooOld   = "too-old"   // no Flint, a Flint that predates the bridge, or the host-only build
	KindRefused  = "refused"   // the daemon (or the desktop app) refused the session
	KindProtocol = "protocol"  // the remote protocol is not this app's
	KindOther    = "other"
)

// DaemonError is a failed attempt to open a remote workspace. Message is one
// sentence; Hint says what to do (an install hint where it applies).
type DaemonError struct {
	Kind    string
	Message string
	Hint    string
	// ExitCode is ssh's status, -1 when it did not exit by itself.
	ExitCode int
	// Stderr is ssh's output, redacted.
	Stderr string
}

func (e *DaemonError) Error() string {
	if e.Hint == "" {
		return e.Message
	}
	return e.Message + " " + e.Hint
}

// Install hints, one per case.
const (
	hintInstall = "Install Flint's headless build on the machine (Settings ▸ Machines shows the steps), then start it with: flint daemon --allow-desktop --trust <folder>."
	hintStart   = "Start it with: flint daemon --allow-desktop --trust <folder> (in tmux, or as a systemd user service)."
	hintUpdate  = "Update Flint on the machine and start the daemon again."
)

// ErrNotConnected and ErrClosed are shared with Conn (conn.go).

// NewDaemonLink makes a link. It does not connect: Connect does.
func NewDaemonLink(cfg DaemonConfig) (*DaemonLink, error) {
	if _, err := DaemonArgv(cfg.Machine); err != nil {
		return nil, err
	}
	if cfg.Clock == nil {
		cfg.Clock = realClock{}
	}
	if cfg.Jitter == nil {
		cfg.Jitter = rand.Float64
	}
	if cfg.HelloTimeout <= 0 {
		cfg.HelloTimeout = defaultHelloTimeout
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &DaemonLink{cfg: cfg, ctx: ctx, cancel: cancel, state: StateIdle, tail: &tail{}, kick: make(chan struct{}, 1),
		slots: make(chan struct{}, remoteproto.MaxInFlight), interactive: make(chan struct{}, remoteproto.MaxInFlight-2)}, nil
}

// Status is the current state.
func (l *DaemonLink) Status() DaemonStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.statusLocked()
}

func (l *DaemonLink) statusLocked() DaemonStatus {
	return DaemonStatus{
		Status: Status{State: l.state, Err: l.lastErr, Stderr: l.tail.String(), Attempt: l.attempt, RetryIn: l.retryIn},
		Kind:   l.kind, Version: l.hello.Version,
	}
}

func (l *DaemonLink) emit() {
	if l.cfg.OnStatus == nil {
		return
	}
	l.statusMu.Lock()
	defer l.statusMu.Unlock()
	l.cfg.OnStatus(l.Status())
}

// Hello is what the daemon said at connect; ok is false while not connected.
func (l *DaemonLink) Hello() (remoteproto.HelloResult, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.hello, l.cur != nil
}

// Connect makes the first connection (or a retry after a failure). It runs
// ssh, which uses the user's own keys and never prompts. After it succeeds
// the link reconnects by itself when the connection is lost, until Close.
func (l *DaemonLink) Connect() error {
	l.mu.Lock()
	switch {
	case l.closed:
		l.mu.Unlock()
		return ErrClosed
	case l.cur != nil:
		l.mu.Unlock()
		return nil
	case l.supervising:
		// A retry while the link is reconnecting: do not wait out the backoff.
		select {
		case l.kick <- struct{}{}:
		default:
		}
		err := l.notConnectedLocked()
		l.mu.Unlock()
		return err
	case l.dialing:
		err := l.notConnectedLocked()
		l.mu.Unlock()
		return err
	}
	l.dialing = true
	l.wg.Add(1)
	l.mu.Unlock()
	defer l.wg.Done()
	err := l.connectOnce(StateConnecting, false)
	l.mu.Lock()
	l.dialing = false
	l.mu.Unlock()
	return err
}

func (l *DaemonLink) notConnectedLocked() error {
	if l.lastErr != "" {
		return fmt.Errorf("%w (%s): %s", ErrNotConnected, l.state, l.lastErr)
	}
	return fmt.Errorf("%w (%s)", ErrNotConnected, l.state)
}

// Call runs one command line of remoteproto.Commands in folder of the
// daemon and returns what it printed. It fails with ErrNotConnected while the
// link is down. The refusal of a command (a Restricted folder, a human
// decision not approved) is the command's own output and exit status, not an
// error here.
func (l *DaemonLink) Call(ctx context.Context, folder string, args []string, files map[string]string) (remoteproto.CLIResult, error) {
	l.mu.Lock()
	switch {
	case l.closed:
		l.mu.Unlock()
		return remoteproto.CLIResult{}, ErrClosed
	case l.cur == nil:
		err := l.notConnectedLocked()
		l.mu.Unlock()
		return remoteproto.CLIResult{}, err
	}
	dc := l.cur
	l.mu.Unlock()
	release, err := l.acquire(ctx, dc, remoteproto.Interactive(args))
	if err != nil {
		return remoteproto.CLIResult{}, err
	}
	defer release()
	l.mu.Lock()
	l.calls++
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.calls--
		l.mu.Unlock()
	}()
	var res remoteproto.CLIResult
	err = dc.rpc.Call(ctx, remoteproto.MethodCLI, remoteproto.CLIParams{Folder: folder, Args: args, Files: files}, &res)
	if err != nil {
		var rpcErr *jsonrpc.Error
		if errors.As(err, &rpcErr) {
			return remoteproto.CLIResult{}, fmt.Errorf("Flint on the machine refused: %s", remoteproto.CleanText(rpcErr.Message))
		}
		if dc.rpc.Err() != nil || errors.Is(err, jsonrpc.ErrClosed) {
			return remoteproto.CLIResult{}, fmt.Errorf("%w: the connection dropped", ErrNotConnected)
		}
		return remoteproto.CLIResult{}, err
	}
	res.Stdout, res.Stderr = remoteproto.CleanText(res.Stdout), remoteproto.CleanText(res.Stderr)
	return res, nil
}

// acquire waits for a free slot: the daemon refuses a request past
// remoteproto.MaxInFlight at once, so a call waits here instead, bounded by
// ctx and by the life of the link it was made for. Interactive calls (the
// ones that wait on a native dialog) take one of MaxInFlight-2 places first,
// so two slots stay for reads.
func (l *DaemonLink) acquire(ctx context.Context, dc *daemonConn, interactive bool) (func(), error) {
	wait := func(ch chan struct{}) error {
		select {
		case ch <- struct{}{}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-dc.rpc.Done():
			return fmt.Errorf("%w: the connection dropped", ErrNotConnected)
		}
	}
	if interactive {
		if err := wait(l.interactive); err != nil {
			return nil, err
		}
	}
	if err := wait(l.slots); err != nil {
		if interactive {
			<-l.interactive
		}
		return nil, err
	}
	return func() {
		<-l.slots
		if interactive {
			<-l.interactive
		}
	}, nil
}

// connectOnce runs one attempt: ssh, hello, and then installs the link.
func (l *DaemonLink) connectOnce(show State, fromSupervisor bool) error {
	t := &tail{}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return ErrClosed
	}
	l.tail, l.state, l.lastErr, l.kind = t, show, "", ""
	l.mu.Unlock()
	l.emit()

	argv, err := DaemonArgv(l.cfg.Machine) // built and validated again every time
	if err != nil {
		return l.fail(&DaemonError{Kind: KindOther, Message: err.Error(), ExitCode: -1}, fromSupervisor)
	}
	p, err := startSSH(argv, t)
	if err != nil {
		return l.fail(&DaemonError{Kind: KindOther, Message: err.Error(), ExitCode: -1}, fromSupervisor)
	}
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-l.ctx.Done():
			p.kill()
		case <-stopWatch:
		}
	}()
	refused := &refusal{}
	dc := &daemonConn{proc: p, refused: refused}
	dc.rpc = jsonrpc.New(p, jsonrpc.Options{
		MaxMessage:    remoteproto.MaxMessage,
		MaxConcurrent: remoteproto.MaxInFlight,
		OnRequest:     l.onRequest,
		OnNotify:      func(method string, params json.RawMessage) { l.onNotify(refused, method, params) },
	})
	go func() { _ = dc.rpc.Serve(p) }()

	hctx, cancel := context.WithTimeout(l.ctx, l.cfg.HelloTimeout)
	defer cancel()
	var h remoteproto.HelloResult
	err = dc.rpc.Call(hctx, remoteproto.MethodHello, remoteproto.HelloParams{Protocol: remoteproto.Protocol, Version: l.cfg.Version}, &h)
	if err == nil {
		err = h.Check()
	}
	if err == nil {
		remoteproto.Sanitize(&h)
	}
	if err != nil {
		return l.fail(l.abandon(dc, err), fromSupervisor)
	}

	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		dc.rpc.Close(nil)
		_ = p.Close()
		return ErrClosed
	}
	dc.since = l.cfg.Clock.Now()
	l.cur, l.hello, l.state, l.lastErr, l.kind, l.retryIn = dc, h, StateConnected, "", "", 0
	if fromSupervisor {
		l.supervising = false
	}
	l.wg.Add(1)
	l.mu.Unlock()
	go l.watch(dc)
	l.emit()
	slog.Info("remote workspace connected", "machine", l.cfg.Machine.ID, "remoteVersion", redact.String(h.Version))
	return nil
}

// abandon tears down a failed attempt and explains it. ssh gets a moment to
// finish by itself first so its status and last words are not lost.
func (l *DaemonLink) abandon(dc *daemonConn, cause error) *DaemonError {
	select {
	case <-dc.proc.done:
	case <-time.After(2 * time.Second):
	}
	code := -1
	select {
	case <-dc.proc.done:
		code = dc.proc.exitCode()
	default:
	}
	select { // what ssh printed last (a remote.refused) has been read
	case <-dc.rpc.Done():
	case <-time.After(500 * time.Millisecond):
	}
	dc.rpc.Close(nil)
	dc.proc.kill()
	_ = dc.proc.Close()
	<-dc.proc.done
	l.mu.Lock()
	stderr := l.tail.String()
	l.mu.Unlock()
	return classify(code, stderr, dc.refused.get(), cause)
}

// classify turns how an attempt ended into the sentence the user reads.
func classify(code int, stderr, refused string, cause error) *DaemonError {
	e := &DaemonError{ExitCode: code, Stderr: stderr}
	msg := ""
	if cause != nil {
		msg = remoteproto.CleanText(redact.String(cause.Error()))
	}
	switch {
	case refused != "":
		e.Kind, e.Message = KindRefused, "Flint on the machine refused this window: "+refused+"."
		if strings.Contains(refused, "--allow-desktop") {
			e.Hint = hintStart
		}
	case strings.Contains(msg, "remote protocol"):
		e.Kind, e.Message = KindProtocol, "Flint on the machine and this Flint cannot talk: "+msg+"."
		if strings.Contains(msg, "update Flint on the machine") {
			e.Hint = hintUpdate
		}
	case code == remoteproto.ExitNoDaemon:
		e.Kind, e.Message, e.Hint = KindNoDaemon, "Flint is installed on the machine but no daemon runs there.", hintStart
	case code == 2 || code == 127:
		e.Kind, e.Message, e.Hint = KindTooOld, "Flint on the machine is missing, too old to be driven from here, or the host-only build: remote workspaces need the headless build of this version.", hintInstall
	case code == 255:
		e.Kind, e.Message = KindSSH, "ssh could not connect to the machine"
		if stderr != "" {
			e.Message += ": " + stderr
		}
		e.Message += "."
	default:
		e.Kind, e.Message = KindOther, "Could not open the remote workspace: "+msg+"."
		if stderr != "" {
			e.Message += " " + stderr
		}
	}
	return e
}

// permanent says whether retrying cannot help: the machine refused this
// window, speaks another protocol, or has no usable Flint.
func (e *DaemonError) permanent() bool {
	switch e.Kind {
	case KindRefused, KindProtocol, KindTooOld:
		return true
	}
	return false
}

// fail records a failed attempt. While the supervisor retries (supervised) the
// state stays reconnecting, unless the failure is permanent: then the
// supervisor stops and the state is failed.
func (l *DaemonLink) fail(de *DaemonError, supervised bool) error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return ErrClosed
	}
	l.state, l.lastErr, l.kind = StateFailed, de.Error(), de.Kind
	if supervised && !de.permanent() {
		l.state = StateReconnecting
	}
	if supervised && de.permanent() {
		l.supervising = false
	}
	l.mu.Unlock()
	l.emit()
	slog.Warn("remote workspace connection failed", "machine", l.cfg.Machine.ID, "kind", de.Kind, "ssh exit", de.ExitCode)
	return de
}

// onRequest answers the daemon's one request, ui.confirm: only while a call
// of this link is in flight, with the remote's text cleaned and bounded,
// in the desktop's native dialog.
func (l *DaemonLink) onRequest(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if method != remoteproto.MethodConfirm {
		return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "method not found: %s", method)
	}
	l.mu.Lock()
	inCall := l.calls > 0
	l.mu.Unlock()
	if !inCall {
		slog.Warn("remote question with no command in flight: refused", "machine", l.cfg.Machine.ID)
		return remoteproto.ConfirmResult{}, nil
	}
	var p remoteproto.ConfirmParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "invalid question")
	}
	p = remoteproto.ClipConfirm(remoteproto.ConfirmParams{
		Title: remoteproto.CleanText(p.Title), Message: remoteproto.CleanText(p.Message), OK: remoteproto.CleanText(p.OK),
	})
	if l.cfg.Confirm == nil {
		return remoteproto.ConfirmResult{}, nil
	}
	l.confirmMu.Lock()
	defer l.confirmMu.Unlock()
	if ctx.Err() != nil {
		return remoteproto.ConfirmResult{}, nil
	}
	yes := l.cfg.Confirm(ctx, p)
	return remoteproto.ConfirmResult{Yes: yes && ctx.Err() == nil}, nil
}

func (l *DaemonLink) onNotify(refused *refusal, method string, params json.RawMessage) {
	switch method {
	case remoteproto.NotifyRefused:
		var r remoteproto.Refused
		if json.Unmarshal(params, &r) == nil {
			refused.set(remoteproto.Cut(remoteproto.CleanText(r.Reason), 500))
		}
	case remoteproto.NotifyChanged:
		var c remoteproto.Changed
		if json.Unmarshal(params, &c) != nil || l.cfg.OnChanged == nil {
			return
		}
		if len(c.ChatSeqs) > remoteproto.MaxChatSeqs {
			c.ChatSeqs, c.Chats = nil, true
		}
		for id := range c.ChatSeqs {
			if !remoteproto.ValidID(id) {
				delete(c.ChatSeqs, id)
				c.Chats = true
			}
		}
		l.cfg.OnChanged(c)
	}
}

// watch waits for a link to end and starts the supervisor.
func (l *DaemonLink) watch(dc *daemonConn) {
	defer l.wg.Done()
	<-dc.rpc.Done()
	dc.proc.kill()
	<-dc.proc.done
	cause := dc.rpc.Err()

	l.mu.Lock()
	if l.cur != dc { // Close took it
		l.mu.Unlock()
		return
	}
	l.cur = nil
	if l.closed {
		l.mu.Unlock()
		return
	}
	if l.cfg.Clock.Now().Sub(dc.since) >= stableAfter {
		l.attempt = 0
	}
	l.lastErr = "connection lost"
	if cause != nil && !errors.Is(cause, jsonrpc.ErrClosed) {
		l.lastErr += ": " + redact.String(cause.Error())
	}
	l.state, l.supervising = StateReconnecting, true
	l.wg.Add(1)
	l.mu.Unlock()
	l.emit()
	go l.supervise()
}

// supervise reconnects with backoff until it succeeds or the link is closed.
func (l *DaemonLink) supervise() {
	defer l.wg.Done()
	for {
		select { // a Retry that came during the last attempt is spent
		case <-l.kick:
		default:
		}
		l.mu.Lock()
		d := l.jittered(backoff(l.attempt))
		l.retryIn = d
		l.mu.Unlock()
		l.emit()
		select {
		case <-l.cfg.Clock.After(d):
		case <-l.kick:
		case <-l.ctx.Done():
			return
		}
		l.mu.Lock()
		l.retryIn = 0
		l.mu.Unlock()
		err := l.connectOnce(StateReconnecting, true)
		if err == nil || errors.Is(err, ErrClosed) {
			return
		}
		var de *DaemonError
		if errors.As(err, &de) && de.permanent() {
			return
		}
		l.mu.Lock()
		l.attempt++
		l.mu.Unlock()
	}
}

func (l *DaemonLink) jittered(d time.Duration) time.Duration {
	r := min(max(l.cfg.Jitter(), 0), 1)
	return time.Duration(float64(d) * (0.8 + 0.4*r))
}

// Close ends the link: ssh and its process group end, a waiting native
// question is answered no, and nothing reconnects. Calls after it fail with
// ErrClosed. It returns when nothing of the link is left running.
func (l *DaemonLink) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		l.wg.Wait()
		return nil
	}
	l.closed = true
	l.state, l.retryIn = StateClosed, 0
	dc := l.cur
	l.cur = nil
	l.mu.Unlock()
	l.cancel()
	if dc != nil {
		dc.rpc.Close(nil)
		_ = dc.proc.Close()
	}
	l.wg.Wait()
	l.emit()
	return nil
}
