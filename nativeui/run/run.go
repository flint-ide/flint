// Package run is the run, debug and profile area of Flint's native window
// (docs/design/native-ui.md): run configurations and the title bar's run
// widget, run tabs (console, stop, rerun) and test runs with their results
// tree, the debugger's tab (frames, variables, console, stepping) and the
// breakpoints in file editors, and profile tabs (flame graph and top
// table). It ports the web UI's store/{run,debug,profile,testMenu}.ts,
// components/{run,debug,profile}/*, lib/{runTree,breakpoints,
// breakpointGutter,debugFiles,testFiles,pathLinks,shellArgs,runMenu}.ts,
// ui/src/flame*.ts and the run, debug and profile commands of
// commands/featureCommands.ts. What is not ported (agent prompts, alerts,
// remote debugging, extension test runners and debuggers, the editor's
// test and main gutters, session restore) is listed in the design doc.
package run

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	sess "flint/nativeui/session"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"flint/internal/dap"
	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/testrun"
	"flint/internal/workspace"
	"flint/nativeui/editor"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Backend is what the area calls: RunAPI, DebugAPI and ProfileAPI (whose
// methods of the same name are prefixed Debug and Profile here),
// WorkspaceAPI.ListDir and the app's link opener. Every call is made off
// the UI goroutine.
type Backend interface {
	// RunAPI
	Configs(root string) (Configs, error)
	SaveConfigs(root string, configs []runconfig.Config) ([]runconfig.Config, error)
	Start(id, root string, cfg runconfig.Config, cols, rows int) error
	StartTests(id string, req testrun.Request) (string, error)
	Stop(id string)
	Write(id, data string) error
	Resize(id string, cols, rows int) error
	TestMarks(path, content string) []testrun.Mark

	// DebugAPI
	DebugStart(id, root string, cfg runconfig.Config, bps map[string][]dap.SourceBreakpoint) error
	DebugStartTest(id, dir string, tests []string, bps map[string][]dap.SourceBreakpoint) error
	DebugStartFile(id, root, path string, bps map[string][]dap.SourceBreakpoint) error
	DebugStartJSTest(id, root, file string, tests []string, bps map[string][]dap.SourceBreakpoint) error
	DebugStop(id string)
	SetBreakpoints(id, path string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error)
	Step(id, action string, threadID int) error
	StackTrace(id string, threadID int) ([]dap.StackFrame, error)
	Scopes(id string, frameID int) ([]dap.Scope, error)
	Variables(id string, ref int) ([]dap.Variable, error)
	Evaluate(id, expr string, frameID int) (dap.EvaluateResult, error)

	// ProfileAPI
	ProfileStartTests(id string, req testrun.Request, mem bool) (ProfiledTests, error)
	Collect(id, runID string, cfg runconfig.Config) (Collected, error)
	ProfileCancel(id string)
	Open(path, sampleType string) (Report, error)
	Discard(dir string) error
	ChooseFile() (string, error)
	Reveal(path string) error

	// ListDir is WorkspaceAPI.ListDir (whether a printed path exists).
	ListDir(path string) ([]workspace.Entry, error)
	// OpenURL opens a link clicked in a run console in the browser.
	OpenURL(url string) error
}

// Configs mirrors main's RunConfigs: a folder's saved and detected
// configurations.
type Configs struct {
	Saved, Detected []runconfig.Config
	Capabilities    map[string]runconfig.Capabilities
	// Error says why .flint/run.json could not be used.
	Error string
}

// ProfiledTests mirrors main's ProfiledTests: a started profiling test run.
type ProfiledTests struct {
	Title string
	Dir   string
	Files testrun.Profiles
}

// Collected mirrors main's Collected: a profile recorded from a program.
type Collected struct {
	Dir, Path string
	Seconds   int
}

// The events this area takes from the bus (the host decodes them).
type (
	// Event is one step of a run (run:event, main's RunEvent without Seq:
	// RunAPI emits a run's events under one lock and Emit publishes
	// synchronously, so they arrive in order).
	Event struct {
		ID    string
		Data  []byte
		Tests []testrun.Node
		Exit  *runner.Result
	}
	// Adopt is a run the backend started by itself, for an agent
	// (run:adopt, main's RunAdopt).
	Adopt struct {
		ID, Kind, Title, Root string
		Request               *testrun.Request
		Config                *runconfig.Config
	}
	// DebugEvent is an adapter event of a debug session (debug:event,
	// main's DebugEvent without Seq, ordered as Event is).
	DebugEvent struct {
		ID, Name string
		Body     json.RawMessage
	}
)

// Tab kinds and ids (store/editor.ts: "run:<key>", "debug", "profile:<id>").
const (
	RunTabKind     = "run"
	DebugTabKind   = "debug"
	ProfileTabKind = "profile"
	// ConfigTabKind is the run configuration editor, a modal dialog in the
	// web UI (RunConfigDialog.tsx); the shell has no modal for forms.
	ConfigTabKind = "run-config"
	DebugTab      = "debug"
	ConfigTab     = "run-config"
	// TestsKey is the session key of the test runner's tab.
	TestsKey = "tests"
)

// RunTabID is the tab of a run session.
func RunTabID(key string) string { return "run:" + key }

// ConfigKey is a configuration's session key; ids are only unique within
// one folder.
func ConfigKey(root, id string) string { return "cfg:" + id + "@" + root }

// ProfileTabID is the tab of a profile.
func ProfileTabID(id string) string { return "profile:" + id }

// session is a run tab: a configuration or the test runner, with its
// latest process (RunSession).
type session struct {
	key   string
	runID string // a rerun gets a new id so late events of the old one are dropped
	kind  string // "config" or "tests"
	title string

	config  *runconfig.Config
	root    string
	request *testrun.Request
	// bases are the directories relative paths in the output are tried against.
	bases []string

	running bool
	exit    *runner.Result
	tree    *Tree
	// output is the end of the output, for "Fix Failed Run with Agent".
	output []byte
	// again reruns a custom test launch (profiling).
	again func()

	view *runView
}

// testLaunch is a test run started another way than StartTests (profiling).
type testLaunch struct {
	start  func(runID string, cols, rows int) (string, error)
	onExit func(exit *runner.Result)
	again  func()
}

type loaded struct {
	saved, detected []runconfig.Config
	caps            map[string]runconfig.Capabilities
	loadError       string
}

// Area is the run, debug and profile area. Its state is the UI
// goroutine's.
type Area struct {
	s   *shell.Shell
	b   Backend
	rd  RemoteDebugger // nil without remote debugging
	kit *controls.Kit
	// NewID makes process, session and profile ids; random by default.
	NewID func() string

	// Configurations of the folder shown (root), and per folder.
	root      string
	following bool
	loaded    map[string]loaded
	cur       loaded
	selected  map[string]string

	sessions  map[string]*session
	lastKey   string
	runKeys   map[string]string
	exitHooks map[string]func(*runner.Result)
	sizes     map[string][2]int

	editing *configEditor

	dbg  debugState
	prof profileState

	// editors are the open file editors with a breakpoint column.
	editors map[string]*editor.Editor
	// markEds are the open editors of test and Go program files (gutter.go).
	markEds map[string]*markEditor
}

// Install registers the area: its tab kinds, commands, the title bar's run
// widget and the bus subscriptions.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{
		s: s, b: b, kit: controls.NewKit(s.Theme, s.UIShaper), NewID: randomID,
		loaded: map[string]loaded{}, selected: map[string]string{},
		sessions: map[string]*session{}, runKeys: map[string]string{}, exitHooks: map[string]func(*runner.Result){},
		sizes: map[string][2]int{}, editors: map[string]*editor.Editor{}, markEds: map[string]*markEditor{},
	}
	a.rd, _ = b.(RemoteDebugger)
	a.dbg.breakpoints = BreakpointMap{}
	a.prof.docs = map[string]*profileDoc{}
	a.prof.collecting = map[string]string{}
	for _, k := range []shell.TabKind{
		{ID: RunTabKind, Icon: "play"},
		{ID: DebugTabKind, Icon: "debug"},
		{ID: ProfileTabKind, Icon: "profile"},
		{ID: ConfigTabKind, Icon: "settings"},
	} {
		if _, err := s.RegisterTabKind(k); err != nil {
			panic("run: " + err.Error())
		}
	}
	a.registerCommands()
	a.addTitleItems()
	shell.Subscribe(s.Bus, a.onEvent)
	shell.Subscribe(s.Bus, a.onAdopt)
	shell.Subscribe(s.Bus, a.onDebugEvent)
	shell.Subscribe(s.Bus, func(shell.WorkspaceChanged) {
		roots := s.Workspace().Roots
		for r := range a.loaded {
			if !slices.Contains(roots, r) {
				delete(a.loaded, r)
			}
		}
		a.follow()
	})
	shell.Subscribe(s.Bus, func(e files.Changed) {
		if a.root == "" {
			return
		}
		want := filepath.Join(a.root, ".flint", "run.json")
		if slices.Contains(e.Paths, want) {
			a.loadConfigs(a.root, nil)
		}
	})
	shell.Subscribe(s.Bus, a.editorOpened)
	shell.Subscribe(s.Bus, func(e files.EditorClosed) { delete(a.editors, e.Path) })
	shell.Subscribe(s.Bus, a.DebugRemote)
	shell.Subscribe(s.Bus, a.remoteEditorOpened)
	shell.Subscribe(s.Bus, func(e RemoteEditorClosed) { delete(a.editors, e.URI) })
	shell.Subscribe(s.Bus, a.markEditorOpened)
	shell.Subscribe(s.Bus, a.markEditorEdited)
	shell.Subscribe(s.Bus, a.markEditorClosed)
	s.Bus.Publish(files.TreeMenu{Order: 20, Items: a.treeMenu})
	a.publishSession()
	return a
}

