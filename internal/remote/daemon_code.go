package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"flint/internal/remoteproto"
)

// Stage (c) on the desktop's side of the link (docs/design/remote-workspaces-
// code.md): requests for language servers and debugging, the notifications
// that come back, and the bounds the desktop keeps whatever the remote sends.

// ErrNoCode: the daemon does not list the stage (c) methods in hello.
var ErrNoCode = errors.New("Flint on the machine is too old for language servers and debugging: update it")

// Why a debug session ended without the daemon saying so (Reason of the
// synthetic "ended" event).
const (
	ReasonDropped = "dropped" // the connection was lost
	ReasonClosed  = "closed"  // the workspace was closed here
	ReasonFlood   = "flood"   // the adapter sent too many events
)

// LanguageEvent is a language server notification, or the link dropping.
type LanguageEvent struct {
	Diagnostics  *remoteproto.DiagnosticsNotice
	Status       *remoteproto.StatusNotice
	Disconnected bool
}

// HasLanguages reports a connected link whose daemon serves every language
// server method.
func (l *DaemonLink) HasLanguages() bool {
	h, ok := l.Hello()
	return ok && h.HasLanguages()
}

// HasDebug reports a connected link whose daemon serves every debugging
// method.
func (l *DaemonLink) HasDebug() bool {
	h, ok := l.Hello()
	return ok && h.HasDebug()
}

// codeConn is the connected link's connection for method, or why there is
// none.
func (l *DaemonLink) codeConn(method string) (*daemonConn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.closed:
		return nil, ErrClosed
	case l.cur == nil:
		return nil, l.notConnectedLocked()
	}
	need := remoteproto.LSPMethods
	if slices.Contains(remoteproto.DebugMethods, method) {
		need = remoteproto.DebugMethods
	}
	if !slices.ContainsFunc(need, func(m string) bool { return m == method }) || !hasAll(l.hello.Methods, need) {
		return nil, ErrNoCode
	}
	return l.cur, nil
}

func hasAll(have, need []string) bool {
	for _, m := range need {
		if !slices.Contains(have, m) {
			return false
		}
	}
	return true
}

// CodeRequest runs one stage (c) method and decodes its reply into result.
// It is never interactive, but it is long: it holds one of the MaxInFlight-2
// places it shares with the interactive calls (so a save or a read always has
// room), waits at most the
// method's limit (remoteproto.MethodWait) and cannot be the subject of a
// ui.confirm. Cancelling ctx cancels the request on the machine. A refusal of
// the daemon is a *remoteproto.Refusal; a link that is down is
// ErrNotConnected. The caller checks the reply.
func (l *DaemonLink) CodeRequest(ctx context.Context, method string, params, result any) error {
	if !remoteproto.IsCodeMethod(method) {
		return fmt.Errorf("not a request of the remote protocol: %s", method)
	}
	dc, err := l.codeConn(method)
	if err != nil {
		return err
	}
	release, err := l.acquire(ctx, dc, true)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, remoteproto.MethodWait(method)+5*time.Second)
	defer cancel()
	return mapCallError(dc, dc.rpc.Call(ctx, method, params, result))
}

// onLanguage routes lsp.diagnostics and lsp.status, on the reading
// goroutine: decoded, checked and bounded, or dropped.
func (l *DaemonLink) onLanguage(method string, params json.RawMessage) {
	if l.cfg.OnLanguage == nil {
		return
	}
	switch method {
	case remoteproto.NotifyDiagnostics:
		var n remoteproto.DiagnosticsNotice
		if json.Unmarshal(params, &n) != nil || n.Check() != nil || !l.knownFolder(n.Folder) {
			slog.Debug("remote notification dropped", "method", method)
			return
		}
		l.queueLanguage(LanguageEvent{Diagnostics: &n})
	case remoteproto.NotifyLSPStatus:
		var n remoteproto.StatusNotice
		if json.Unmarshal(params, &n) != nil || n.Check() != nil || !l.knownFolder(n.Folder) {
			slog.Debug("remote notification dropped", "method", method)
			return
		}
		l.queueLanguage(LanguageEvent{Status: &n})
	}
}

