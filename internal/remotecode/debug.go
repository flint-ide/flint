package remotecode

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"flint/internal/dap"
	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
)

// debugSession is the session's one debug session: the events of the
// adapter, rebuilt from typed fields, numbered and bounded.
type debugSession struct {
	id, folder string
	seq        uint64
	endReason  string

	evStart  time.Time
	events   int
	outStart time.Time
	outBytes int
	outCut   bool
}

// sink is the dap.Manager's Events: it relays the adapter's events of the
// session's one debug session.
type sink struct{ s *Service }

func (k sink) Event(id string, e dap.Event) { k.s.onEvent(id, e) }
func (k sink) Ended(id string)              { k.s.onEnded(id) }

// emitLocked numbers and sends an event; s.dmu is held, so sequence order is
// send order.
func (s *Service) emitLocked(ds *debugSession, name string, body any) {
	ds.seq++
	ev, err := remoteproto.NewDebugEvent(ds.id, ds.seq, name, body).Clean()
	if err != nil {
		ds.seq--
		slog.Debug("remote debug event dropped", "event", "invalid")
		return
	}
	if s.isClosed() {
		return
	}
	s.cfg.Notify(remoteproto.NotifyDapEvent, ev)
}

func (s *Service) current(id string) *debugSession {
	if s.dsess != nil && s.dsess.id == id {
		return s.dsess
	}
	return nil
}

func (s *Service) onEvent(id string, e dap.Event) {
	if e.Name == "output" {
		var o dap.OutputEvent
		if json.Unmarshal(e.Body, &o) == nil && o.Category != "telemetry" {
			s.output(id, o.Category, o.Output)
		}
		return
	}
	name, body, ok := wireEvent(e)
	if !ok {
		return
	}
	s.dmu.Lock()
	defer s.dmu.Unlock()
	ds := s.current(id)
	if ds == nil {
		return
	}
	now := s.clock.Now()
	if ds.evStart.IsZero() || now.Sub(ds.evStart) >= time.Second {
		ds.evStart, ds.events = now, 0
	}
	if ds.events++; ds.events > remoteproto.MaxDebugEvents {
		if ds.endReason == "" {
			ds.endReason = "the debug adapter on the machine sent too many events"
			// A no-op while start is still waiting for the adapter: start
			// stops the session once the manager tracks it.
			go s.debug.Stop(id)
		}
		return
	}
	s.emitLocked(ds, name, body)
}

// wireEvent rebuilds an adapter's event from its typed fields; every other
// field and every event Flint does not use is dropped.
func wireEvent(e dap.Event) (string, any, bool) {
	switch e.Name {
	case "stopped":
		var b dap.StoppedEvent
		if json.Unmarshal(e.Body, &b) != nil {
			return "", nil, false
		}
		return remoteproto.EventStopped, remoteproto.StoppedBody{Reason: b.Reason, ThreadID: max(b.ThreadID, 0), AllThreadsStopped: b.AllThreadsStopped, Text: b.Text}, true
	case "continued":
		var b struct {
			ThreadID            int  `json:"threadId"`
			AllThreadsContinued bool `json:"allThreadsContinued"`
		}
		if json.Unmarshal(e.Body, &b) != nil {
			return "", nil, false
		}
		return remoteproto.EventContinued, remoteproto.ContinuedBody{ThreadID: max(b.ThreadID, 0), AllThreadsContinued: b.AllThreadsContinued}, true
	case "breakpoint":
		var b struct {
			Reason     string         `json:"reason"`
			Breakpoint dap.Breakpoint `json:"breakpoint"`
		}
		if json.Unmarshal(e.Body, &b) != nil {
			return "", nil, false
		}
		return remoteproto.EventBreakpoint, remoteproto.BreakpointBody{Reason: b.Reason, Breakpoint: wireBreakpoint(b.Breakpoint)}, true
	case "exited":
		var b struct {
			ExitCode int `json:"exitCode"`
		}
		if json.Unmarshal(e.Body, &b) != nil {
			return "", nil, false
		}
		return remoteproto.EventExited, remoteproto.ExitedBody{ExitCode: b.ExitCode}, true
	case "terminated":
		return remoteproto.EventTerminated, nil, true
	}
	return "", nil, false
}

func wireBreakpoint(b dap.Breakpoint) remoteproto.Breakpoint {
	return remoteproto.Breakpoint{ID: max(b.ID, 0), Verified: b.Verified, Line: max(b.Line, 0), Message: clean(b.Message, remoteproto.MaxCodeText)}
}