// Start loads the configurations of the folder shown.
func (a *Area) Start() { a.follow() }

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------- configurations ----------

// Root is the folder whose configurations are shown.
func (a *Area) Root() string { return a.root }

// AllConfigs are the shown folder's saved, then detected, configurations.
func (a *Area) AllConfigs() []runconfig.Config {
	return append(slices.Clone(a.cur.saved), a.cur.detected...)
}

// Selected is the selected configuration of the shown folder, else the
// first one (selectedRunConfig).
func (a *Area) Selected() (runconfig.Config, bool) {
	all := a.AllConfigs()
	if id, ok := a.selected[a.root]; ok && a.root != "" {
		for _, c := range all {
			if c.ID == id {
				return c, true
			}
		}
	}
	if len(all) > 0 {
		return all[0], true
	}
	return runconfig.Config{}, false
}

// Select selects id in root; "" forgets the selection (selectRunConfig).
func (a *Area) Select(id, root string) {
	if root == "" {
		return
	}
	if id == "" {
		delete(a.selected, root)
	} else {
		a.selected[root] = id
	}
	a.s.Bus.Publish(sess.Changed{})
	a.s.Invalidate()
}

// follow makes the configurations follow the active tab's folder
// (subscribeRunEvents follow, activeRoot.ts followedRoot): a tab without
// a folder keeps the current one while it is still open.
func (a *Area) follow() {
	ws := a.s.Workspace()
	root := ""
	ctx := ""
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok {
		ctx = t.Path
	}
	switch {
	case ctx == "" && a.root != "" && slices.Contains(ws.Roots, a.root):
		root = a.root
	case ctx != "":
		root = shell.RootOf(ws.Roots, ctx)
		if root == "" {
			root = ws.Root()
		}
	default:
		root = ws.Root()
	}
	if root == a.root && a.following {
		return
	}
	a.following = true
	a.root = root
	a.cur = a.loaded[root]
	a.loadConfigs(root, nil)
}

