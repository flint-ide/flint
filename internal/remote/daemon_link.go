package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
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

	statusMu sync.Mutex // orders OnStatus calls
	// asking is the link's one remote question: taken before a question is
	// shown and given back only when its dialog has closed, also when the
	// question was cancelled meanwhile.
	asking chan struct{}

	// changeMu guards pending, the remote.changed merged since the last
	// OnChanged; changeKick wakes changedLoop.
	changeMu   sync.Mutex
	pending    remoteproto.Changed
	changeKick chan struct{}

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

	// slots bounds the calls in flight to what the daemon serves per session
	// (remoteproto.MaxInFlight); long bounds the calls that can stay long
	// (interactive ones waiting on a native dialog, and stage (c) language and
	// debug requests) to one shared budget of MaxInFlight-2, so that two slots
	// always stay for a save or a read.
	searches searches
	slots    chan struct{}
	long     chan struct{}

	debugMu sync.Mutex
	debugs  map[string]*debugReg

	langMu sync.Mutex
	lang   langQueue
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
	// OnLanguage receives the remote's language server notifications
	// (lsp.diagnostics, lsp.status), checked and bounded, and a Disconnected
	// event when the link drops. It runs on the link's reading goroutine and
	// must not block.
	OnLanguage func(LanguageEvent)
	// Confirm shows the remote's question in the desktop's native dialog and
	// reports a yes. It must not be answerable by the web view; nil answers no.
	// ctx ends when the interactive call the question belongs to ends, when
	// the remote cancels the question or when the link drops: a question
	// whose ctx ended before it is shown must not be shown. Confirm returns
	// only when its dialog has closed (or was never shown); the link shows
	// no other question meanwhile, even after it answered a cancelled one no.
	Confirm func(ctx context.Context, q remoteproto.ConfirmParams) bool
	// ChangedEvery is the least time between two OnChanged calls
	// (remoteproto.ChangedEvery when zero).
	ChangedEvery time.Duration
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
	served  chan struct{} // closed when Serve has read everything ssh printed

	mu   sync.Mutex
	asks []*interactiveCall // the interactive calls in flight, oldest first
}

// interactiveCall is an interactive call in flight (remoteproto.Interactive):
// the only kind a ui.confirm may belong to, and only one each. ctx ends when
// the call returns.
type interactiveCall struct {
	ctx   context.Context
	asked bool
}

// begin registers an interactive call; the returned func ends it.
func (dc *daemonConn) begin(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	c := &interactiveCall{ctx: ctx}
	dc.mu.Lock()
	dc.asks = append(dc.asks, c)
	dc.mu.Unlock()
	return ctx, func() {
		cancel()
		dc.mu.Lock()
		dc.asks = slices.DeleteFunc(dc.asks, func(x *interactiveCall) bool { return x == c })
		dc.mu.Unlock()
	}
}