// output relays console text in chunks of at most MaxOutputChunk, at most
// MaxOutputRate bytes per second; past it the text is dropped, with one note
// per second.
func (s *Service) output(id, category, text string) {
	if text == "" {
		return
	}
	if !slices.Contains([]string{"console", "stdout", "stderr", "important"}, category) {
		category = "console"
	}
	s.dmu.Lock()
	defer s.dmu.Unlock()
	ds := s.current(id)
	if ds == nil {
		return
	}
	now := s.clock.Now()
	if ds.outStart.IsZero() || now.Sub(ds.outStart) >= time.Second {
		ds.outStart, ds.outBytes, ds.outCut = now, 0, false
	}
	for len(text) > 0 {
		chunk := remoteproto.Cut(text, remoteproto.MaxOutputChunk)
		if chunk == "" { // a chunk that cannot be cut at a boundary: invalid text
			return
		}
		text = text[len(chunk):]
		if ds.outBytes+len(chunk) > remoteproto.MaxOutputRate {
			if !ds.outCut {
				ds.outCut = true
				s.emitLocked(ds, remoteproto.EventOutput, remoteproto.OutputBody{Category: "console", Output: "[Flint: output cut on the machine, more than 1 MiB/s]\n"})
			}
			return
		}
		ds.outBytes += len(chunk)
		s.emitLocked(ds, remoteproto.EventOutput, remoteproto.OutputBody{Category: category, Output: chunk})
	}
}

func (s *Service) onEnded(id string) {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	ds := s.current(id)
	if ds == nil {
		return
	}
	s.emitLocked(ds, remoteproto.EventEnded, remoteproto.EndedBody{Reason: ds.endReason})
	s.dsess = nil
}