// loadConfigs loads root's configurations; then runs after they are in.
func (a *Area) loadConfigs(root string, then func()) {
	if root == "" {
		a.cur = loaded{}
		return
	}
	shell.Go(a.s, func() (Configs, error) { return a.b.Configs(root) }, func(res Configs, err error) {
		if err != nil {
			a.s.Toast("Run configurations: "+err.Error(), shell.ToastError)
			return
		}
		l := loaded{saved: res.Saved, detected: res.Detected, caps: res.Capabilities, loadError: res.Error}
		a.loaded[root] = l
		if a.root == root {
			a.cur = l
		}
		if then != nil {
			then()
		}
	})
}

// capabilities of a configuration of the shown folder, if loaded.
func (a *Area) capabilities(id string) (runconfig.Capabilities, bool) {
	c, ok := a.cur.caps[id]
	return c, ok
}

// ---------- running ----------

// RunSelected runs the selected configuration, or opens the editor for a
// new one (runSelected).
func (a *Area) RunSelected() {
	c, ok := a.Selected()
	if !ok {
		a.NewConfig(runconfig.TypeCommand)
		return
	}
	a.RunConfiguration(c, a.root, nil)
}

// RunConfiguration runs config of root; then runs once it started (or
// failed to).
func (a *Area) RunConfiguration(c runconfig.Config, root string, then func()) {
	if root == "" {
		return
	}
	a.Select(c.ID, root)
	cfg := c
	a.startSession(ConfigKey(root, c.ID), &session{kind: "config", title: c.Name, config: &cfg, root: root,
		bases: []string{ResolvePath(root, orDot(c.Cwd))}},
		testLaunch{start: func(runID string, cols, rows int) (string, error) {
			return cfg.Name, a.b.Start(runID, root, cfg, cols, rows)
		}}, then)
}

