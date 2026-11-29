// Package remotecode serves the language server and debugging methods of a
// remote workspace session (docs/design/remote-workspaces-code.md): the
// daemon side of stage (c). It drives a language server and a debug adapter
// in the session's folder with internal/lsp and internal/dap, under the
// remote's own settings and trust, and relays only typed, bounded results:
// every path that comes back from a server or adapter goes through Rel, and
// whatever it does not accept is dropped. It is pure (no package main) and
// has no state outside one session; Close stops everything it started.
package remotecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"flint/internal/dap"
	"flint/internal/jsonrpc"
	"flint/internal/lsp"
	"flint/internal/remoteproto"
)

// Clock is the service's time, replaced in tests.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Hooks are what a Languages implementation reports through.
type Hooks struct {
	// Diagnostics gets a server's diagnostics for an absolute path.
	Diagnostics func(path string, diags []lsp.Diagnostic)
	// Status gets a server's state changes.
	Status func(lsp.Status)
	// PreviewAllowed says which files a location's preview may be read from
	// (lsp.Manager.PreviewAllowed).
	PreviewAllowed func(path string) bool
}

// Languages is the language manager of one session: *lsp.Manager, with
// its hooks set by the factory.
type Languages interface {
	Open(root, path, text string) lsp.Status
	Change(path, text string)
	Saved(path string)
	Close(path string)
	Completion(ctx context.Context, path string, pos lsp.Position) (lsp.CompletionList, error)
	Hover(ctx context.Context, path string, pos lsp.Position) (string, error)
	Definition(ctx context.Context, path string, pos lsp.Position) ([]lsp.Location, error)
	References(ctx context.Context, path string, pos lsp.Position) ([]lsp.Location, error)
	Format(ctx context.Context, path string, tabSize int, insertSpaces bool) ([]lsp.TextEdit, error)
	// Retrust starts the servers Restricted Mode held back in root, after the
	// folder was trusted on the machine.
	Retrust(root string)
	StopUnused() int
	Shutdown()
}

// StartRequest is a debug start: the configuration of Folder by id, the
// breakpoints by absolute path, and where the console lines go.
type StartRequest struct {
	Folder      string
	ID          string
	Config      string
	Breakpoints map[string][]dap.SourceBreakpoint
	Out         func(category, text string)
}

// Debugger is the daemon's own knowledge of run configurations and how to
// debug them: its trust, settings and interpreters.
type Debugger interface {
	// Configs lists the folder's run configurations as the machine reads them.
	Configs(ctx context.Context, folder string) remoteproto.RunConfigsResult
	// Start starts debugging a configuration in mgr under req.ID and returns
	// the adapter's name. A refusal (Restricted Mode, an unknown or a
	// configuration that cannot be debugged) is the returned error.
	Start(ctx context.Context, mgr *dap.Manager, req StartRequest) (adapter string, err error)
}

// Config makes a Service.
type Config struct {
	// Notify sends a notification on the session's connection.
	Notify func(method string, params any)
	// Languages makes the session's language manager. Nil: no language
	// method is served.
	Languages func(Hooks) Languages
	// Debugger serves run.configs and dap.start. Nil: no debug method.
	Debugger Debugger
	// Clock is for tests.
	Clock Clock
}

// Error is an error with a JSON-RPC code of remoteproto (remotesession maps
// it to the reply).
type Error struct {
	Code int
	Msg  string
	Data any
}

func (e *Error) Error() string { return e.Msg }

// RPC is the code and data of the reply.
func (e *Error) RPC() (int, any) { return e.Code, e.Data }

func refused(format string, args ...any) *Error {
	return &Error{Code: remoteproto.CodeRefused, Msg: fmt.Sprintf(format, args...)}
}

func busy(format string, args ...any) *Error {
	return &Error{Code: remoteproto.CodeBusy, Msg: fmt.Sprintf(format, args...)}
}

