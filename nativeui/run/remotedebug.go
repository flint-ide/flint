package run

import (
	"strings"

	"flint/internal/dap"
	"flint/nativeui/editor"
	"flint/nativeui/shell"
)

// Debugging on a remote machine (store/debug.ts debugRemoteConfiguration,
// remoteBackend; lib/debugTargets.ts; docs/design/remote-workspaces-code.md):
// the adapter runs on the machine and the session's requests go over the
// link, through RemoteWorkspaceAPI's Debug* methods. Its events arrive as
// the local debugger's (DebugEvent). Breakpoints of a machine's file are
// kept by its flint-remote:// address, next to the local ones; a session
// only ever gets those of its own kind (a local session local paths, a
// remote one the addresses of its machine and folder).

// RemoteTarget is the machine and folder a remote session runs in.
type RemoteTarget struct{ Machine, Folder string }

// RemoteAddress is a file of a machine's folder (lib/remoteUri.ts).
type RemoteAddress struct{ Machine, Folder, Path string }

// RemoteDebugger is RemoteWorkspaceAPI's debugger, with its signatures
// (DebugStart, DebugStop, DebugSetBreakpoints, DebugStep, DebugStack,
// DebugScopes, DebugVariables, DebugEvaluate), and the address rule of
// remote URIs. A Backend that also implements it gets remote debugging.
type RemoteDebugger interface {
	RemoteDebugStart(id, machine, folder, configID string, bps map[string][]dap.SourceBreakpoint) error
	RemoteDebugStop(id string) error
	RemoteSetBreakpoints(id, uri string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error)
	RemoteStep(id, action string, threadID int) error
	RemoteStackTrace(id string, threadID int) ([]dap.StackFrame, error)
	RemoteScopes(id string, frameID int) ([]dap.Scope, error)
	RemoteVariables(id string, ref int) ([]dap.Variable, error)
	RemoteEvaluate(id, expr string, frameID int) (dap.EvaluateResult, error)
	// ParseRemoteURI is the address of a canonical flint-remote:// URI
	// (toAddress); false for anything else.
	ParseRemoteURI(uri string) (RemoteAddress, bool)
}

// DebugRemoteRequest asks to debug a run configuration of a machine's
// folder (the Remote panel's Debug button). Label is the machine's name;
// Adapter is the configuration's debugger ("dlv", "debugpy", "js-debug").
type DebugRemoteRequest struct {
	Machine, Folder, Label string
	ConfigID, Name         string
	Adapter                string
}

// RemoteEditorOpened: a remote file tab made its editor; it gets the
// breakpoint column when a debugger handles the file (RemoteFileView.tsx).
type RemoteEditorOpened struct {
	URI    string
	Editor *editor.Editor
}

// RemoteEditorClosed: a remote file tab's editor went away.
type RemoteEditorClosed struct{ URI string }

// OpenRemoteFileRequest asks the remote area to show a file of a machine's
// folder at a 1-based line (a stack frame's source).
type OpenRemoteFileRequest struct {
	Machine, Folder, Path string
	Line                  int
}

// DebugActive is published when a debug session starts or stops being
// active (isDebugging): the Remote panel disables Debug meanwhile.
type DebugActive struct{ Active bool }

// RemoteFileKind is the remote area's file tab kind ("remote-file").
const RemoteFileKind = "remote-file"

// remoteScheme starts every remote address (REMOTE_SCHEME).
const remoteScheme = "flint-remote://"

func isRemoteURI(p string) bool { return strings.HasPrefix(strings.ToLower(p), remoteScheme) }

// parseRemote is the address of a remote URI; false without a remote
// debugger or for a URI that is not canonical.
func (a *Area) parseRemote(uri string) (RemoteAddress, bool) {
	if a.rd == nil || !isRemoteURI(uri) {
		return RemoteAddress{}, false
	}
	return a.rd.ParseRemoteURI(uri)
}

// belongs: breakpoints of p go to a session on target (breakpointsFor): a
// local session takes local absolute paths, a remote one the addresses of
// its own machine and folder.
func (a *Area) belongs(p string, target *RemoteTarget) bool {
	if isRemoteURI(p) {
		ad, ok := a.parseRemote(p)
		return ok && target != nil && ad.Machine == target.Machine && ad.Folder == target.Folder && ad.Path != ""
	}
	return target == nil && localAbsolute(p)
}

// syncTarget: a breakpoint toggled in p goes to the session now running.
func (a *Area) syncTarget(p string, s *debugSession) bool {
	if s == nil || s.status == statusEnded || s.status == statusStarting {
		return false
	}
	return a.belongs(p, s.remote)
}

// debugCalls are a session's requests: DebugAPI's for this computer's, the
// remote ones for a machine's (backendOf).
type debugCalls interface {
	stop(id string)
	setBreakpoints(id, path string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error)
	step(id, action string, thread int) error
	stackTrace(id string, thread int) ([]dap.StackFrame, error)
	scopes(id string, frame int) ([]dap.Scope, error)
	variables(id string, ref int) ([]dap.Variable, error)
	evaluate(id, expr string, frame int) (dap.EvaluateResult, error)
}