func orDot(s string) string {
	if s == "" {
		return "."
	}
	return s
}

// RunTests runs tests in the Tests tab, replacing the previous test run;
// launch, if set, starts it another way (profiling).
func (a *Area) RunTests(req testrun.Request, launch *testLaunch) {
	first := req.File
	if first == "" && len(req.Dirs) > 0 {
		first = req.Dirs[0]
	}
	root := a.rootFor(first)
	var bases []string
	for _, d := range append(slices.Clone(req.Dirs), root) {
		if d != "" {
			bases = append(bases, d)
		}
	}
	r := req
	l := testLaunch{start: func(runID string, _, _ int) (string, error) { return a.b.StartTests(runID, r) }}
	sess := &session{kind: "tests", title: "Tests", request: &r, bases: bases}
	if launch != nil {
		l = *launch
		sess.again = launch.again
	}
	a.startSession(TestsKey, sess, l, nil)
}

// rootFor is the workspace folder of p, else the primary one.
func (a *Area) rootFor(p string) string {
	ws := a.s.Workspace()
	if r := shell.RootOf(ws.Roots, p); r != "" {
		return r
	}
	return ws.Root()
}

// RunTestAt runs one test of a test file (runTestAt).
func (a *Area) RunTestAt(p, name string) {
	lang := TestLang(p)
	if lang == "" {
		return
	}
	req := testrun.Request{Lang: lang, Dirs: []string{dirOf(p)}, Tests: []string{name}}
	if lang == testrun.LangJS {
		req.File = p
	}
	a.RunTests(req, nil)
}

// RunTestsInFile runs a test file's tests.
func (a *Area) RunTestsInFile(p string) {
	if lang := TestLang(p); lang != "" {
		a.RunTests(testrun.Request{Lang: lang, Dirs: []string{dirOf(p)}, File: p}, nil)
	}
}

// RunTestsInPackage runs the file's package (Go) or project (JS).
func (a *Area) RunTestsInPackage(p string) {
	if lang := TestLang(p); lang != "" {
		a.RunTests(testrun.Request{Lang: lang, Dirs: []string{dirOf(p)}}, nil)
	}
}