// callDebug serves the debugging methods.
func (s *Service) callDebug(ctx context.Context, method string, raw json.RawMessage, inFolder func(string) bool) (any, error) {
	switch method {
	case remoteproto.MethodRunConfigs:
		p, err := bind(raw, inFolder, func(p remoteproto.DocRef) string { return p.Folder }, func(p remoteproto.DocRef) error { return nil })
		if err != nil {
			return nil, err
		}
		res := s.cfg.Debugger.Configs(ctx, p.Folder)
		if res.Configs == nil {
			res.Configs = []remoteproto.RunConfig{}
		}
		return res, nil
	case remoteproto.MethodDapStart:
		p, err := bind(raw, inFolder, func(p remoteproto.DebugStartParams) string { return p.Folder }, remoteproto.DebugStartParams.Check)
		if err != nil {
			return nil, err
		}
		return s.start(ctx, p)
	case remoteproto.MethodDapStop:
		p, err := bind(raw, nil, nil, remoteproto.SessionParams.Check)
		if err != nil {
			return nil, err
		}
		s.dmu.Lock()
		known := s.current(p.Session) != nil
		s.dmu.Unlock()
		if known {
			s.debug.Stop(p.Session)
		}
		return struct{}{}, nil
	case remoteproto.MethodDapBreakpoint:
		p, err := bind(raw, inFolder, func(p remoteproto.BreakpointsParams) string { return p.Folder }, remoteproto.BreakpointsParams.Check)
		if err != nil {
			return nil, err
		}
		return s.setBreakpoints(ctx, p)
	case remoteproto.MethodDapStep:
		p, err := bind(raw, nil, nil, remoteproto.StepParams.Check)
		if err != nil {
			return nil, err
		}
		return struct{}{}, s.withSession(p.Session, func(ss *dap.Session) error {
			switch p.Action {
			case "continue":
				return ss.Continue(ctx, p.Thread)
			case "next":
				return ss.Next(ctx, p.Thread)
			case "stepIn":
				return ss.StepIn(ctx, p.Thread)
			case "stepOut":
				return ss.StepOut(ctx, p.Thread)
			}
			return ss.Pause(ctx, p.Thread)
		})
	case remoteproto.MethodDapThreads:
		p, err := bind(raw, nil, nil, remoteproto.SessionParams.Check)
		if err != nil {
			return nil, err
		}
		var res remoteproto.ThreadsResult
		err = s.withSession(p.Session, func(ss *dap.Session) error {
			ts, err := ss.Threads(ctx)
			for _, t := range ts {
				if len(res.Threads) < remoteproto.MaxThreads {
					res.Threads = append(res.Threads, remoteproto.Thread{ID: max(t.ID, 0), Name: clean(t.Name, remoteproto.MaxCodeText)})
				}
			}
			return err
		})
		if res.Threads == nil {
			res.Threads = []remoteproto.Thread{}
		}
		return res, err
	case remoteproto.MethodDapStack:
		p, err := bind(raw, nil, nil, remoteproto.ThreadParams.Check)
		if err != nil {
			return nil, err
		}
		return s.stack(ctx, p)
	case remoteproto.MethodDapScopes:
		p, err := bind(raw, nil, nil, remoteproto.FrameParams.Check)
		if err != nil {
			return nil, err
		}
		res := remoteproto.ScopesResult{Scopes: []remoteproto.Scope{}}
		err = s.withSession(p.Session, func(ss *dap.Session) error {
			scopes, err := ss.Scopes(ctx, p.Frame)
			for _, sc := range scopes {
				if len(res.Scopes) < remoteproto.MaxScopes {
					res.Scopes = append(res.Scopes, remoteproto.Scope{Name: clean(sc.Name, remoteproto.MaxCodeText), Ref: max(sc.VariablesReference, 0), Expensive: sc.Expensive})
				}
			}
			return err
		})
		return res, err
	case remoteproto.MethodDapVariables:
		p, err := bind(raw, nil, nil, remoteproto.RefParams.Check)
		if err != nil {
			return nil, err
		}
		res := remoteproto.VariablesResult{Variables: []remoteproto.Variable{}}
		err = s.withSession(p.Session, func(ss *dap.Session) error {
			vars, err := ss.Variables(ctx, p.Ref)
			for _, v := range vars {
				if len(res.Variables) >= remoteproto.MaxVariables {
					res.Truncated = true
					break
				}
				res.Variables = append(res.Variables, remoteproto.Variable{
					Name: clean(v.Name, remoteproto.MaxCodeText), Value: clean(v.Value, remoteproto.MaxCodeText), Type: clean(v.Type, remoteproto.MaxCodeText),
					EvaluateName: clean(v.EvaluateName, remoteproto.MaxCodeText), Ref: max(v.VariablesReference, 0),
				})
			}
			return err
		})
		return res, err
	case remoteproto.MethodDapEvaluate:
		p, err := bind(raw, nil, nil, remoteproto.EvaluateParams.Check)
		if err != nil {
			return nil, err
		}
		var res remoteproto.EvaluateResult
		err = s.withSession(p.Session, func(ss *dap.Session) error {
			r, err := ss.Evaluate(ctx, p.Expression, p.Frame)
			res = remoteproto.EvaluateResult{Result: clean(r.Result, remoteproto.MaxCodeText), Type: clean(r.Type, remoteproto.MaxCodeText), Ref: max(r.VariablesReference, 0)}
			return err
		})
		return res, err
	case remoteproto.MethodDapException:
		p, err := bind(raw, nil, nil, remoteproto.ThreadParams.Check)
		if err != nil {
			return nil, err
		}
		var res remoteproto.ExceptionResult
		err = s.withSession(p.Session, func(ss *dap.Session) error {
			r, err := ss.ExceptionInfo(ctx, p.Thread)
			res = remoteproto.ExceptionResult{ExceptionID: clean(r.ExceptionID, remoteproto.MaxCodeText), Description: clean(r.Description, remoteproto.MaxCodeText), BreakMode: clean(r.BreakMode, 64)}
			return err
		})
		return res, err
	}
	return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "method not found: %s", method)
}

// withSession runs fn on the session's debug session, refusing an id that is
// not it.
func (s *Service) withSession(id string, fn func(*dap.Session) error) error {
	s.dmu.Lock()
	known := s.current(id) != nil
	s.dmu.Unlock()
	if !known {
		return refused("no such debug session")
	}
	ss, err := s.debug.Get(id)
	if err != nil {
		return refused("no such debug session")
	}
	err = fn(ss)
	if errors.Is(err, dap.ErrClosed) {
		return refused("no such debug session")
	}
	return failure(err)
}