// Bounds of the language notice coalescer: one entry per document and per
// language, so a hostile daemon cannot grow it without limit.
const (
	languageEvery   = 200 * time.Millisecond // the daemon's own throttle, kept here too
	maxPendingDiags = 1000
	maxPendingLangs = 64
)

// langQueue holds what arrived since the last emit: the latest diagnostics
// per document and the latest status per language.
type langQueue struct {
	last   time.Time
	timer  *time.Timer
	diags  map[string]*remoteproto.DiagnosticsNotice
	status map[string]*remoteproto.StatusNotice
}

// queueLanguage emits ev at once when nothing was emitted for languageEvery,
// else keeps it (replacing an older notice for the same document or
// language) and emits what is kept on the trailing edge, so a daemon that
// skips its own throttle cannot make the desktop do more than one batch per
// languageEvery.
func (l *DaemonLink) queueLanguage(ev LanguageEvent) {
	now := l.cfg.Clock.Now()
	l.langMu.Lock()
	q := &l.lang
	if q.timer == nil && (q.last.IsZero() || now.Sub(q.last) >= languageEvery) {
		q.last = now
		l.langMu.Unlock()
		l.cfg.OnLanguage(ev)
		return
	}
	switch {
	case ev.Diagnostics != nil:
		k := ev.Diagnostics.Folder + "\x00" + ev.Diagnostics.Path
		if _, ok := q.diags[k]; ok || len(q.diags) < maxPendingDiags {
			if q.diags == nil {
				q.diags = map[string]*remoteproto.DiagnosticsNotice{}
			}
			q.diags[k] = ev.Diagnostics
		}
	case ev.Status != nil:
		k := ev.Status.Folder + "\x00" + ev.Status.Language
		if _, ok := q.status[k]; ok || len(q.status) < maxPendingLangs {
			if q.status == nil {
				q.status = map[string]*remoteproto.StatusNotice{}
			}
			q.status[k] = ev.Status
		}
	}
	if q.timer == nil {
		q.timer = time.AfterFunc(max(languageEvery-now.Sub(q.last), time.Millisecond), l.flushLanguage)
	}
	l.langMu.Unlock()
}

// flushLanguage emits the kept notices.
func (l *DaemonLink) flushLanguage() {
	l.langMu.Lock()
	q := &l.lang
	diags, status := q.diags, q.status
	q.diags, q.status, q.timer = nil, nil, nil
	q.last = l.cfg.Clock.Now()
	l.langMu.Unlock()
	for _, n := range diags {
		l.cfg.OnLanguage(LanguageEvent{Diagnostics: n})
	}
	for _, n := range status {
		l.cfg.OnLanguage(LanguageEvent{Status: n})
	}
}

// dropLanguage forgets what is kept (the link dropped).
func (l *DaemonLink) dropLanguage() {
	l.langMu.Lock()
	defer l.langMu.Unlock()
	if l.lang.timer != nil {
		l.lang.timer.Stop()
	}
	l.lang = langQueue{}
}

func (l *DaemonLink) knownFolder(folder string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.hello.Folders, func(f remoteproto.Folder) bool { return f.Path == folder })
}

// debugReg is a registered debug session: its handler and the desktop's own
// bounds on what the remote sends for it.
type debugReg struct {
	fn       func(remoteproto.DebugEvent)
	evStart  time.Time
	events   int
	outStart time.Time
	outBytes int
	outCut   bool
	ended    bool
}

