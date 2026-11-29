// Package remotesession serves one remote workspace session of the headless
// daemon (docs/design/remote-workspaces.md): the handshake, the folder check,
// the command allowlist, the per-session limits, the ui.confirm round trip
// and the merging of remote.changed. It is pure: the socket, the peer and the
// token are internal/cli/clisock's, which hands the connection over after
// remote.open; the commands are the daemon's registry, given as Dispatch.
package remotesession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/cli"
	"flint/internal/jsonrpc"
	"flint/internal/redact"
	"flint/internal/remoteproto"
)

// Clock is the session's time, replaced in tests.
type Clock interface {
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Config makes a Session.
type Config struct {
	// RPC is the connection to the desktop.
	RPC *jsonrpc.Conn
	// Hangup closes the underlying connection (a hello that never came, a
	// refusal).
	Hangup func()
	// Hello says what this daemon offers: its version, folders (with their
	// trust), whether it has a console.
	Hello func() remoteproto.HelloResult
	// Dispatch runs a command line with env (cli.DispatchWith over the
	// daemon's registry).
	Dispatch func(ctx context.Context, req cli.Request, env cli.Env) cli.Response
	// Who classifies the bridge, asked before each command that acts.
	Who func() cli.Caller
	// Owns reports whether the run, task or chat id (kind "run", "task",
	// "chat") is one of folder's. Nil: OwnsByList over Dispatch.
	Owns func(ctx context.Context, folder, kind, id string) bool
	// Feed delivers what changed; nil: nothing is pushed.
	Feed *Feed
	// Files serves the stage (b) methods (internal/remotefs); nil serves
	// none and lists none in hello.
	Files Files
	// Code makes the session's stage (c) service (language servers and
	// debugging, internal/remotecode) after hello; notify sends a
	// notification to the desktop. Nil serves none and lists none in hello.
	Code func(notify func(method string, params any)) CodeService
	// Clock is for tests.
	Clock Clock
}

// Session serves one connection.
type Session struct {
	cfg   Config
	clock Clock
	done  chan struct{}
	once  sync.Once

	mu       sync.Mutex
	hello    bool
	folders  []remoteproto.Folder
	inCall   int
	pending  remoteproto.Changed
	kick     chan struct{}
	confirms map[int]context.CancelFunc
	nextConf int
	code     CodeService
}

// New starts a session: it waits HelloWait for the desktop's hello.
func New(cfg Config) *Session {
	s := &Session{cfg: cfg, clock: cfg.Clock, done: make(chan struct{}), kick: make(chan struct{}, 1), confirms: map[int]context.CancelFunc{}}
	if s.clock == nil {
		s.clock = realClock{}
	}
	go s.helloDeadline()
	go s.pushLoop()
	return s
}

func (s *Session) helloDeadline() {
	select {
	case <-s.clock.After(remoteproto.HelloWait):
		s.mu.Lock()
		ok := s.hello
		s.mu.Unlock()
		if !ok {
			s.cfg.RPC.Close(errors.New("no hello"))
			s.hangup()
		}
	case <-s.done:
	}
}

func (s *Session) hangup() {
	if s.cfg.Hangup != nil {
		s.cfg.Hangup()
	}
}

// Close ends the session: a waiting ui.confirm is answered no.
func (s *Session) Close() {
	s.once.Do(func() {
		close(s.done)
		if s.cfg.Feed != nil {
			s.cfg.Feed.detach(s) // a no-op for a session that never said hello
		}
		s.mu.Lock()
		for _, cancel := range s.confirms {
			cancel()
		}
		code := s.code
		s.mu.Unlock()
		if code != nil {
			code.Close() // servers and adapters stop with their session
		}
	})
}

// Notify handles the desktop's notifications: it sends none of use.
func (s *Session) Notify(string, json.RawMessage) {}

// Request answers a request of the desktop.
func (s *Session) Request(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case remoteproto.MethodHello:
		return s.handleHello(params)
	case remoteproto.MethodCLI:
		return s.handleCLI(ctx, params)
	}
	if s.cfg.Files != nil && slices.Contains(remoteproto.Methods, method) {
		return s.handleFiles(ctx, method, params)
	}
	if remoteproto.IsCodeMethod(method) {
		return s.handleCode(ctx, method, params)
	}
	return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "method not found: %s", method)
}