func (s *Service) start(ctx context.Context, p remoteproto.DebugStartParams) (any, error) {
	bps := map[string][]dap.SourceBreakpoint{}
	for rel, lines := range p.Breakpoints {
		abs, err := Abs(p.Folder, rel)
		if err != nil {
			return nil, refused("%v", err)
		}
		for _, l := range lines {
			bps[abs] = append(bps[abs], dap.SourceBreakpoint{Line: l.Line})
		}
	}
	s.startMu.Lock()
	defer s.startMu.Unlock()
	// One debug session at a time: a second start stops the first.
	s.dmu.Lock()
	old := s.dsess
	s.dmu.Unlock()
	if old != nil {
		s.debug.Stop(old.id)
		s.waitEnded(ctx, old.id)
	}
	ds := &debugSession{id: p.Session, folder: p.Folder}
	s.dmu.Lock()
	s.dsess = ds
	s.dmu.Unlock()
	out := func(category, text string) { s.output(p.Session, category, text) }
	adapter, err := s.cfg.Debugger.Start(ctx, s.debug, StartRequest{Folder: p.Folder, ID: p.Session, Config: p.Config, Breakpoints: bps, Out: out})
	if err != nil {
		s.dmu.Lock()
		if s.dsess == ds {
			s.dsess = nil
		}
		s.dmu.Unlock()
		return nil, failure(err)
	}
	if s.isClosed() {
		// The session closed while the adapter was starting: CloseAll found
		// nothing to stop, so stop it here.
		s.debug.Stop(p.Session)
		s.dmu.Lock()
		if s.dsess == ds {
			s.dsess = nil
		}
		s.dmu.Unlock()
		return nil, refused("the session is closed")
	}
	// An adapter can flood right after launch, while the manager does not
	// track the session yet: the Stop that onEvent started then found nothing
	// to stop. The manager tracks it now, so stop it here; an end reason set
	// from now on starts a Stop that finds it.
	s.dmu.Lock()
	flooded := s.dsess == ds && ds.endReason != ""
	s.dmu.Unlock()
	if flooded {
		s.debug.Stop(p.Session)
	}
	slog.Info("remote debug started", "adapter", adapter)
	return remoteproto.DebugStartResult{Adapter: adapter}, nil
}

// waitEnded waits (briefly) until the session id has ended.
func (s *Service) waitEnded(ctx context.Context, id string) {
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		s.dmu.Lock()
		gone := s.current(id) == nil
		s.dmu.Unlock()
		if gone {
			return
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-deadline.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) setBreakpoints(ctx context.Context, p remoteproto.BreakpointsParams) (any, error) {
	abs, err := Abs(p.Folder, p.Path)
	if err != nil {
		return nil, refused("%v", err)
	}
	s.dmu.Lock()
	ds := s.current(p.Session)
	same := ds != nil && ds.folder == p.Folder
	s.dmu.Unlock()
	if !same {
		return nil, refused("no such debug session")
	}
	bps := make([]dap.SourceBreakpoint, 0, len(p.Breakpoints))
	for _, l := range p.Breakpoints {
		bps = append(bps, dap.SourceBreakpoint{Line: l.Line})
	}
	res := remoteproto.BreakpointsResult{Breakpoints: []remoteproto.Breakpoint{}}
	err = s.withSession(p.Session, func(ss *dap.Session) error {
		got, err := ss.SetBreakpoints(ctx, abs, bps)
		for _, b := range got {
			if len(res.Breakpoints) < remoteproto.MaxBreakpointLines {
				res.Breakpoints = append(res.Breakpoints, wireBreakpoint(b))
			}
		}
		return err
	})
	return res, err
}

// stack lists a thread's frames; a frame whose source is outside the
// session's folder (or has none) keeps its name and line and loses its path.
func (s *Service) stack(ctx context.Context, p remoteproto.ThreadParams) (any, error) {
	s.dmu.Lock()
	ds := s.current(p.Session)
	folder := ""
	if ds != nil {
		folder = ds.folder
	}
	s.dmu.Unlock()
	res := remoteproto.StackResult{Frames: []remoteproto.Frame{}}
	err := s.withSession(p.Session, func(ss *dap.Session) error {
		frames, err := ss.StackTrace(ctx, p.Thread, remoteproto.MaxFrames)
		for _, f := range frames {
			if len(res.Frames) >= remoteproto.MaxFrames {
				break
			}
			w := remoteproto.Frame{ID: max(f.ID, 0), Name: clean(f.Name, remoteproto.MaxCodeText), Line: max(f.Line, 0), Column: max(f.Column, 0)}
			if f.Source != nil && f.Source.Path != "" {
				if rel, ok := Rel(folder, f.Source.Path); ok {
					w.Path = rel
				}
			}
			res.Frames = append(res.Frames, w)
		}
		return err
	})
	return res, err
}