// RegisterDebug routes the dap.event notifications of debug session id to
// fn, checked and bounded, until the session ends (the daemon's "ended", a
// flood, or the link dropping, each delivered as an "ended" event) or the
// returned func is called. fn runs on the reading goroutine and must not
// block. An id that is registered already is refused.
func (l *DaemonLink) RegisterDebug(id string, fn func(remoteproto.DebugEvent)) (func(), error) {
	if !remoteproto.ValidID(id) {
		return nil, errors.New("invalid debug session id")
	}
	l.debugMu.Lock()
	defer l.debugMu.Unlock()
	if l.debugs[id] != nil {
		return nil, errors.New("that debug session is registered already")
	}
	r := &debugReg{fn: fn}
	l.debugs[id] = r
	return func() {
		l.debugMu.Lock()
		if l.debugs[id] == r {
			delete(l.debugs, id)
		}
		l.debugMu.Unlock()
	}, nil
}

// onDebugEvent routes a dap.event: rebuilt from its typed fields, dropped
// when it names an unknown session, does not decode or is not an event Flint
// uses. Past remoteproto.MaxDebugEvents a second the session is ended here
// and stopped on the machine; output is cut at remoteproto.MaxOutputRate.
func (l *DaemonLink) onDebugEvent(params json.RawMessage) {
	var raw remoteproto.DebugEvent
	if json.Unmarshal(params, &raw) != nil {
		slog.Debug("remote notification dropped", "method", remoteproto.NotifyDapEvent)
		return
	}
	ev, err := raw.Clean()
	if err != nil {
		slog.Debug("remote notification dropped", "method", remoteproto.NotifyDapEvent, "why", "invalid event")
		return
	}
	now := l.cfg.Clock.Now()
	l.debugMu.Lock()
	r := l.debugs[ev.Session]
	if r == nil || r.ended {
		l.debugMu.Unlock()
		return
	}
	var stop bool
	if ev.Name == remoteproto.EventOutput {
		var b remoteproto.OutputBody
		_ = json.Unmarshal(ev.Body, &b)
		if r.outStart.IsZero() || now.Sub(r.outStart) >= time.Second {
			r.outStart, r.outBytes, r.outCut = now, 0, false
		}
		if r.outBytes+len(b.Output) > remoteproto.MaxOutputRate {
			l.debugMu.Unlock()
			return
		}
		r.outBytes += len(b.Output)
	} else {
		if r.evStart.IsZero() || now.Sub(r.evStart) >= time.Second {
			r.evStart, r.events = now, 0
		}
		if r.events++; r.events > remoteproto.MaxDebugEvents {
			stop = true
			r.ended = true
			delete(l.debugs, ev.Session)
		}
	}
	if ev.Name == remoteproto.EventEnded {
		r.ended = true
		delete(l.debugs, ev.Session)
	}
	fn := r.fn
	l.debugMu.Unlock()
	if stop {
		fn(remoteproto.NewDebugEvent(ev.Session, ev.Seq+1, remoteproto.EventEnded, remoteproto.EndedBody{Reason: ReasonFlood}))
		go l.stopDebug(ev.Session)
		return
	}
	fn(ev)
}

// stopDebug asks the daemon to stop a session it flooded the desktop with.
func (l *DaemonLink) stopDebug(id string) {
	ctx, cancel := context.WithTimeout(l.ctx, 10*time.Second)
	defer cancel()
	_ = l.CodeRequest(ctx, remoteproto.MethodDapStop, remoteproto.SessionParams{Session: id}, &struct{}{})
}

// linkLost ends every registered debug session (the desktop's own "ended",
// with the reason) and tells the language handler that the link is down.
func (l *DaemonLink) linkLost(reason string) {
	l.debugMu.Lock()
	regs := l.debugs
	l.debugs = map[string]*debugReg{}
	l.debugMu.Unlock()
	for id, r := range regs {
		if !r.ended {
			r.fn(remoteproto.NewDebugEvent(id, 1<<62, remoteproto.EventEnded, remoteproto.EndedBody{Reason: reason}))
		}
	}
	l.dropLanguage()
	if l.cfg.OnLanguage != nil {
		l.cfg.OnLanguage(LanguageEvent{Disconnected: true})
	}
}