// dirOf is lib/run.ts dirname: the folder of p ("/" for a top-level file).
func dirOf(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i < 1 {
		i = 1
	}
	return p[:i]
}

// RerunFailedTests reruns what failed in the Tests tab.
func (a *Area) RerunFailedTests() {
	sess := a.sessions[TestsKey]
	if sess == nil || sess.request == nil {
		a.s.Toast("No failed tests to rerun", shell.ToastInfo)
		return
	}
	req, ok := RerunFailedRequest(sess.tree, *sess.request)
	if !ok {
		a.s.Toast("No failed tests to rerun", shell.ToastInfo)
		return
	}
	a.RunTests(req, nil)
}

// RunTestNode reruns one node of the results tree.
func (a *Area) RunTestNode(n testrun.Node) {
	if sess := a.sessions[TestsKey]; sess != nil && sess.request != nil {
		a.RunTests(NodeRequest(n, *sess.request), nil)
	}
}

// hasFailures: the last test run ended with failures.
func (a *Area) hasFailures() bool {
	sess := a.sessions[TestsKey]
	return sess != nil && !sess.running && len(FailedNodes(sess.tree)) > 0
}

// RunContext runs the test at the cursor of a test file, else the
// selected configuration (runContext, ⌃⇧R).
func (a *Area) RunContext() {
	p := a.activeFile()
	if p == "" || TestLang(p) == "" {
		a.RunSelected()
		return
	}
	ed := a.editors[p]
	if ed == nil {
		a.RunTestsInFile(p)
		return
	}
	line := ed.Doc().PrimaryCursor().Head.Line + 1
	text := ed.Text()
	shell.Go(a.s, func() ([]testrun.Mark, error) { return a.b.TestMarks(p, text), nil }, func(marks []testrun.Mark, _ error) {
		at := ""
		for _, m := range marks {
			if m.Name != "" && m.Line <= line {
				at = m.Name
			}
		}
		if at != "" {
			a.RunTestAt(p, at)
		} else {
			a.RunTestsInFile(p)
		}
	})
}

// Stop stops a session ("" for the current one).
func (a *Area) Stop(key string) {
	if key == "" {
		key = a.currentKey()
	}
	if sess := a.sessions[key]; sess != nil && sess.running {
		id := sess.runID
		go a.b.Stop(id)
	}
}

// Rerun runs a session again ("" for the current one) with what it ran
// last; a configuration edited meanwhile runs as saved (rerun).
func (a *Area) Rerun(key string) {
	if key == "" {
		key = a.currentKey()
	}
	sess := a.sessions[key]
	switch {
	case sess == nil:
		a.RunSelected()
	case sess.again != nil:
		sess.again()
	case sess.kind == "tests" && sess.request != nil:
		a.RunTests(*sess.request, nil)
	case sess.config != nil:
		latest := *sess.config
		if sess.root == a.root {
			for _, c := range a.AllConfigs() {
				if c.ID == latest.ID {
					latest = c
				}
			}
		}
		a.RunConfiguration(latest, sess.root, nil)
	}
}

// currentKey is the session Stop and Rerun act on: the active run tab,
// else the last one started.
func (a *Area) currentKey() string {
	if id := a.s.ActiveTab(); strings.HasPrefix(id, "run:") {
		if _, ok := a.sessions[id[4:]]; ok {
			return id[4:]
		}
	}
	return a.lastKey
}

// anyRunning: the current session runs (featureCommands.ts running).
func (a *Area) currentRunning() bool {
	sess := a.sessions[a.currentKey()]
	return sess != nil && sess.running
}

