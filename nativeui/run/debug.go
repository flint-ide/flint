package run

import (
	"encoding/json"
	sess "flint/nativeui/session"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"flint/internal/dap"
	"flint/internal/runconfig"
	"flint/internal/testrun"
	"flint/nativeui/editor"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// Debug session states (DebugStatus).
const (
	statusStarting = "starting"
	statusRunning  = "running"
	statusPaused   = "paused"
	statusEnded    = "ended"
)

// outputLimit is how much of the debug console is kept (OUTPUT_LIMIT).
const outputLimit = 100_000

// debugSession is the one debug session (store/debug.ts DebugSession).
type debugSession struct {
	id     string // a restart gets a new id so late events are dropped
	title  string
	status string
	// Why it stopped and the adapter's note.
	stopReason, stopText string
	threadID             int
	frames               []dap.StackFrame
	frameID              int
	scopes               []dap.Scope
	vars                 map[int][]dap.Variable
	expanded             map[int]bool
	restart              func()
	// remote is set for a session on a machine: its requests go over the link.
	remote *RemoteTarget
}

type debugState struct {
	breakpoints BreakpointMap
	session     *debugSession
	// output is the console: program output, adapter messages and
	// evaluations; outputGen changes with it.
	output    string
	outputGen int
	view      *debugView
	// active is the last DebugActive published.
	active bool
}

func (a *Area) isDebugging() bool {
	s := a.dbg.session
	return s != nil && (s.status == statusRunning || s.status == statusPaused || s.status == statusStarting)
}

func (a *Area) isPaused() bool { return a.dbg.session != nil && a.dbg.session.status == statusPaused }

// DebugStatus is the session's state, "" without one (for tests).
func (a *Area) DebugStatus() string {
	if a.dbg.session == nil {
		return ""
	}
	return a.dbg.session.status
}

// DebugOutput is the debug console's text.
func (a *Area) DebugOutput() string { return a.dbg.output }

// Breakpoints are the breakpoints by file (1-based lines).
func (a *Area) Breakpoints() BreakpointMap { return a.dbg.breakpoints }

// PausedAt is where the paused program is (pausedAt).
func (a *Area) PausedAt() (string, int, bool) {
	s := a.dbg.session
	if s == nil || s.status != statusPaused {
		return "", 0, false
	}
	for _, f := range s.frames {
		if f.ID == s.frameID {
			return framePath(f), f.Line, framePath(f) != ""
		}
	}
	if len(s.frames) > 0 {
		f := s.frames[0]
		return framePath(f), f.Line, framePath(f) != ""
	}
	return "", 0, false
}

func framePath(f dap.StackFrame) string {
	if f.Source == nil {
		return ""
	}
	return f.Source.Path
}

var winAbs = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// localAbsolute: an absolute local path on any OS (lib/debugTargets.ts).
// Remote addresses (flint-remote://) are not, which keeps them out.
func localAbsolute(p string) bool {
	return !strings.Contains(p, "\x00") && (strings.HasPrefix(p, "/") || winAbs.MatchString(p) || strings.HasPrefix(p, `\\`))
}

// ---------- breakpoints ----------

// ToggleBreakpoint adds or removes a breakpoint on a 1-based line.
func (a *Area) ToggleBreakpoint(p string, line int) {
	a.dbg.breakpoints = ToggleLine(a.dbg.breakpoints, p, line)
	a.breakpointsChanged()
	a.syncBreakpoints(p)
}

// MoveBreakpoints: edits moved a file's breakpoints (moveBreakpoints).
func (a *Area) MoveBreakpoints(p string, lines []int) {
	next := WithLines(a.dbg.breakpoints, p, lines)
	if equalMaps(next, a.dbg.breakpoints) {
		return
	}
	a.dbg.breakpoints = next
	a.breakpointsChanged()
	a.syncBreakpoints(p)
}

func equalMaps(x, y BreakpointMap) bool {
	if len(x) != len(y) {
		return false
	}
	for k, v := range x {
		if !slices.Equal(v, y[k]) {
			return false
		}
	}
	return true
}

// SetAllBreakpoints replaces every breakpoint (Remove All Breakpoints).
func (a *Area) SetAllBreakpoints(m BreakpointMap) {
	a.dbg.breakpoints = m
	a.breakpointsChanged()
}

// ToggleBreakpointAtCursor toggles the cursor line's breakpoint (⌘F8).
func (a *Area) ToggleBreakpointAtCursor() {
	p := a.activeFile()
	if p == "" {
		// A remote file's breakpoints are kept by its address.
		if t, ok := a.s.Tab(a.s.ActiveTab()); ok {
			p = remoteTabURI(t)
		}
	}
	ed := a.editors[p]
	if p == "" || ed == nil {
		return
	}
	a.ToggleBreakpoint(p, ed.Doc().PrimaryCursor().Head.Line+1)
}

// syncBreakpoints sends a file's breakpoints to the running session.
func (a *Area) syncBreakpoints(p string) {
	s := a.dbg.session
	// Only to a session of the file's own kind (a local file's to a local
	// session, a machine's to its own).
	if !a.syncTarget(p, s) {
		return
	}
	id, calls := s.id, a.calls(s)
	bps := sourceBreakpoints(a.dbg.breakpoints[p])
	shell.Go(a.s, func() ([]dap.Breakpoint, error) { return calls.setBreakpoints(id, p, bps) }, func(_ []dap.Breakpoint, err error) {
		if err != nil {
			a.s.Toast("Breakpoint: "+err.Error(), shell.ToastError)
		}
	})
}

func sourceBreakpoints(lines []int) []dap.SourceBreakpoint {
	out := make([]dap.SourceBreakpoint, len(lines))
	for i, l := range lines {
		out[i] = dap.SourceBreakpoint{Line: l}
	}
	return out
}

// launchBreakpoints are the breakpoints a session starts with: a local one
// gets the local files', a remote one its own machine and folder's.
func (a *Area) launchBreakpoints(target *RemoteTarget) map[string][]dap.SourceBreakpoint {
	out := map[string][]dap.SourceBreakpoint{}
	for p, lines := range a.dbg.breakpoints {
		if a.belongs(p, target) {
			out[p] = sourceBreakpoints(lines)
		}
	}
	return out
}

// editorOpened gives a file editor its breakpoint column, when a debugger
// handles the file (lib/breakpointGutter.ts, set up in FileView.tsx).
func (a *Area) editorOpened(e files.EditorOpened) {
	if !CanSetBreakpoints(e.Path) || e.Editor == nil {
		return
	}
	a.attachBreakpoints(e.Path, e.Editor)
}

// attachBreakpoints gives editor ed of p (a path or a remote address) the
// breakpoint column and keeps it in step.
func (a *Area) attachBreakpoints(p string, ed *editor.Editor) {
	a.editors[p] = ed
	ed.SetBreakpointColumn(true)
	ed.Hooks.ToggleBreakpoint = func(l int) { a.ToggleBreakpoint(p, l+1) }
	ed.Hooks.BreakpointsMoved = func(lines []int) {
		ls := make([]int, len(lines))
		for i, l := range lines {
			ls[i] = l + 1
		}
		a.MoveBreakpoints(p, ls)
	}
	a.pushEditor(p)
}

// pushEditor mirrors the breakpoints and the paused line into p's editor.
func (a *Area) pushEditor(p string) {
	ed := a.editors[p]
	if ed == nil {
		return
	}
	lines := a.dbg.breakpoints[p]
	zero := make([]int, len(lines))
	for i, l := range lines {
		zero[i] = l - 1
	}
	ed.SetBreakpoints(zero)
	paused := -1
	if at, line, ok := a.PausedAt(); ok && at == p {
		paused = line - 1
	}
	ed.SetPausedLine(paused)
}

func (a *Area) breakpointsChanged() {
	for p := range a.editors {
		a.pushEditor(p)
	}
	a.s.Bus.Publish(sess.Changed{})
	a.s.Invalidate()
}

// ---------- sessions ----------

// canDebug: the configuration debugs (canDebug); before its capabilities
// load, its type decides.
func (a *Area) canDebug(c runconfig.Config) bool {
	if caps, ok := a.capabilities(c.ID); ok {
		return caps.Debug
	}
	return DebuggableType(c.Type)
}

// DebugSelected debugs the selected configuration (⌃D).
func (a *Area) DebugSelected() {
	c, ok := a.Selected()
	if !ok {
		a.s.Toast("Select a Go, Python, npm or node run configuration to debug", shell.ToastInfo)
		return
	}
	a.DebugConfiguration(c, a.root)
}

// DebugConfiguration debugs c of root.
func (a *Area) DebugConfiguration(c runconfig.Config, root string) {
	if root == "" {
		return
	}
	if !a.canDebug(c) {
		a.s.Toast(NotDebuggable(c.Name), shell.ToastInfo)
		return
	}
	dbg := ""
	if caps, ok := a.capabilities(c.ID); ok {
		dbg = caps.Debugger
	}
	if dbg == "" {
		dbg = FormDebugger(c.Type, "", "")
	}
	var run func()
	run = func() {
		a.startDebug("Debug "+c.Name, func(id string, bps map[string][]dap.SourceBreakpoint) error {
			return a.b.DebugStart(id, root, c, bps)
		}, run, StartLine(c.Name, dbg))
	}
	run()
}

// DebugTests debugs Go tests of the package in dir (all, or the named).
func (a *Area) DebugTests(dir string, tests []string, title string) {
	var run func()
	run = func() {
		a.startDebug("Debug "+title, func(id string, bps map[string][]dap.SourceBreakpoint) error {
			return a.b.DebugStartTest(id, dir, tests, bps)
		}, run, "")
	}
	run()
}

// DebugTestAt debugs one Go test.
func (a *Area) DebugTestAt(p, name string) { a.DebugTests(path.Dir(p), []string{name}, name) }

// DebugJSTests debugs JavaScript tests of a file with js-debug.
func (a *Area) DebugJSTests(p string, tests []string) {
	root := shell.RootOf(a.s.Workspace().Roots, p)
	if root == "" {
		root = a.s.Workspace().Root()
	}
	title := path.Base(p)
	if len(tests) == 1 {
		title = tests[0]
	}
	if root == "" {
		a.s.Toast("Can't debug "+title+": it isn't inside an open folder. Open its folder, then try again.", shell.ToastInfo)
		return
	}
	var run func()
	run = func() {
		a.startDebug("Debug "+title, func(id string, bps map[string][]dap.SourceBreakpoint) error {
			return a.b.DebugStartJSTest(id, root, p, tests, bps)
		}, run, StartLine(title, "js-debug"))
	}
	run()
}

// DebugTestsInFile debugs a file's tests: Go's top-level tests (the
// package when none are found), or a JavaScript test file.
func (a *Area) DebugTestsInFile(p string) {
	if TestLang(p) == testrun.LangJS {
		a.DebugJSTests(p, nil)
		return
	}
	content := ""
	if ed := a.editors[p]; ed != nil {
		content = ed.Text()
	}
	shell.Go(a.s, func() ([]testrun.Mark, error) { return a.b.TestMarks(p, content), nil }, func(marks []testrun.Mark, _ error) {
		var names []string
		for _, m := range marks {
			if m.Kind == "test" {
				names = append(names, m.Name)
			}
		}
		a.DebugTests(path.Dir(p), names, path.Base(p))
	})
}

// DebugTestMark debugs a test marker: the test, or the file's tests.
func (a *Area) DebugTestMark(p string, m testrun.Mark) {
	if TestLang(p) == testrun.LangJS {
		var tests []string
		if m.Kind != "file" && m.Name != "" {
			tests = []string{m.Name}
		}
		a.DebugJSTests(p, tests)
		return
	}
	if m.Kind == "file" {
		a.DebugTestsInFile(p)
	} else {
		a.DebugTestAt(p, m.Name)
	}
}

// DebugFile debugs a Python, JavaScript or TypeScript file.
func (a *Area) DebugFile(p string) {
	root := shell.RootOf(a.s.Workspace().Roots, p)
	if root == "" {
		a.s.Toast("Can't debug "+path.Base(p)+": it isn't inside an open folder. Open its folder, then try again.", shell.ToastInfo)
		return
	}
	label := "the debugger"
	if l, ok := DebuggerLabels[BuiltinDebugger(p)]; ok {
		label = l
	}
	var run func()
	run = func() {
		a.startDebug("Debug "+path.Base(p), func(id string, bps map[string][]dap.SourceBreakpoint) error {
			return a.b.DebugStartFile(id, root, p, bps)
		}, run, "Starting "+path.Base(p)+" with "+label+"…")
	}
	run()
}

// startDebug replaces the session with a new one (store/debug.ts start).
func (a *Area) startDebug(title string, launch func(id string, bps map[string][]dap.SourceBreakpoint) error, restart func(), starting string) {
	a.startDebugSession(title, launch, restart, starting, nil)
}

// startDebugSession starts a local session, or one on a machine's folder.
func (a *Area) startDebugSession(title string, launch func(id string, bps map[string][]dap.SourceBreakpoint) error, restart func(), starting string, remote *RemoteTarget) {
	if starting == "" {
		starting = "Building and starting " + strings.TrimPrefix(title, "Debug ") + "…"
	}
	stopID := ""
	var stopCalls debugCalls
	if prev := a.dbg.session; prev != nil && prev.status != statusEnded {
		stopID, stopCalls = prev.id, a.calls(prev)
	}
	id := a.NewID()
	a.dbg.session = &debugSession{id: id, title: title, status: statusStarting, vars: map[int][]dap.Variable{}, expanded: map[int]bool{}, restart: restart, remote: remote}
	a.setOutput(starting + "\n")
	a.openDebugTab(title)
	a.pausedChanged()
	bps := a.launchBreakpoints(remote)
	shell.Go(a.s, func() (struct{}, error) {
		if stopID != "" {
			stopCalls.stop(stopID)
		}
		return struct{}{}, launch(id, bps)
	}, func(_ struct{}, err error) {
		s := a.sessionOf(id)
		if s == nil {
			return
		}
		if err != nil {
			s.status = statusEnded
			a.print(id, err.Error()+"\n")
		} else if s.status == statusStarting {
			s.status = statusRunning
		}
		a.publishActive()
		a.s.Invalidate()
	})
}

// openDebugTab opens or retitles the debug tab and shows it (openDebug).
func (a *Area) openDebugTab(title string) {
	if _, ok := a.s.Tab(DebugTab); ok {
		a.s.SetTabTitle(DebugTab, title)
		a.s.ActivateTab(DebugTab)
		return
	}
	if a.dbg.view == nil {
		a.dbg.view = newDebugView(a)
	}
	a.s.OpenTab(shell.Tab{ID: DebugTab, Kind: DebugTabKind, Title: title, Content: a.dbg.view})
}

func (a *Area) sessionOf(id string) *debugSession {
	if s := a.dbg.session; s != nil && s.id == id {
		return s
	}
	return nil
}

// StopDebug ends the session.
func (a *Area) StopDebug() {
	if s := a.dbg.session; s != nil && s.status != statusEnded {
		id, calls := s.id, a.calls(s)
		go calls.stop(id)
	}
}

// RestartDebug starts the session again.
func (a *Area) RestartDebug() {
	if s := a.dbg.session; s != nil && s.restart != nil {
		s.restart()
	}
}

// DebugStep runs continue, next, stepIn, stepOut or pause.
func (a *Area) DebugStep(action string) {
	s := a.dbg.session
	if s == nil || s.status == statusEnded || s.status == statusStarting {
		return
	}
	if action != "pause" && s.status != statusPaused {
		return
	}
	id, thread, calls := s.id, s.threadID, a.calls(s)
	if thread == 0 {
		thread = 1
	}
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, calls.step(id, action, thread) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

// SelectFrame shows a frame: its source in the editor and its variables.
func (a *Area) SelectFrame(frameID int) {
	s := a.dbg.session
	if s == nil {
		return
	}
	var frame *dap.StackFrame
	for i := range s.frames {
		if s.frames[i].ID == frameID {
			frame = &s.frames[i]
		}
	}
	if frame == nil {
		return
	}
	s.frameID, s.scopes, s.vars, s.expanded = frameID, nil, map[int][]dap.Variable{}, map[int]bool{}
	a.pausedChanged()
	a.openFrameSource(s, *frame)
	id, calls := s.id, a.calls(s)
	shell.Go(a.s, func() ([]dap.Scope, error) { return calls.scopes(id, frameID) }, func(scopes []dap.Scope, err error) {
		cur := a.sessionOf(id)
		if cur == nil {
			return
		}
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		cur.scopes = scopes
		for _, sc := range scopes {
			if !sc.Expensive {
				a.ToggleVariable(sc.VariablesReference)
				break
			}
		}
		a.s.Invalidate()
	})
}

// ToggleVariable expands or collapses a scope or structured variable.
func (a *Area) ToggleVariable(ref int) {
	s := a.dbg.session
	if s == nil || ref <= 0 {
		return
	}
	open := !s.expanded[ref]
	s.expanded[ref] = open
	if _, loaded := s.vars[ref]; !open || loaded {
		return
	}
	id, calls := s.id, a.calls(s)
	shell.Go(a.s, func() ([]dap.Variable, error) { return calls.variables(id, ref) }, func(vars []dap.Variable, err error) {
		cur := a.sessionOf(id)
		if cur == nil {
			return
		}
		if err != nil {
			cur.vars[ref] = []dap.Variable{}
			a.print(id, err.Error()+"\n")
			return
		}
		if vars == nil {
			vars = []dap.Variable{}
		}
		cur.vars[ref] = vars
		a.s.Invalidate()
	})
}

// Evaluate evaluates an expression in the selected frame and prints it.
func (a *Area) Evaluate(expr string) {
	s := a.dbg.session
	if s == nil || s.status == statusEnded || strings.TrimSpace(expr) == "" {
		return
	}
	id, calls := s.id, a.calls(s)
	frame := -1
	if s.status == statusPaused {
		frame = s.frameID
	}
	shell.Go(a.s, func() (dap.EvaluateResult, error) { return calls.evaluate(id, expr, frame) }, func(res dap.EvaluateResult, err error) {
		line := ""
		if err != nil {
			line = expr + ": " + err.Error()
		} else {
			line = expr + " = " + res.Result
			if res.Type != "" {
				line += " (" + res.Type + ")"
			}
		}
		a.print(id, "› "+line+"\n")
	})
}

func (a *Area) setOutput(text string) {
	a.dbg.output = text
	a.dbg.outputGen++
	a.s.Invalidate()
}

// print appends to session id's console, keeping the last outputLimit
// characters.
func (a *Area) print(id, text string) {
	if a.sessionOf(id) == nil {
		return
	}
	next := a.dbg.output + text
	if len(next) > outputLimit {
		cut := len(next) - outputLimit
		for cut < len(next) && !utf8Start(next[cut]) {
			cut++
		}
		next = next[cut:]
	}
	a.setOutput(next)
}

func utf8Start(b byte) bool { return b&0xc0 != 0x80 }

// pausedChanged updates the editors' paused line.
func (a *Area) pausedChanged() {
	for p := range a.editors {
		a.pushEditor(p)
	}
	a.publishActive()
	a.s.Invalidate()
}

// onDebugEvent applies an adapter event (subscribeDebugEvents).
func (a *Area) onDebugEvent(ev DebugEvent) {
	s := a.sessionOf(ev.ID)
	if s == nil {
		return // replaced by a restart
	}
	switch ev.Name {
	case "stopped":
		var body dap.StoppedEvent
		_ = json.Unmarshal(ev.Body, &body)
		a.onStopped(s, body)
	case "continued":
		s.status, s.frames, s.scopes, s.vars, s.expanded = statusRunning, nil, nil, map[int][]dap.Variable{}, map[int]bool{}
		a.pausedChanged()
	case "output":
		var out dap.OutputEvent
		if json.Unmarshal(ev.Body, &out) == nil && out.Output != "" && out.Category != "telemetry" {
			a.print(s.id, out.Output)
		}
	case "exited":
		var body struct {
			ExitCode *int `json:"exitCode"`
		}
		_ = json.Unmarshal(ev.Body, &body)
		code := "?"
		if body.ExitCode != nil {
			code = fmt.Sprint(*body.ExitCode)
		}
		a.print(s.id, "\nProcess finished with exit code "+code+"\n")
	case "terminated", "ended":
		s.status, s.frames, s.scopes, s.vars, s.expanded = statusEnded, nil, nil, map[int][]dap.Variable{}, map[int]bool{}
		a.pausedChanged()
	}
}

// onStopped loads the stack and shows the top frame with source.
func (a *Area) onStopped(s *debugSession, body dap.StoppedEvent) {
	thread := body.ThreadID
	if thread == 0 {
		thread = s.threadID
	}
	if thread == 0 {
		thread = 1
	}
	s.status, s.stopReason, s.stopText, s.threadID, s.frames = statusPaused, body.Reason, body.Text, thread, nil
	a.pausedChanged()
	id, calls := s.id, a.calls(s)
	shell.Go(a.s, func() ([]dap.StackFrame, error) { return calls.stackTrace(id, thread) }, func(frames []dap.StackFrame, err error) {
		cur := a.sessionOf(id)
		if cur == nil {
			return
		}
		if err != nil {
			a.print(id, err.Error()+"\n")
			return
		}
		if cur.status != statusPaused {
			return // resumed meanwhile
		}
		cur.frames = frames
		top := -1
		for _, f := range frames {
			if framePath(f) != "" {
				top = f.ID
				break
			}
		}
		if top < 0 && len(frames) > 0 {
			top = frames[0].ID
		}
		if top >= 0 {
			a.SelectFrame(top)
		}
		a.s.Invalidate()
	})
}