func (s *Session) handleHello(params json.RawMessage) (any, error) {
	var p remoteproto.HelloParams
	if err := strictDecode(params, &p); err != nil {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "invalid hello: %v", err)
	}
	if err := remoteproto.CheckHello(p.Protocol, remoteproto.Protocol); err != nil {
		// Both sides name both versions; the desktop's sentence says which
		// side to update, from where it stands.
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "%s", remoteproto.MismatchText(p.Protocol, remoteproto.Protocol))
	}
	h := s.cfg.Hello()
	h.Protocol = remoteproto.Protocol
	h.Commands = slices.Clone(remoteproto.Commands)
	h.Methods = nil
	if s.cfg.Files != nil {
		h.Methods = slices.Clone(remoteproto.Methods)
	}
	s.mu.Lock()
	first := !s.hello
	if first && s.cfg.Code != nil && s.code == nil {
		select {
		case <-s.done: // closed meanwhile: no service
		default:
			s.code = s.cfg.Code(s.notifyCode)
		}
	}
	code := s.code
	s.hello, s.folders = true, slices.Clone(h.Folders)
	s.mu.Unlock()
	if code != nil {
		// Stage (c) methods the daemon serves; a half list would leave the
		// desktop with neither language features nor debugging, so a
		// service lists each half or none.
		for _, half := range [][]string{remoteproto.LSPMethods, remoteproto.DebugMethods} {
			if allServed(code, half) {
				h.Methods = append(h.Methods, half...)
			}
		}
	}
	// A session counts as open (and holds permission questions for its
	// desktop) once it has said hello, not while it is only connected.
	if first && s.cfg.Feed != nil {
		s.cfg.Feed.attach(s)
		select {
		case <-s.done: // closed meanwhile
			s.cfg.Feed.detach(s)
		default:
		}
	}
	slog.Info("remote session hello", "desktopVersion", redact.String(remoteproto.Cut(p.Version, 64)))
	return h, nil
}

func allServed(c CodeService, methods []string) bool {
	for _, m := range methods {
		if !c.Serves(m) {
			return false
		}
	}
	return true
}

// notifyCode sends a stage (c) service's notification to the desktop.
func (s *Session) notifyCode(method string, params any) {
	select {
	case <-s.done:
		return
	default:
	}
	if err := s.cfg.RPC.Notify(method, params); err != nil && !errors.Is(err, jsonrpc.ErrClosed) {
		slog.Debug("remote notification not sent", "method", method, "error", err)
	}
}

func (s *Session) handleCLI(ctx context.Context, params json.RawMessage) (any, error) {
	s.mu.Lock()
	hello, folders := s.hello, s.folders
	s.mu.Unlock()
	if !hello {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidRequest, "say hello first")
	}
	var p remoteproto.CLIParams
	if err := strictDecode(params, &p); err != nil {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "invalid request: %v", err)
	}
	if !slices.ContainsFunc(folders, func(f remoteproto.Folder) bool { return f.Path == p.Folder }) {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "not a folder of this daemon")
	}
	if err := remoteproto.Allowed(p.Args); err != nil {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "flint %s: %v", sanitizePath(p.Args), err)
	}
	if err := remoteproto.AllowedFiles(p.Args, p.Files); err != nil {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "flint %s: %v", sanitizePath(p.Args), err)
	}
	switch {
	case len(p.Args) > cli.MaxArgs:
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "more than %d words", cli.MaxArgs)
	case len(p.Files) > cli.MaxFiles:
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "more than %d files", cli.MaxFiles)
	}
	for _, a := range p.Args {
		if len(a) > cli.MaxText {
			return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "a word is longer than %d bytes", cli.MaxText)
		}
	}
	for _, f := range p.Files {
		if len(f) > cli.MaxText {
			return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "a file is longer than %d bytes", cli.MaxText)
		}
	}
	// A command on a run, task or chat runs only on one of the folder's: a
	// session is scoped to the folders of its hello.
	if kind, id := remoteproto.Owner(p.Args); kind != "" {
		owns := s.cfg.Owns
		if owns == nil {
			owns = OwnsByList(s.cfg.Dispatch, s.cfg.Who)
		}
		if !owns(ctx, p.Folder, kind, id) {
			return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "flint %s: that %s is not one of this folder's", sanitizePath(p.Args), kind)
		}
	}
	s.mu.Lock()
	s.inCall++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inCall--
		s.mu.Unlock()
	}()
	req := cli.Request{Args: p.Args, Cwd: p.Folder, Files: p.Files}
	env := cli.Env{Who: s.cfg.Who, Confirm: s.confirm}
	resp := s.cfg.Dispatch(ctx, req, env)
	slog.Info("remote command", "path", remoteproto.Path(p.Args), "id", redact.String(idOf(p.Args)), "exit", resp.Exit)
	return remoteproto.CLIResult{Stdout: resp.Stdout, Stderr: resp.Stderr, Exit: resp.Exit}, nil
}