type docKey struct{ folder, rel string }

type serverKey struct{ folder, language string }

// Service serves one session. Create it with New; Close stops what it
// started.
type Service struct {
	cfg   Config
	clock Clock
	langs Languages
	debug *dap.Manager
	done  chan struct{}

	mu      sync.Mutex
	closed  bool
	docs    map[docKey]string // the document's language
	byAbs   map[string]docKey
	servers map[serverKey]struct{}
	diags   map[docKey]*diagState
	tokens  float64
	refill  time.Time

	dmu   sync.Mutex // the debug session and its event numbering
	dsess *debugSession
	// startMu serializes dap.start: a second one stops the first.
	startMu sync.Mutex
}

// New makes a service for one session.
func New(cfg Config) *Service {
	s := &Service{
		cfg: cfg, clock: cfg.Clock, done: make(chan struct{}),
		docs: map[docKey]string{}, byAbs: map[string]docKey{}, servers: map[serverKey]struct{}{}, diags: map[docKey]*diagState{},
	}
	if s.clock == nil {
		s.clock = realClock{}
	}
	s.tokens, s.refill = remoteproto.CodeRate, s.clock.Now()
	if cfg.Languages != nil {
		s.langs = cfg.Languages(Hooks{Diagnostics: s.onDiagnostics, Status: s.onStatus, PreviewAllowed: s.previewAllowed})
	}
	if cfg.Debugger != nil {
		s.debug = dap.NewManager(sink{s})
	}
	return s
}

// Close stops every server and the debug session, and waits until they have
// exited. It is safe to call more than once.
func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.done)
	s.mu.Unlock()
	if s.debug != nil {
		s.debug.CloseAll()
	}
	if s.langs != nil {
		s.langs.Shutdown()
	}
}

func (s *Service) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// Serves reports whether method is one this service answers.
func (s *Service) Serves(method string) bool {
	switch {
	case slicesContains(remoteproto.LSPMethods, method):
		return s.langs != nil
	case slicesContains(remoteproto.DebugMethods, method):
		return s.debug != nil
	}
	return false
}

func slicesContains(list []string, m string) bool {
	for _, x := range list {
		if x == m {
			return true
		}
	}
	return false
}

// allow takes one request from the rate limit (CodeRate per second, burst as
// many). The methods that only keep state in step (lsp.change, saved, close,
// dap.stop) do not count: dropping one would leave the document or the
// session out of step.
func (s *Service) allow(method string) bool {
	switch method {
	case remoteproto.MethodLSPChange, remoteproto.MethodLSPSaved, remoteproto.MethodLSPClose, remoteproto.MethodDapStop:
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	if d := now.Sub(s.refill); d > 0 {
		s.tokens = min(float64(remoteproto.CodeRate), s.tokens+d.Seconds()*remoteproto.CodeRate)
		s.refill = now
	}
	if s.tokens < 1 {
		return false
	}
	s.tokens--
	return true
}

// bind decodes params strictly, checks the folder against hello and the
// params' shape.
func bind[T any](raw json.RawMessage, inFolder func(string) bool, folder func(T) string, check func(T) error) (T, error) {
	var p T
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "invalid request: %v", err)
	}
	if dec.More() {
		return p, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "invalid request: trailing data")
	}
	if folder != nil && !inFolder(folder(p)) {
		return p, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "not a folder of this daemon")
	}
	if check != nil {
		if err := check(p); err != nil {
			return p, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "invalid request: %v", err)
		}
	}
	return p, nil
}