// startSession replaces key's process with a new one (startSession).
func (a *Area) startSession(key string, sess *session, l testLaunch, then func()) {
	prev := a.sessions[key]
	stopID := ""
	if prev != nil && prev.running {
		stopID = prev.runID
	}
	if prev != nil {
		a.dropRun(prev.runID)
	}
	runID := a.NewID()
	a.runKeys[runID] = key
	if l.onExit != nil {
		a.exitHooks[runID] = l.onExit
	}
	sess.key, sess.runID, sess.running, sess.tree = key, runID, true, EmptyTree()
	if key == TestsKey {
		defer a.testResultsChanged()
	}
	if prev != nil {
		sess.view = prev.view
	}
	if sess.view == nil {
		sess.view = newRunView(a, key)
	}
	sess.view.reset(sess)
	a.sessions[key] = sess
	a.lastKey = key
	a.openRunTab(key, sess.title, false)
	size, ok := a.sizes[key]
	if !ok {
		size = [2]int{120, 30}
	}
	shell.Go(a.s, func() (string, error) {
		if stopID != "" {
			a.b.Stop(stopID)
		}
		return l.start(runID, size[0], size[1])
	}, func(title string, err error) {
		if err != nil {
			msg := err.Error()
			if cur := a.sessions[key]; cur != nil && cur.runID == runID {
				line := []byte("\x1b[31m" + msg + "\x1b[0m\r\n")
				cur.keepOutput(line)
				_, _ = cur.view.screen.Write(line)
				cur.running = false
				cur.exit = &runner.Result{Code: -1, Error: msg}
			}
			a.settleExit(runID, nil)
			a.s.Toast(msg, shell.ToastError)
		} else if title != "" {
			if cur := a.sessions[key]; cur != nil && cur.runID == runID {
				cur.title = title
			}
			a.openRunTab(key, title, true)
		}
		a.s.Invalidate()
		if then != nil {
			then()
		}
	})
}

// openRunTab opens or retitles a run tab (store/editor.ts openRun).
func (a *Area) openRunTab(key, title string, background bool) {
	id := RunTabID(key)
	if _, ok := a.s.Tab(id); ok {
		a.s.SetTabTitle(id, title)
		if !background {
			a.s.ActivateTab(id)
		}
		return
	}
	sess := a.sessions[key]
	t := shell.Tab{ID: id, Kind: RunTabKind, Title: title, Content: sess.view}
	if background {
		a.s.AddTab(t)
	} else {
		a.s.OpenTab(t)
	}
}

func (a *Area) settleExit(runID string, exit *runner.Result) {
	hook := a.exitHooks[runID]
	delete(a.exitHooks, runID)
	if hook != nil {
		hook(exit)
	}
}

// dropRun forgets a process: its late events are dropped.
func (a *Area) dropRun(runID string) {
	a.settleExit(runID, nil)
	delete(a.runKeys, runID)
}

// closeSession forgets a session whose tab closed, stopping its process.
func (a *Area) closeSession(key string) {
	sess := a.sessions[key]
	if sess == nil {
		return
	}
	if sess.running {
		id := sess.runID
		go a.b.Stop(id)
	}
	a.dropRun(sess.runID)
	delete(a.sessions, key)
	delete(a.sizes, key)
	if a.lastKey == key {
		a.lastKey = ""
	}
}

// onEvent applies a run's step (applyRunEvent).
func (a *Area) onEvent(ev Event) {
	key, ok := a.runKeys[ev.ID] // missing: closed tab or replaced by a rerun
	sess := a.sessions[key]
	if ok && sess != nil && sess.runID == ev.ID {
		if len(ev.Data) > 0 {
			sess.keepOutput(ev.Data)
			_, _ = sess.view.screen.Write(ev.Data)
		}
		if len(ev.Tests) > 0 {
			sess.tree = ApplyNodes(sess.tree, ev.Tests)
			if key == TestsKey {
				a.testResultsChanged()
			}
		}
		if ev.Exit != nil {
			sess.running = false
			exit := *ev.Exit
			sess.exit = &exit
			sess.view.ended(sess)
		}
		a.s.Invalidate()
	}
	if ev.Exit != nil {
		exit := *ev.Exit
		a.settleExit(ev.ID, &exit)
	}
}