type localCalls struct{ b Backend }

func (c localCalls) stop(id string) { c.b.DebugStop(id) }
func (c localCalls) setBreakpoints(id, p string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error) {
	return c.b.SetBreakpoints(id, p, bps)
}
func (c localCalls) step(id, action string, t int) error { return c.b.Step(id, action, t) }
func (c localCalls) stackTrace(id string, t int) ([]dap.StackFrame, error) {
	return c.b.StackTrace(id, t)
}
func (c localCalls) scopes(id string, f int) ([]dap.Scope, error)       { return c.b.Scopes(id, f) }
func (c localCalls) variables(id string, r int) ([]dap.Variable, error) { return c.b.Variables(id, r) }
func (c localCalls) evaluate(id, e string, f int) (dap.EvaluateResult, error) {
	return c.b.Evaluate(id, e, f)
}

type remoteCalls struct{ r RemoteDebugger }

func (c remoteCalls) stop(id string) { _ = c.r.RemoteDebugStop(id) }
func (c remoteCalls) setBreakpoints(id, p string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error) {
	return c.r.RemoteSetBreakpoints(id, p, bps)
}
func (c remoteCalls) step(id, action string, t int) error { return c.r.RemoteStep(id, action, t) }
func (c remoteCalls) stackTrace(id string, t int) ([]dap.StackFrame, error) {
	return c.r.RemoteStackTrace(id, t)
}
func (c remoteCalls) scopes(id string, f int) ([]dap.Scope, error) { return c.r.RemoteScopes(id, f) }
func (c remoteCalls) variables(id string, r int) ([]dap.Variable, error) {
	return c.r.RemoteVariables(id, r)
}
func (c remoteCalls) evaluate(id, e string, f int) (dap.EvaluateResult, error) {
	return c.r.RemoteEvaluate(id, e, f)
}

// calls are the requests of session s.
func (a *Area) calls(s *debugSession) debugCalls {
	if s != nil && s.remote != nil && a.rd != nil {
		return remoteCalls{a.rd}
	}
	return localCalls{a.b}
}

// DebugTitle is the debug tab's title of a remote session (debugTitle).
func DebugTitle(name, machine string) string { return "Debug " + name + " on " + machine }

// DebugStartLine is the console's first line of a remote session
// (debugStartLine).
func DebugStartLine(name, machine, adapter string) string {
	if adapter == "debugpy" || adapter == "js-debug" {
		return "Starting " + name + " on " + machine + " with " + adapter + "…"
	}
	return "Building and starting " + name + " on " + machine + "…"
}

// DebugRemote debugs a run configuration of a machine's folder
// (debugRemoteConfiguration): the adapter runs on the machine.
func (a *Area) DebugRemote(r DebugRemoteRequest) {
	if a.rd == nil {
		a.s.Toast("Debugging on a machine is not available in this window", shell.ToastError)
		return
	}
	target := &RemoteTarget{Machine: r.Machine, Folder: r.Folder}
	var run func()
	run = func() {
		a.startDebugSession(DebugTitle(r.Name, r.Label), func(id string, bps map[string][]dap.SourceBreakpoint) error {
			return a.rd.RemoteDebugStart(id, r.Machine, r.Folder, r.ConfigID, bps)
		}, run, DebugStartLine(r.Name, r.Label, r.Adapter), target)
	}
	run()
}

// remoteEditorOpened gives a remote file's editor the breakpoint column
// when one of Flint's own debuggers handles the file.
func (a *Area) remoteEditorOpened(e RemoteEditorOpened) {
	ad, ok := a.parseRemote(e.URI)
	if !ok || e.Editor == nil || ad.Path == "" || BuiltinDebugger(ad.Path) == "" {
		return
	}
	a.attachBreakpoints(e.URI, e.Editor)
}

// remoteTabURI is the address of a remote file tab ("remote-file:<uri>").
func remoteTabURI(t *shell.Tab) string {
	if t == nil || t.Kind != RemoteFileKind {
		return ""
	}
	return strings.TrimPrefix(t.ID, RemoteFileKind+":")
}

// openFrameSource shows a frame's source (sourceOpener): a local path as a
// file tab, an address of the session's own machine and folder as a remote
// file tab, anything else not at all.
func (a *Area) openFrameSource(s *debugSession, f dap.StackFrame) {
	p := framePath(f)
	if p == "" {
		return
	}
	if isRemoteURI(p) {
		ad, ok := a.parseRemote(p)
		if ok && ad.Path != "" && s.remote != nil && ad.Machine == s.remote.Machine && ad.Folder == s.remote.Folder {
			a.s.Bus.Publish(OpenRemoteFileRequest{Machine: ad.Machine, Folder: ad.Folder, Path: ad.Path, Line: f.Line})
		}
		return
	}
	if localAbsolute(p) {
		a.openFile(p, f.Line)
	}
}

// publishActive tells whether a session is active, when that changed.
func (a *Area) publishActive() {
	active := a.isDebugging()
	if active == a.dbg.active {
		return
	}
	a.dbg.active = active
	a.s.Bus.Publish(DebugActive{Active: active})
}