// Call serves one stage (c) request: params are decoded strictly, the folder
// must be one of hello's (inFolder), the paths of a valid shape, and the
// session's rate limit holds. ctx is the request's, so a cancellation of the
// desktop cancels the server's request too.
func (s *Service) Call(ctx context.Context, method string, raw json.RawMessage, inFolder func(string) bool) (any, error) {
	if !s.Serves(method) {
		return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "method not found: %s", method)
	}
	if s.isClosed() {
		return nil, refused("the session is closed")
	}
	if !s.allow(method) {
		return nil, busy("too many requests: try again in a moment")
	}
	switch method {
	case remoteproto.MethodLSPOpen, remoteproto.MethodLSPChange:
		var probe struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &probe) == nil && len(probe.Text) > remoteproto.MaxEdit {
			return nil, &Error{Code: remoteproto.CodeTooLarge, Msg: "too large for a remote language server"}
		}
		p, err := bind(raw, inFolder, func(p remoteproto.DocText) string { return p.Folder }, remoteproto.DocText.Check)
		if err != nil {
			return nil, err
		}
		if method == remoteproto.MethodLSPOpen {
			return s.open(p)
		}
		return s.change(p)
	case remoteproto.MethodLSPSaved:
		p, err := bind(raw, inFolder, func(p remoteproto.DocRef) string { return p.Folder }, remoteproto.DocRef.Check)
		if err != nil {
			return nil, err
		}
		return s.saved(p)
	case remoteproto.MethodLSPClose:
		p, err := bind(raw, inFolder, func(p remoteproto.DocRef) string { return p.Folder }, remoteproto.DocRef.Check)
		if err != nil {
			return nil, err
		}
		return s.closeDoc(p)
	case remoteproto.MethodLSPCompletion, remoteproto.MethodLSPHover, remoteproto.MethodLSPDefinition, remoteproto.MethodLSPReferences:
		p, err := bind(raw, inFolder, func(p remoteproto.DocPos) string { return p.Folder }, remoteproto.DocPos.Check)
		if err != nil {
			return nil, err
		}
		return s.position(ctx, method, p)
	case remoteproto.MethodLSPFormat:
		p, err := bind(raw, inFolder, func(p remoteproto.FormatParams) string { return p.Folder }, remoteproto.FormatParams.Check)
		if err != nil {
			return nil, err
		}
		return s.format(ctx, p)
	}
	return s.callDebug(ctx, method, raw, inFolder)
}

// clean is text of the remote shown as text: control characters removed,
// cut at n bytes on a character boundary.
func clean(s string, n int) string { return remoteproto.Cut(remoteproto.CleanText(s), n) }

// failure maps an error of a server or an adapter: a cancellation or a
// timeout as such, anything else as a refusal with its sentence cleaned and
// bounded (these sentences are written for the user: install hints, the
// Restricted Mode reason).
func failure(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	msg := clean(machineTrustHint(err.Error()), remoteproto.MaxMessageText)
	slog.Debug("remote code request failed", "kind", errKind(err))
	return &Error{Code: remoteproto.CodeRefused, Msg: msg, Data: map[string]string{"reason": msg}}
}

func errKind(err error) string {
	switch {
	case errors.Is(err, lsp.ErrRestricted):
		return "restricted"
	case errors.Is(err, lsp.ErrNotInstalled):
		return "not installed"
	}
	return "error"
}

// UITrustHint is the desktop's way out of Restricted Mode (api_extension_tools.go
// builds its refusals from it).
const UITrustHint = "Run " + uiTrustTail

const uiTrustTail = "Trust Folder from the command palette (or click Trust Folder in the Restricted Mode banner)"

// machineTrustAction is what really trusts a folder on the machine: the
// desktop's Trust Folder trusts a local folder only.
const machineTrustAction = "trust the folder on this machine by starting its daemon with: flint daemon --trust <folder>"

// machineTrustHint swaps the desktop's Trust Folder advice, which would
// do nothing here, for the machine's own.
func machineTrustHint(msg string) string {
	msg = strings.ReplaceAll(msg, "Run "+uiTrustTail, strings.ToUpper(machineTrustAction[:1])+machineTrustAction[1:])
	return strings.ReplaceAll(msg, lsp.UITrustAction, machineTrustAction)
}