// onAdopt shows a run the backend started (adoptRun), in the background.
func (a *Area) onAdopt(ad Adopt) {
	if _, known := a.runKeys[ad.ID]; known {
		return
	}
	var sess *session
	var key string
	switch {
	case ad.Kind == "tests" && ad.Request != nil:
		key = TestsKey
		req := *ad.Request
		var bases []string
		for _, d := range append(slices.Clone(req.Dirs), ad.Root) {
			if d != "" {
				bases = append(bases, d)
			}
		}
		sess = &session{kind: "tests", title: "Tests", request: &req, bases: bases}
	case ad.Kind == "config" && ad.Config != nil:
		cfg := *ad.Config
		key = ConfigKey(ad.Root, cfg.ID)
		sess = &session{kind: "config", title: cfg.Name, config: &cfg, root: ad.Root, bases: []string{ResolvePath(ad.Root, orDot(cfg.Cwd))}}
	default:
		return
	}
	prev := a.sessions[key]
	if prev != nil && prev.running {
		id := prev.runID
		go a.b.Stop(id)
	}
	if prev != nil {
		a.dropRun(prev.runID)
		sess.view = prev.view
	}
	if sess.view == nil {
		sess.view = newRunView(a, key)
	}
	a.runKeys[ad.ID] = key
	sess.key, sess.runID, sess.running, sess.tree = key, ad.ID, true, EmptyTree()
	sess.view.reset(sess)
	a.sessions[key] = sess
	a.lastKey = key
	title := ad.Title
	if title == "" {
		title = sess.title
	}
	a.openRunTab(key, title, true)
}

// sendInput sends keystrokes to a running configuration (sendRunInput);
// called off the UI goroutine by the console's screen.
func (a *Area) sendInput(runID, data string) {
	if runID != "" {
		_ = a.b.Write(runID, data)
	}
}

// resized records a console's size and tells a running process.
func (a *Area) resized(key string, cols, rows int) {
	a.sizes[key] = [2]int{cols, rows}
	if sess := a.sessions[key]; sess != nil && sess.running {
		id := sess.runID
		go func() { _ = a.b.Resize(id, cols, rows) }()
	}
}

// OpenLink opens a path printed by a run, trying the session's folders for
// a relative one (openRunLink).
func (a *Area) OpenLink(key, p string, line int, dir string) {
	sess := a.sessions[key]
	var dirs []string
	add := func(d string) {
		if d != "" && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	add(dir)
	root := ""
	if sess != nil {
		for _, b := range sess.bases {
			add(b)
		}
		for _, id := range slices.Sorted(mapKeys(sess.tree.Nodes)) {
			add(sess.tree.Nodes[id].Dir)
		}
		root = sess.root
		if root == "" && len(sess.bases) > 0 {
			root = a.rootFor(sess.bases[0])
		}
	}
	add(root)
	var candidates []string
	if strings.HasPrefix(p, "/") {
		candidates = []string{p}
	} else {
		for _, d := range dirs {
			candidates = append(candidates, ResolvePath(d, p))
		}
	}
	shell.Go(a.s, func() (string, error) {
		for _, c := range candidates {
			entries, err := a.b.ListDir(dirOf(c))
			if err != nil {
				continue
			}
			name := path.Base(c)
			for _, e := range entries {
				if e.Name == name && !e.IsDir {
					return c, nil
				}
			}
		}
		return "", nil
	}, func(found string, _ error) {
		if found == "" {
			a.s.Toast(p+" not found", shell.ToastError)
			return
		}
		a.openFile(found, line)
	})
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// openFile asks the files area to open a file at a 1-based line.
func (a *Area) openFile(p string, line int) {
	a.s.Bus.Publish(files.OpenFileRequest{Path: p, Line: line})
}

// activeFile is the active file tab's path, "" for none.
func (a *Area) activeFile() string {
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok && t.Kind == files.TabKind {
		return t.Path
	}
	return ""
}