// OwnsByList is Config.Owns from the daemon's own lists, read in the folder
// as the remote caller: a chat or a task is the folder's when its list
// there names it (chat list and task list are scoped to the folder), a run
// when run list names it with a directory in the folder.
func OwnsByList(dispatch func(context.Context, cli.Request, cli.Env) cli.Response, who func() cli.Caller) func(ctx context.Context, folder, kind, id string) bool {
	return func(ctx context.Context, folder, kind, id string) bool {
		var args []string
		switch kind {
		case "run":
			args = []string{"run", "list", "--json"}
		case "task":
			args = []string{"task", "list", "--json"}
		case "chat":
			args = []string{"chat", "list", "--json"}
		default:
			return false
		}
		resp := dispatch(ctx, cli.Request{Args: args, Cwd: folder}, cli.Env{Who: who})
		if resp.Exit != 0 {
			return false
		}
		var items []struct {
			ID  string `json:"id"`
			Dir string `json:"dir"`
		}
		if json.Unmarshal([]byte(resp.Stdout), &items) != nil {
			return false
		}
		for _, it := range items {
			if it.ID == id && (kind != "run" || it.Dir == folder || strings.HasPrefix(it.Dir, strings.TrimSuffix(folder, "/")+"/")) {
				return true
			}
		}
		return false
	}
}

// idOf is the first positional word after the command path when it looks
// like an id; never a text.
func idOf(args []string) string {
	if len(args) > 2 && remoteproto.ValidID(args[2]) {
		return args[2]
	}
	return ""
}

func sanitizePath(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return strings.ToValidUTF8(remoteproto.Cut(cli.Clean(strings.Join(args[:min(2, len(args))], " ")), 80), "")
}

// confirm asks the desktop's user (cli.Env.Confirm): only while a command of
// this session runs, waiting at most ConfirmWait, and no when the session
// ends or the command's context does.
func (s *Session) confirm(ctx context.Context, q cli.Question) bool {
	s.mu.Lock()
	if s.inCall == 0 {
		s.mu.Unlock()
		return false
	}
	cctx, cancel := context.WithCancel(ctx)
	s.nextConf++
	id := s.nextConf
	s.confirms[id] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.confirms, id)
		s.mu.Unlock()
		cancel()
	}()
	select {
	case <-s.done:
		return false
	default:
	}
	go func() {
		select {
		case <-s.clock.After(remoteproto.ConfirmWait):
			cancel()
		case <-cctx.Done():
		}
	}()
	var res remoteproto.ConfirmResult
	params := remoteproto.ClipConfirm(remoteproto.ConfirmParams{Title: cli.Clean(q.Title), Message: cli.Clean(q.Message), OK: cli.Clean(q.OK)})
	if err := s.cfg.RPC.Call(cctx, remoteproto.MethodConfirm, params, &res); err != nil {
		return false
	}
	return res.Yes && cctx.Err() == nil
}

// Publish adds c to what the next remote.changed says.
func (s *Session) publish(c remoteproto.Changed) {
	s.mu.Lock()
	s.pending = Merge(s.pending, c)
	s.mu.Unlock()
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// pushLoop sends the merged changes at most every ChangedEvery.
func (s *Session) pushLoop() {
	for {
		select {
		case <-s.kick:
		case <-s.done:
			return
		}
		s.mu.Lock()
		c := s.pending
		s.pending = remoteproto.Changed{}
		ready := s.hello
		s.mu.Unlock()
		if ready && !c.Empty() {
			if err := s.cfg.RPC.Notify(remoteproto.NotifyChanged, c); err != nil && !errors.Is(err, jsonrpc.ErrClosed) {
				slog.Debug("remote changed not sent", "error", err)
			}
		}
		select {
		case <-s.clock.After(remoteproto.ChangedEvery):
		case <-s.done:
			return
		}
	}
}

// Merge combines two Changed (remoteproto.Merge).
func Merge(a, b remoteproto.Changed) remoteproto.Changed { return remoteproto.Merge(a, b) }

func strictDecode(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("trailing data")
	}
	return nil
}

// Feed fans changes out to the open sessions, and says how many are open.
type Feed struct {
	mu       sync.Mutex
	sessions map[*Session]struct{}
	onCount  func(n int)
}

// NewFeed makes a Feed. onCount, if set, is called (outside any lock of the
// Feed's own) with the number of open sessions after each change.
func NewFeed(onCount func(n int)) *Feed {
	return &Feed{sessions: map[*Session]struct{}{}, onCount: onCount}
}

// Count is the number of open sessions.
func (f *Feed) Count() int {
	if f == nil {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}

// Publish tells every open session that c changed. A nil Feed does nothing.
func (f *Feed) Publish(c remoteproto.Changed) {
	if f == nil {
		return
	}
	f.mu.Lock()
	list := make([]*Session, 0, len(f.sessions))
	for s := range f.sessions {
		list = append(list, s)
	}
	f.mu.Unlock()
	for _, s := range list {
		s.publish(c)
	}
}

func (f *Feed) attach(s *Session) {
	f.mu.Lock()
	f.sessions[s] = struct{}{}
	n := len(f.sessions)
	f.mu.Unlock()
	if f.onCount != nil {
		f.onCount(n)
	}
}

func (f *Feed) detach(s *Session) {
	f.mu.Lock()
	_, was := f.sessions[s]
	delete(f.sessions, s)
	n := len(f.sessions)
	f.mu.Unlock()
	if was && f.onCount != nil {
		f.onCount(n)
	}
}