// claim ties a question to the oldest interactive call in flight that has
// not asked one yet, and returns that call's context; nil when there is none.
func (dc *daemonConn) claim() context.Context {
	dc.mu.Lock()
	defer dc.mu.Unlock()
	for _, c := range dc.asks {
		if !c.asked && c.ctx.Err() == nil {
			c.asked = true
			return c.ctx
		}
	}
	return nil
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
	if cfg.ChangedEvery <= 0 {
		cfg.ChangedEvery = remoteproto.ChangedEvery
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &DaemonLink{cfg: cfg, ctx: ctx, cancel: cancel, state: StateIdle, tail: &tail{}, kick: make(chan struct{}, 1),
		slots: make(chan struct{}, remoteproto.MaxInFlight), long: make(chan struct{}, remoteproto.MaxInFlight-2),
		debugs: map[string]*debugReg{},
		asking: make(chan struct{}, 1), changeKick: make(chan struct{}, 1)}
	l.wg.Add(1)
	go l.changedLoop()
	return l, nil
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
	interactive := remoteproto.Interactive(args)
	release, err := l.acquire(ctx, dc, interactive)
	if err != nil {
		return remoteproto.CLIResult{}, err
	}
	defer release()
	if interactive {
		var end func()
		ctx, end = dc.begin(ctx)
		defer end()
	}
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
// ctx and by the life of the link it was made for. Long calls (interactive
// ones that wait on a native dialog, and stage (c) requests) take one of
// MaxInFlight-2 shared places first, so two slots stay for reads and saves.
func (l *DaemonLink) acquire(ctx context.Context, dc *daemonConn, long bool) (func(), error) {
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
	if long {
		if err := wait(l.long); err != nil {
			return nil, err
		}
	}
	if err := wait(l.slots); err != nil {
		if long {
			<-l.long
		}
		return nil, err
	}
	return func() {
		<-l.slots
		if long {
			<-l.long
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
	dc := &daemonConn{proc: p, refused: refused, served: make(chan struct{})}
	dc.rpc = jsonrpc.New(p, jsonrpc.Options{
		MaxMessage:    remoteproto.MaxMessage,
		MaxConcurrent: remoteproto.MaxInFlight,
		OnRequest: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			return l.onRequest(ctx, dc, method, params)
		},
		OnNotify: func(method string, params json.RawMessage) { l.onNotify(refused, method, params) },
	})
	go func() {
		defer close(dc.served)
		_ = dc.rpc.Serve(p)
	}()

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
	// What ssh printed last (a remote.refused) has been read. Not rpc.Done:
	// a failed write (the daemon refused and exited) closes the connection
	// before the reader reaches the refusal.
	select {
	case <-dc.served:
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

// onRequest answers the daemon's one request, ui.confirm: only as part of an
// interactive call of this connection in flight (run approve, chat allow),
// one question per call, with the remote's text cleaned and bounded, in the
// desktop's native dialog, one at a time. Anything else is answered no
// without asking anyone. The question ends with its call: one still waiting
// for the dialog when the call returns is never shown.
func (l *DaemonLink) onRequest(ctx context.Context, dc *daemonConn, method string, params json.RawMessage) (any, error) {
	if method != remoteproto.MethodConfirm {
		return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "method not found: %s", method)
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
	call := dc.claim()
	if call == nil {
		slog.Warn("remote question outside an approval in flight: refused", "machine", l.cfg.Machine.ID)
		return remoteproto.ConfirmResult{}, nil
	}
	qctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(call, cancel)()
	select {
	case l.asking <- struct{}{}:
	case <-qctx.Done():
		return remoteproto.ConfirmResult{}, nil
	}
	// The dialog may outlive the question (a native dialog cannot be taken
	// back): this goroutine keeps the link's question until it closes, so a
	// remote that cancels and asks again only waits behind it.
	answer := make(chan bool, 1)
	go func() {
		defer func() { <-l.asking }()
		if qctx.Err() != nil { // its call ended while it waited: never shown
			answer <- false
			return
		}
		answer <- l.cfg.Confirm(qctx, p)
	}()
	select {
	case yes := <-answer:
		return remoteproto.ConfirmResult{Yes: yes && qctx.Err() == nil}, nil
	case <-qctx.Done():
		return remoteproto.ConfirmResult{}, nil
	}
}

// onNotify handles the daemon's notifications on the reading goroutine.
// remote.changed is checked and merged; changedLoop delivers it.
func (l *DaemonLink) onNotify(refused *refusal, method string, params json.RawMessage) {
	switch method {
	case remoteproto.NotifyRefused:
		var r remoteproto.Refused
		if json.Unmarshal(params, &r) == nil {
			refused.set(remoteproto.Cut(remoteproto.CleanText(r.Reason), 500))
		}
	case remoteproto.NotifySearchBatch:
		l.onSearchBatch(params)
	case remoteproto.NotifyDiagnostics, remoteproto.NotifyLSPStatus:
		l.onLanguage(method, params)
	case remoteproto.NotifyDapEvent:
		l.onDebugEvent(params)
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
		l.changeMu.Lock()
		l.pending = remoteproto.Merge(l.pending, c)
		l.changeMu.Unlock()
		select {
		case l.changeKick <- struct{}{}:
		default:
		}
	}
}

// changedLoop delivers the merged remote.changed at most every ChangedEvery,
// whatever the remote sends: the first at once, the rest of a burst once at
// its end. Each delivery makes the open tabs read again.
func (l *DaemonLink) changedLoop() {
	defer l.wg.Done()
	for {
		select {
		case <-l.changeKick:
		case <-l.ctx.Done():
			return
		}
		l.changeMu.Lock()
		c := l.pending
		l.pending = remoteproto.Changed{}
		l.changeMu.Unlock()
		if !c.Empty() {
			l.cfg.OnChanged(c)
		}
		t := time.NewTimer(l.cfg.ChangedEvery)
		select {
		case <-t.C:
		case <-l.ctx.Done():
			t.Stop()
			return
		}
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
	reason := ReasonDropped
	if l.closed {
		reason = ReasonClosed
	}
	l.mu.Unlock()
	l.linkLost(reason)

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
	l.linkLost(ReasonClosed)
	l.wg.Wait()
	l.emit()
	return nil
}
