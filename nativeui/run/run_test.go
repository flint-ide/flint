package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"flint/internal/dap"
	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/testrun"
	"flint/internal/workspace"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// fake is a Backend that records its calls.
type fake struct {
	mu    sync.Mutex
	calls []string

	configs  Configs
	saved    []runconfig.Config
	startErr error
	marks    []testrun.Mark
	bps      map[string][]dap.SourceBreakpoint
	setBps   map[string][]dap.SourceBreakpoint
	frames   []dap.StackFrame
	scopes   []dap.Scope
	vars     map[int][]dap.Variable
	report   Report
	chosen   string
	dirs     map[string][]workspace.Entry
	tests    testrun.Request
}

func newFake() *fake {
	return &fake{
		configs: Configs{
			Saved:        []runconfig.Config{{ID: "srv", Name: "Server", Type: runconfig.TypeGo, Package: "./cmd/srv", ProfileURL: "http://localhost:6060/debug/pprof/profile"}},
			Detected:     []runconfig.Config{{ID: "detected:make:all", Name: "make all", Type: runconfig.TypeMake, Target: "all"}},
			Capabilities: map[string]runconfig.Capabilities{"srv": {Run: true, Debug: true, Debugger: "dlv", Profile: true}, "detected:make:all": {Run: true}},
		},
		setBps: map[string][]dap.SourceBreakpoint{},
		vars:   map[int][]dap.Variable{},
		dirs:   map[string][]workspace.Entry{},
	}
}

func (f *fake) log(format string, args ...any) {
	f.mu.Lock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
	f.mu.Unlock()
}

func (f *fake) called(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}

func (f *fake) Configs(root string) (Configs, error) {
	f.log("Configs %s", root)
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.configs
	if f.saved != nil {
		c.Saved = f.saved
	}
	return c, nil
}
func (f *fake) SaveConfigs(root string, cs []runconfig.Config) ([]runconfig.Config, error) {
	f.log("SaveConfigs %s %d", root, len(cs))
	out := slices.Clone(cs)
	for i := range out {
		if out[i].ID == "" {
			out[i].ID = strings.ToLower(out[i].Name)
		}
	}
	f.mu.Lock()
	f.saved = out
	f.mu.Unlock()
	return out, nil
}
func (f *fake) Start(id, root string, cfg runconfig.Config, cols, rows int) error {
	f.log("Start %s %s %s %dx%d", id, root, cfg.ID, cols, rows)
	return f.startErr
}
func (f *fake) StartTests(id string, req testrun.Request) (string, error) {
	f.log("StartTests %s %s %v %s %v", id, req.Lang, req.Dirs, req.File, req.Tests)
	f.mu.Lock()
	f.tests = req
	f.mu.Unlock()
	return "go test ./p", nil
}
func (f *fake) Stop(id string)              { f.log("Stop %s", id) }
func (f *fake) Write(id, data string) error { f.log("Write %s %q", id, data); return nil }
func (f *fake) Resize(id string, cols, rows int) error {
	f.log("Resize %s %dx%d", id, cols, rows)
	return nil
}
func (f *fake) TestMarks(p, content string) []testrun.Mark {
	f.log("TestMarks %s", p)
	return f.marks
}
func (f *fake) DebugStart(id, root string, cfg runconfig.Config, bps map[string][]dap.SourceBreakpoint) error {
	f.log("DebugStart %s %s %s", id, root, cfg.ID)
	f.mu.Lock()
	f.bps = bps
	f.mu.Unlock()
	return nil
}
func (f *fake) DebugStartTest(id, dir string, tests []string, bps map[string][]dap.SourceBreakpoint) error {
	f.log("DebugStartTest %s %s %v", id, dir, tests)
	return nil
}
func (f *fake) DebugStartFile(id, root, p string, bps map[string][]dap.SourceBreakpoint) error {
	f.log("DebugStartFile %s %s %s", id, root, p)
	return nil
}
func (f *fake) DebugStartJSTest(id, root, file string, tests []string, bps map[string][]dap.SourceBreakpoint) error {
	f.log("DebugStartJSTest %s %s %s %v", id, root, file, tests)
	return nil
}
func (f *fake) DebugStop(id string) { f.log("DebugStop %s", id) }
func (f *fake) SetBreakpoints(id, p string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error) {
	f.log("SetBreakpoints %s %s %v", id, p, bps)
	return nil, nil
}
func (f *fake) Step(id, action string, thread int) error {
	f.log("Step %s %s %d", id, action, thread)
	return nil
}
func (f *fake) StackTrace(id string, thread int) ([]dap.StackFrame, error) {
	f.log("StackTrace %s %d", id, thread)
	return f.frames, nil
}
func (f *fake) Scopes(id string, frame int) ([]dap.Scope, error) {
	f.log("Scopes %s %d", id, frame)
	return f.scopes, nil
}
func (f *fake) Variables(id string, ref int) ([]dap.Variable, error) {
	f.log("Variables %s %d", id, ref)
	return f.vars[ref], nil
}
func (f *fake) Evaluate(id, expr string, frame int) (dap.EvaluateResult, error) {
	f.log("Evaluate %s %s %d", id, expr, frame)
	if expr == "bad" {
		return dap.EvaluateResult{}, errors.New("undefined: bad")
	}
	return dap.EvaluateResult{Result: "42", Type: "int"}, nil
}
func (f *fake) ProfileStartTests(id string, req testrun.Request, mem bool) (ProfiledTests, error) {
	f.log("ProfileStartTests %s %v %s %v", id, req.Dirs, req.File, mem)
	return ProfiledTests{Title: "Profile x_test.go", Dir: "/tmp/prof", Files: testrun.Profiles{CPU: "/tmp/prof/cpu.pprof", Mem: "/tmp/prof/mem.pprof"}}, nil
}
func (f *fake) Collect(id, runID string, cfg runconfig.Config) (Collected, error) {
	f.log("Collect %s %s", runID, cfg.ID)
	return Collected{Dir: "/tmp/c", Path: "/tmp/c/cpu.pprof", Seconds: 10}, nil
}
func (f *fake) ProfileCancel(id string) { f.log("ProfileCancel %s", id) }
func (f *fake) Open(p, st string) (Report, error) {
	f.log("Open %s %s", p, st)
	r := f.report
	if st != "" {
		r.SampleType = st
	}
	return r, nil
}
func (f *fake) Discard(dir string) error    { f.log("Discard %s", dir); return nil }
func (f *fake) ChooseFile() (string, error) { f.log("ChooseFile"); return f.chosen, nil }
func (f *fake) Reveal(p string) error       { f.log("Reveal %s", p); return nil }
func (f *fake) ListDir(p string) ([]workspace.Entry, error) {
	f.log("ListDir %s", p)
	return f.dirs[p], nil
}
func (f *fake) OpenURL(u string) error { f.log("OpenURL %s", u); return nil }

var _ Backend = (*fake)(nil)

// setup installs the area with the folder /r open and its configurations
// loaded.
func setup(t *testing.T) (*shell.Shell, *shelltest.Host, *Area, *fake) {
	t.Helper()
	s, h := shelltest.New(t, false)
	f := newFake()
	var a *Area
	h.Do(func() {
		a = Install(s, f)
		n := 0
		a.NewID = func() string { n++; return fmt.Sprintf("id%d", n) }
		s.SetWorkspace(shell.Workspace{Roots: []string{"/r"}, Trusted: map[string]bool{"/r": true}})
	})
	h.Eventually(t, func() bool { return a.Root() == "/r" && len(a.AllConfigs()) == 2 })
	return s, h, a, f
}

func TestConfigurationsLoadAndSelect(t *testing.T) {
	s, h, a, f := setup(t)
	h.Do(func() {
		c, ok := a.Selected()
		if !ok || c.ID != "srv" {
			t.Errorf("selected %+v", c)
		}
		a.Select("detected:make:all", "/r")
		if c, _ := a.Selected(); c.ID != "detected:make:all" {
			t.Errorf("selected %+v", c)
		}
		menu := a.configMenu()
		var labels []string
		for _, m := range menu {
			if m.Checked {
				m.Label = "✓ " + m.Label
			}
			labels = append(labels, m.Label)
		}
		got := strings.Join(labels, "|")
		if !strings.Contains(got, "Server|Detected|✓ make all||Edit Configuration…|Profile 'make all'|Add Configuration…") {
			t.Errorf("menu %q", got)
		}
	})
	// An edit of .flint/run.json reloads them.
	n := len(f.called("Configs"))
	h.Do(func() { s.Bus.Publish(files.Changed{Paths: []string{"/r/.flint/run.json"}}) })
	h.Eventually(t, func() bool { return len(f.called("Configs")) > n })
}

func TestRunSelectedStreamsAndExits(t *testing.T) {
	s, h, a, f := setup(t)
	key := ConfigKey("/r", "srv")
	h.Do(func() { s.Commands.Run("run.selected") })
	h.Eventually(t, func() bool { return len(f.called("Start ")) == 1 })
	if got := f.called("Start ")[0]; got != "Start id1 /r srv 120x30" {
		t.Fatalf("start %q", got)
	}
	h.Do(func() {
		if s.ActiveTab() != RunTabID(key) {
			t.Errorf("active %q", s.ActiveTab())
		}
		if !a.currentRunning() || !a.selectedDebuggable() {
			t.Error("not running")
		}
		s.Bus.Publish(Event{ID: "id1", Data: []byte("listening\r\n")})
		s.Bus.Publish(Event{ID: "id1", Exit: &runner.Result{Code: 2, ElapsedMs: 5}})
	})
	h.Eventually(t, func() bool { return !a.sessions[key].running })
	h.Do(func() {
		sess := a.sessions[key]
		if sess.exit.Code != 2 {
			t.Errorf("exit %+v", sess.exit)
		}
		if txt := screenText(sess.view); !strings.Contains(txt, "listening") {
			t.Errorf("console %q", txt)
		}
		if s.Commands.Run("run.stop") {
			t.Error("stop available after the exit")
		}
	})
}

// screenText is the console's text, read through a frame.
func screenText(v *runView) string {
	var b strings.Builder
	for r := range v.screen.Rows() {
		b.WriteString(v.screen.LineText(r))
		b.WriteByte('\n')
	}
	return b.String()
}

func TestRerunReplacesTheProcessAndDropsLateEvents(t *testing.T) {
	s, h, a, f := setup(t)
	key := ConfigKey("/r", "srv")
	h.Do(func() { a.RunSelected() })
	h.Eventually(t, func() bool { return len(f.called("Start ")) == 1 })
	h.Do(func() { s.Commands.Run("run.rerun") })
	h.Eventually(t, func() bool { return len(f.called("Start ")) == 2 })
	if got := f.called("Stop "); len(got) != 1 || got[0] != "Stop id1" {
		t.Fatalf("stop %q", got)
	}
	h.Do(func() {
		s.Bus.Publish(Event{ID: "id1", Exit: &runner.Result{Code: 1}}) // the old process
	})
	h.Do(func() {
		if sess := a.sessions[key]; sess.runID != "id2" || !sess.running {
			t.Errorf("session %+v", sess)
		}
		s.Commands.Run("run.stop")
	})
	h.Eventually(t, func() bool { return slices.Contains(f.called("Stop "), "Stop id2") })
}

func TestStartErrorEndsTheSession(t *testing.T) {
	s, h, a, f := setup(t)
	f.startErr = errors.New("go: no main package")
	h.Do(func() { a.RunSelected() })
	h.Eventually(t, func() bool { sess := a.sessions[ConfigKey("/r", "srv")]; return sess != nil && !sess.running })
	h.Do(func() {
		sess := a.sessions[ConfigKey("/r", "srv")]
		if sess.exit == nil || sess.exit.Error != "go: no main package" || sess.exit.Code != -1 {
			t.Errorf("exit %+v", sess.exit)
		}
		if ts := s.Toasts(); len(ts) == 0 || ts[len(ts)-1] != "go: no main package" {
			t.Errorf("toasts %q", ts)
		}
	})
}

func TestConsoleInputAndResize(t *testing.T) {
	_, h, a, f := setup(t)
	key := ConfigKey("/r", "srv")
	h.Do(func() { a.RunSelected() })
	h.Eventually(t, func() bool { return len(f.called("Start ")) == 1 })
	h.Do(func() {
		a.sessions[key].view.screen.SendText("y\r")
		a.resized(key, 100, 20)
	})
	h.Eventually(t, func() bool {
		return slices.Contains(f.called("Write"), `Write id1 "y\r"`) && slices.Contains(f.called("Resize"), "Resize id1 100x20")
	})
}

func TestClosingARunningTabAsksAndStops(t *testing.T) {
	s, h, a, f := setup(t)
	h.Do(func() { a.RunSelected() })
	h.Eventually(t, func() bool { return len(f.called("Start ")) == 1 })
	id := RunTabID(ConfigKey("/r", "srv"))
	h.Do(func() { s.RequestCloseTab(id) })
	d := dialog(t, s)
	if !strings.Contains(d.Title+d.Message, "is still running. Stop it and close the tab?") {
		t.Fatalf("dialog %+v", d)
	}
	s.Dialogs.Answer(d, 0)
	h.Eventually(t, func() bool { _, open := s.Tab(id); return !open })
	h.Eventually(t, func() bool { return slices.Contains(f.called("Stop "), "Stop id1") })
	h.Do(func() {
		if len(a.sessions) != 0 || a.lastKey != "" {
			t.Errorf("sessions %v last %q", a.sessions, a.lastKey)
		}
	})
}

func TestTestRunTreeAndRerunFailed(t *testing.T) {
	s, h, a, f := setup(t)
	h.Do(func() { a.RunTestsInFile("/r/p/x_test.go") })
	h.Eventually(t, func() bool { return len(f.called("StartTests")) == 1 })
	if got := f.called("StartTests")[0]; got != "StartTests id1 go [/r/p] /r/p/x_test.go []" {
		t.Fatalf("start %q", got)
	}
	h.Do(func() {
		if s.ActiveTab() != RunTabID(TestsKey) {
			t.Errorf("active %q", s.ActiveTab())
		}
		s.Bus.Publish(Event{ID: "id1", Tests: []testrun.Node{
			node("p", "", testrun.KindPackage, testrun.Failed, "", "/r/p"),
			node("A", "p", testrun.KindTest, testrun.Failed, "TestA", "/r/p"),
			node("B", "p", testrun.KindTest, testrun.Passed, "TestB", "/r/p"),
		}})
		s.Bus.Publish(Event{ID: "id1", Exit: &runner.Result{Code: 1}})
	})
	h.Eventually(t, func() bool { return a.hasFailures() })
	h.Do(func() {
		if v := a.sessions[TestsKey].view; v.selected != "A" {
			t.Errorf("first failure not selected: %q", v.selected)
		}
		s.Commands.Run("test.rerunFailed")
	})
	h.Eventually(t, func() bool { return len(f.called("StartTests")) == 2 })
	if got := f.called("StartTests")[1]; got != "StartTests id2 go [/r/p]  [TestA]" {
		t.Fatalf("rerun failed %q", got)
	}
	h.Do(func() { a.RunTestNode(node("B", "p", testrun.KindTest, testrun.Passed, "TestB", "/r/p")) })
	h.Eventually(t, func() bool { return len(f.called("StartTests")) == 3 })
	if got := f.called("StartTests")[2]; got != "StartTests id3 go [/r/p]  [TestB]" {
		t.Fatalf("node %q", got)
	}
}

// dialog waits for the question on screen (Confirm shows it from a
// goroutine of its own).
func dialog(t *testing.T, s *shell.Shell) *shell.Dialog {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if d := s.Dialogs.Current(); d != nil {
			return d
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no dialog")
	return nil
}

// openEditor opens a file tab with an editor, as the files area does.
func openEditor(s *shell.Shell, p, text string) *editor.Editor {
	ed := editor.New(editor.Config{Theme: s.Theme, Face: s.MonoFace, Shaper: s.MonoShaper, Glyphs: s.Glyphs})
	ed.SetText(text)
	s.OpenTab(shell.Tab{ID: files.TabID(p), Kind: files.TabKind, Title: p, Path: p, Content: fileTab{ed}})
	s.Bus.Publish(files.EditorOpened{Path: p, Editor: ed})
	return ed
}

type fileTab struct{ ed *editor.Editor }

func (t fileTab) Layout(gtx C) D { return t.ed.Layout(gtx) }

func TestRunContextRunsTheTestAtTheCursor(t *testing.T) {
	s, h, a, f := setup(t)
	f.marks = []testrun.Mark{{Line: 1, Kind: "file"}, {Line: 3, Kind: "test", Name: "TestA"}, {Line: 7, Kind: "test", Name: "TestB"}}
	h.Do(func() {
		if _, err := s.RegisterTabKind(shell.TabKind{ID: files.TabKind}); err != nil {
			t.Fatal(err)
		}
		ed := openEditor(s, "/r/p/x_test.go", "package p\n\nfunc TestA(t *testing.T) {\n\tx()\n}\n\nfunc TestB(t *testing.T) {}\n")
		ed.Doc().SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Line: 3})}, 0)
	})
	h.Do(func() {
		if !s.Commands.Run("run.context") {
			t.Error("run.context not run")
		}
	})
	h.Eventually(t, func() bool { return len(f.called("StartTests")) == 1 })
	if got := f.called("StartTests")[0]; got != "StartTests id1 go [/r/p]  [TestA]" {
		t.Fatalf("context %q", got)
	}
	h.Do(func() {
		menu := a.TestMarkMenu("/r/p/x_test.go", testrun.Mark{Kind: "test", Name: "TestB"})
		if len(menu) != 3 || menu[0].Label != "Run TestB" || menu[2].Label != "Profile TestB" {
			t.Errorf("menu %+v", menu)
		}
	})
}

func TestAdoptShowsTheRunInTheBackground(t *testing.T) {
	s, h, a, _ := setup(t)
	cfg := runconfig.Config{ID: "srv", Name: "Server", Type: runconfig.TypeGo}
	h.Do(func() {
		s.Bus.Publish(Adopt{ID: "agent1", Kind: "config", Title: "Server", Root: "/r", Config: &cfg})
	})
	h.Do(func() {
		id := RunTabID(ConfigKey("/r", "srv"))
		if _, ok := s.Tab(id); !ok || s.ActiveTab() == id {
			t.Errorf("tab %q active %q", id, s.ActiveTab())
		}
		s.Bus.Publish(Event{ID: "agent1", Data: []byte("from the agent")})
	})
	h.Do(func() {
		if txt := screenText(a.sessions[ConfigKey("/r", "srv")].view); !strings.Contains(txt, "from the agent") {
			t.Errorf("console %q", txt)
		}
	})
}

func TestOpenLinkTriesTheSessionFolders(t *testing.T) {
	s, h, a, f := setup(t)
	f.dirs["/r/cmd/srv"] = []workspace.Entry{{Name: "main.go"}}
	var opened []files.OpenFileRequest
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
		a.RunSelected()
	})
	h.Eventually(t, func() bool { return len(f.called("Start ")) == 1 })
	h.Do(func() {
		a.sessions[ConfigKey("/r", "srv")].bases = []string{"/r/cmd"}
		a.OpenLink(ConfigKey("/r", "srv"), "srv/main.go", 9, "")
		a.OpenLink(ConfigKey("/r", "srv"), "nope.go", 1, "")
	})
	h.Eventually(t, func() bool { return len(opened) == 1 && len(s.Toasts()) > 0 })
	h.Do(func() {
		if opened[0] != (files.OpenFileRequest{Path: "/r/cmd/srv/main.go", Line: 9}) {
			t.Errorf("opened %+v", opened)
		}
		if ts := s.Toasts(); ts[len(ts)-1] != "nope.go not found" {
			t.Errorf("toast %q", ts)
		}
	})
}

func TestConfigEditorSavesAndDeletes(t *testing.T) {
	s, h, a, f := setup(t)
	h.Do(func() { s.Commands.Run("run.new") })
	h.Do(func() {
		e := a.editing
		if e == nil || s.ActiveTab() != ConfigTab {
			t.Fatalf("editor %v tab %q", e, s.ActiveTab())
		}
		e.name.SetText(" Web ")
		e.typ.Value = string(runconfig.TypeNpm)
		e.script.SetText("dev")
		e.args.SetText(`--port 3000 "a b"`)
		e.env.SetText("A=1\nB=2")
		e.cwd.SetText("web")
		got := e.Build()
		want := runconfig.Config{Name: "Web", Type: runconfig.TypeNpm, Script: "dev", Args: []string{"--port", "3000", "a b"}, Env: map[string]string{"A": "1", "B": "2"}, Cwd: "web"}
		if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
			t.Errorf("build %+v", got)
		}
		e.save(true)
	})
	h.Eventually(t, func() bool { return len(f.called("Start ")) == 1 })
	h.Do(func() {
		if c, _ := a.Selected(); c.ID != "web" {
			t.Errorf("selected %+v", c)
		}
		if _, open := s.Tab(ConfigTab); open {
			t.Error("editor still open")
		}
		if got := f.called("SaveConfigs"); len(got) != 1 || got[0] != "SaveConfigs /r 2" {
			t.Errorf("save %q", got)
		}
		// Editing a detected configuration saves a new one.
		a.EditConfig(a.cur.detected[0])
		if a.editing.replaces != "" {
			t.Error("detected replaces")
		}
		a.EditConfig(a.cur.saved[0])
		a.editing.remove()
	})
	d := dialog(t, s)
	if !strings.Contains(d.Title+d.Message, "Delete the run configuration Server?") {
		t.Fatalf("dialog %+v", d)
	}
	s.Dialogs.Answer(d, 0)
	h.Eventually(t, func() bool { return len(f.called("SaveConfigs")) == 2 })
	h.Eventually(t, func() bool { _, open := s.Tab(ConfigTab); return !open })
}

func TestDebugSessionStepsAndVariables(t *testing.T) {
	s, h, a, f := setup(t)
	f.frames = []dap.StackFrame{{ID: 7, Name: "runtime.gopark"}, {ID: 8, Name: "main.main", Source: &dap.Source{Path: "/r/main.go"}, Line: 4}}
	f.scopes = []dap.Scope{{Name: "Locals", VariablesReference: 100}, {Name: "Globals", VariablesReference: 200, Expensive: true}}
	f.vars[100] = []dap.Variable{{Name: "x", Value: "1", Type: "int"}, {Name: "s", Value: "{...}", VariablesReference: 101}}
	f.vars[101] = []dap.Variable{{Name: "f", Value: "2"}}
	var opened []files.OpenFileRequest
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
		if _, err := s.RegisterTabKind(shell.TabKind{ID: files.TabKind}); err != nil {
			t.Fatal(err)
		}
		openEditor(s, "/r/main.go", "package main\n\nfunc main() {\n\tx := 1\n}\n")
		a.ToggleBreakpoint("/r/main.go", 4)
		s.Commands.Run("debug.selected")
	})
	h.Eventually(t, func() bool { return a.DebugStatus() == statusRunning })
	if got := f.called("DebugStart"); len(got) != 1 || got[0] != "DebugStart id1 /r srv" {
		t.Fatalf("debug start %q", got)
	}
	if fmt.Sprint(f.bps) != "map[/r/main.go:[{4   }]]" {
		t.Fatalf("launch breakpoints %v", f.bps)
	}
	h.Do(func() {
		if s.ActiveTab() != DebugTab || !strings.HasPrefix(a.DebugOutput(), "Building and starting Server…") {
			t.Errorf("tab %q output %q", s.ActiveTab(), a.DebugOutput())
		}
		body, _ := json.Marshal(dap.StoppedEvent{Reason: "breakpoint", ThreadID: 3})
		s.Bus.Publish(DebugEvent{ID: "id1", Name: "stopped", Body: body})
	})
	h.Eventually(t, func() bool { return len(f.called("Variables id1 100")) == 1 })
	h.Eventually(t, func() bool { _, ok := a.dbg.session.vars[100]; return ok })
	h.Do(func() {
		sess := a.dbg.session
		if sess.status != statusPaused || sess.frameID != 8 || sess.threadID != 3 {
			t.Errorf("session %+v", sess)
		}
		if p, l, ok := a.PausedAt(); !ok || p != "/r/main.go" || l != 4 {
			t.Errorf("paused at %s:%d", p, l)
		}
		if len(opened) == 0 || opened[len(opened)-1] != (files.OpenFileRequest{Path: "/r/main.go", Line: 4}) {
			t.Errorf("opened %+v", opened)
		}
		rows := variableRows(sess)
		if len(rows) != 4 || rows[1].name != "x" || rows[2].ref != 101 {
			t.Errorf("rows %+v", rows)
		}
		a.ToggleVariable(101)
		if rows := variableRows(sess); rows[3].name != "Loading…" {
			t.Errorf("loading row %+v", rows)
		}
		s.Commands.Run("debug.stepOver")
		a.Evaluate("x")
		a.Evaluate("bad")
	})
	h.Eventually(t, func() bool {
		return len(f.called("Step id1 next 3")) == 1 && strings.Contains(a.DebugOutput(), "› x = 42 (int)") && strings.Contains(a.DebugOutput(), "› bad: undefined: bad")
	})
	if got := f.called("Evaluate id1 x"); got[0] != "Evaluate id1 x 8" {
		t.Fatalf("evaluate %q", got)
	}
	h.Do(func() {
		// A breakpoint toggled while the program runs goes to it.
		a.ToggleBreakpoint("/r/main.go", 5)
		s.Bus.Publish(DebugEvent{ID: "id1", Name: "continued"})
		out, _ := json.Marshal(dap.OutputEvent{Category: "stdout", Output: "hello\n"})
		s.Bus.Publish(DebugEvent{ID: "id1", Name: "output", Body: out})
		s.Bus.Publish(DebugEvent{ID: "id1", Name: "exited", Body: json.RawMessage(`{"exitCode":0}`)})
		s.Bus.Publish(DebugEvent{ID: "id1", Name: "terminated"})
		s.Bus.Publish(DebugEvent{ID: "old", Name: "stopped"}) // another session's
	})
	h.Eventually(t, func() bool { return len(f.called("SetBreakpoints id1 /r/main.go")) == 1 })
	h.Do(func() {
		if a.DebugStatus() != statusEnded || !strings.Contains(a.DebugOutput(), "hello\n\nProcess finished with exit code 0\n") {
			t.Errorf("status %q output %q", a.DebugStatus(), a.DebugOutput())
		}
		if _, _, ok := a.PausedAt(); ok {
			t.Error("still paused")
		}
		s.Commands.Run("debug.stop") // not available: ended
		a.RestartDebug()
	})
	h.Eventually(t, func() bool { return len(f.called("DebugStart")) == 2 })
	if f.called("DebugStart")[1] != "DebugStart id2 /r srv" || len(f.called("DebugStop")) != 0 {
		t.Fatalf("restart %q stop %q", f.called("DebugStart"), f.called("DebugStop"))
	}
}

func TestBreakpointsInEditors(t *testing.T) {
	s, h, a, _ := setup(t)
	h.Do(func() {
		if _, err := s.RegisterTabKind(shell.TabKind{ID: files.TabKind}); err != nil {
			t.Fatal(err)
		}
	})
	var ed, md *editor.Editor
	h.Do(func() {
		ed = openEditor(s, "/r/a.go", "a\nb\nc\nd\n")
		md = openEditor(s, "/r/README.md", "x\n")
	})
	h.Do(func() {
		if md.Hooks.ToggleBreakpoint != nil || a.editors["/r/README.md"] != nil {
			t.Error("breakpoints in a Markdown file")
		}
		ed.Hooks.ToggleBreakpoint(2) // the gutter, 0-based
		if got := a.Breakpoints()["/r/a.go"]; !slices.Equal(got, []int{3}) || !slices.Equal(ed.Breakpoints(), []int{2}) {
			t.Errorf("breakpoints %v editor %v", got, ed.Breakpoints())
		}
		ed.Hooks.BreakpointsMoved([]int{3})
		if got := a.Breakpoints()["/r/a.go"]; !slices.Equal(got, []int{4}) {
			t.Errorf("moved %v", got)
		}
		s.ActivateTab(files.TabID("/r/a.go"))
		s.Commands.Run("debug.toggleBreakpoint") // the cursor is on line 1
		if got := a.Breakpoints()["/r/a.go"]; !slices.Equal(got, []int{1, 4}) {
			t.Errorf("at cursor %v", got)
		}
		s.Commands.Run("debug.clearBreakpoints")
		if len(a.Breakpoints()) != 0 || len(ed.Breakpoints()) != 0 {
			t.Errorf("cleared %v %v", a.Breakpoints(), ed.Breakpoints())
		}
		s.Bus.Publish(files.EditorClosed{Path: "/r/a.go"})
	})
	h.Do(func() {
		if a.editors["/r/a.go"] != nil {
			t.Error("closed editor kept")
		}
	})
}

func TestDebugTestsAndFiles(t *testing.T) {
	_, h, a, f := setup(t)
	f.marks = []testrun.Mark{{Line: 1, Kind: "file"}, {Line: 3, Kind: "test", Name: "TestA"}, {Line: 5, Kind: "subtest", Name: "TestA/x"}}
	h.Do(func() { a.DebugTestsInFile("/r/p/x_test.go") })
	h.Eventually(t, func() bool { return len(f.called("DebugStartTest")) == 1 })
	if got := f.called("DebugStartTest")[0]; got != "DebugStartTest id1 /r/p [TestA]" {
		t.Fatalf("tests %q", got)
	}
	h.Do(func() {
		a.DebugTestMark("/r/web/a.test.ts", testrun.Mark{Kind: "test", Name: "adds"})
	})
	h.Eventually(t, func() bool { return len(f.called("DebugStartJSTest")) == 1 })
	if got := f.called("DebugStartJSTest")[0]; got != "DebugStartJSTest id2 /r /r/web/a.test.ts [adds]" {
		t.Fatalf("js %q", got)
	}
	if got := f.called("DebugStop"); len(got) != 1 || got[0] != "DebugStop id1" {
		t.Fatalf("the previous session was not stopped: %q", got)
	}
	h.Do(func() { a.DebugFile("/r/app.py") })
	h.Eventually(t, func() bool { return len(f.called("DebugStartFile")) == 1 })
	h.Do(func() {
		if !strings.HasPrefix(a.DebugOutput(), "Starting app.py with debugpy…") {
			t.Errorf("output %q", a.DebugOutput())
		}
	})
}

func TestProfileTestsOpensTheProfile(t *testing.T) {
	s, h, a, f := setup(t)
	f.report = Report{SampleTypes: []string{"samples", "cpu"}, SampleType: "cpu", Unit: "nanoseconds", Total: 10,
		Root: Frame{Name: "root", Total: 10, Children: []Frame{{Name: "main.a", File: "/r/a.go", Line: 3, Total: 10, Self: 10}}},
		Top:  []TopEntry{{Name: "main.a", File: "/r/a.go", Line: 3, Flat: 10, Cum: 10}}}
	h.Do(func() { a.ProfileTestsInFile("/r/p/x_test.go") })
	h.Eventually(t, func() bool { tab, ok := s.Tab(RunTabID(TestsKey)); return ok && tab.Title == "Profile x_test.go" })
	h.Do(func() {
		s.Bus.Publish(Event{ID: "id1", Exit: &runner.Result{Code: 0}})
	})
	h.Eventually(t, func() bool { return len(a.prof.docs) == 1 })
	var doc *profileDoc
	h.Do(func() {
		for _, d := range a.prof.docs {
			doc = d
		}
		if doc.title != "Profile: x_test.go" || len(doc.files) != 2 || doc.report == nil || s.ActiveTab() != ProfileTabID(doc.id) {
			t.Errorf("doc %+v", doc)
		}
		a.selectProfileFile(doc, 1)
	})
	h.Eventually(t, func() bool { return slices.Contains(f.called("Open"), "Open /tmp/prof/mem.pprof alloc_space") })
	h.Eventually(t, func() bool { return !doc.loading && doc.sampleType == "alloc_space" })
	h.Do(func() { s.CloseTab(ProfileTabID(doc.id)) })
	h.Eventually(t, func() bool { return slices.Contains(f.called("Discard"), "Discard /tmp/prof") })
	// Stopped: no profile, the files go.
	h.Do(func() { a.ProfileTestAt("/r/p/x_test.go", "TestA") })
	h.Eventually(t, func() bool { return len(f.called("ProfileStartTests")) == 2 })
	h.Do(func() { s.Bus.Publish(Event{ID: "id3", Exit: &runner.Result{Stopped: true}}) })
	h.Eventually(t, func() bool { return len(f.called("Discard")) == 2 })
}

func TestProfileConfigurationAndFiles(t *testing.T) {
	s, h, a, f := setup(t)
	h.Do(func() { s.Commands.Run("profile.selected") })
	h.Eventually(t, func() bool { return len(f.called("Collect")) == 1 && len(a.prof.docs) == 1 })
	if got := f.called("Start "); len(got) != 1 || got[0] != "Start id1 /r srv 120x30" {
		t.Fatalf("not started first: %q", got)
	}
	h.Do(func() {
		for _, d := range a.prof.docs {
			if d.title != "Profile: Server" || d.files[0].label != "CPU (10 s)" || d.dir != "/tmp/c" {
				t.Errorf("doc %+v", d)
			}
		}
		// Without a profile URL the editor opens.
		a.ProfileConfiguration(runconfig.Config{ID: "x", Name: "X"}, "/r")
		if a.editing == nil || !strings.Contains(strings.Join(s.Toasts(), "|"), "Set a Profile URL") {
			t.Errorf("editor %v toasts %q", a.editing, s.Toasts())
		}
	})
	f.chosen = "/home/me/heap.pprof"
	h.Do(func() { s.Commands.Run("profile.open") })
	h.Eventually(t, func() bool { return len(a.prof.docs) == 2 })
	h.Eventually(t, func() bool { return slices.Contains(f.called("Open"), "Open /home/me/heap.pprof ") })
}

// The views lay out without a window.
func TestViewsLayOut(t *testing.T) {
	s, h, a, f := setup(t)
	f.report = Report{SampleTypes: []string{"cpu"}, SampleType: "cpu", Unit: "nanoseconds", Total: 10,
		Root: Frame{Name: "root", Total: 10, Children: []Frame{{Name: "main.a", Total: 10, Self: 10}}},
		Top:  []TopEntry{{Name: "main.a", Flat: 10, Cum: 10}}}
	f.frames = []dap.StackFrame{{ID: 1, Name: "main.main", Source: &dap.Source{Path: "/r/main.go"}, Line: 4}}
	f.scopes = []dap.Scope{{Name: "Locals", VariablesReference: 1}}
	f.vars[1] = []dap.Variable{{Name: "x", Value: "1"}}
	h.Do(func() {
		a.RunTestsInFile("/r/p/x_test.go")
		a.RunSelected()
		a.DebugSelected()
		a.NewConfig(runconfig.TypePython)
		a.openProfile("p", []profileFile{{label: "CPU", path: "/p"}}, "", &f.report)
	})
	h.Eventually(t, func() bool { return a.DebugStatus() == statusRunning })
	h.Do(func() {
		body, _ := json.Marshal(dap.StoppedEvent{Reason: "pause", ThreadID: 1})
		s.Bus.Publish(DebugEvent{ID: a.dbg.session.id, Name: "stopped", Body: body})
		s.Bus.Publish(Event{ID: a.sessions[TestsKey].runID, Tests: []testrun.Node{
			node("p", "", testrun.KindPackage, testrun.Failed, "", "/r/p"),
			{ID: "A", Parent: "p", Name: "TestA", Kind: testrun.KindTest, Status: testrun.Failed, Test: "TestA",
				Output: "x_test.go:3: boom\n", Location: &testrun.Location{Path: "/r/p/x_test.go", Line: 3}},
		}, Exit: &runner.Result{Code: 1}})
	})
	h.Eventually(t, func() bool { _, ok := a.dbg.session.vars[1]; return ok })
	h.Do(func() {
		for _, id := range s.Tabs() {
			tab, _ := s.Tab(id)
			if tab.Kind == files.TabKind {
				continue
			}
			for range 2 {
				frame(tab.Content.Layout)
			}
		}
		for _, d := range a.prof.docs {
			d.view.mode.Value = "top"
			frame(d.view.Layout)
		}
		frame(s.Layout)
	})
}

// frame lays w out once in a 1200 x 800 window without a window.
func frame(w layout.Widget) {
	var ops op.Ops
	var r input.Router
	gtx := layout.Context{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1200, 800))}
	w(gtx)
}

// Every command runs through the registry and reaches the backend.
func TestCommandsReachTheBackend(t *testing.T) {
	s, h, a, f := setup(t)
	f.marks = []testrun.Mark{{Line: 3, Kind: "test", Name: "TestA"}}
	f.chosen = "/p/cpu.pprof"
	h.Do(func() {
		if _, err := s.RegisterTabKind(shell.TabKind{ID: files.TabKind}); err != nil {
			t.Fatal(err)
		}
		openEditor(s, "/r/p/x_test.go", "package p\n\nfunc TestA(t *testing.T) {}\n")
	})
	run := func(id string) {
		t.Helper()
		h.Do(func() {
			s.ActivateTab(files.TabID("/r/p/x_test.go")) // run tabs take the focus
			if !s.Commands.Run(id) {
				t.Errorf("%s not available", id)
			}
		})
	}
	wait := func(id, call string) {
		t.Helper()
		run(id)
		h.Eventually(t, func() bool { return len(f.called(call)) > 0 })
	}
	wait("test.file", "StartTests id1 go [/r/p] /r/p/x_test.go []")
	wait("test.package", "StartTests id2 go [/r/p]  []")
	wait("run.stop", "Stop id2")
	wait("profile.testsInFile", "ProfileStartTests id3 [/r/p] /r/p/x_test.go")
	h.Do(func() { a.prof.collecting[ConfigKey("/r", "srv")] = "c1" }) // recording a configuration
	wait("profile.cancel", "ProfileCancel c1")
	h.Do(func() { delete(a.prof.collecting, ConfigKey("/r", "srv")) })
	wait("profile.package", "ProfileStartTests id4 [/r/p]  ")
	wait("debug.testsInFile", "DebugStartTest id5 /r/p [TestA]")
	wait("debug.pause", "Step id5 pause 1") // no thread yet: 1, as the web UI
	h.Do(func() {
		body, _ := json.Marshal(dap.StoppedEvent{Reason: "pause", ThreadID: 2})
		s.Bus.Publish(DebugEvent{ID: "id5", Name: "stopped", Body: body})
	})
	h.Eventually(t, func() bool { return a.isPaused() })
	wait("debug.resume", "Step id5 continue 2")
	h.Do(func() { a.dbg.session.status = statusPaused })
	wait("debug.stepInto", "Step id5 stepIn 2")
	h.Do(func() { a.dbg.session.status = statusPaused })
	wait("debug.stepOut", "Step id5 stepOut 2")
	run("debug.toggleBreakpoint")
	h.Eventually(t, func() bool { return len(f.called("SetBreakpoints id5 /r/p/x_test.go [{1")) == 1 })
	run("debug.clearBreakpoints") // the session keeps them, as in the web UI
	h.Do(func() {
		if len(a.Breakpoints()) != 0 {
			t.Errorf("breakpoints %v", a.Breakpoints())
		}
	})
	wait("debug.stop", "DebugStop id5")
	wait("profile.open", "ChooseFile")
	run("run.edit")
	h.Do(func() {
		if a.editing == nil || a.editing.replaces != "srv" {
			t.Errorf("editor %+v", a.editing)
		}
	})
	wait("debug.selected", "DebugStart id")
}

// A click on a frame of the flame graph zooms into it, Escape resets.
func TestFlameGraphClickZooms(t *testing.T) {
	_, h, a, f := setup(t)
	f.report = Report{SampleTypes: []string{"cpu"}, SampleType: "cpu", Unit: "nanoseconds", Total: 10,
		Root: Frame{Name: "root", Total: 10, Children: []Frame{
			{Name: "main.a", Total: 5, Self: 5},
			{Name: "main.b", Total: 5, Self: 5},
		}}}
	var v *profileView
	h.Do(func() {
		a.openProfile("p", []profileFile{{label: "CPU", path: "/p"}}, "", &f.report)
		for _, d := range a.prof.docs {
			v = d.view
		}
	})
	var r input.Router
	var ops op.Ops
	draw := func() {
		h.Do(func() {
			ops.Reset()
			gtx := layout.Context{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(1200, 600))}
			v.Layout(gtx)
			r.Frame(gtx.Ops)
		})
	}
	draw()
	at := f32.Pt(900, float32(toolbarH)+FlameRow*1.5) // main.b, the second row's right half
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	draw()
	draw()
	h.Do(func() {
		if fr := FrameAt(&v.doc.report.Root, v.focus); len(v.focus) == 0 || fr == nil || fr.Name != "main.b" {
			t.Errorf("focus %v", v.focus)
		}
	})
	if !r.Source().Focused(&v.flame) {
		t.Error("flame graph not focused")
	}
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	draw()
	h.Do(func() {
		if len(v.focus) != 0 {
			t.Errorf("focus after Escape %v", v.focus)
		}
	})
}

// The test tree takes clicks: a row selects, its twisty folds, a double
// click opens the test's source.
func TestTestTreeClicks(t *testing.T) {
	s, h, a, f := setup(t)
	f.dirs["/r/p"] = []workspace.Entry{{Name: "x_test.go"}}
	var opened []files.OpenFileRequest
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
		a.RunTestsInPackage("/r/p/x_test.go")
	})
	h.Eventually(t, func() bool { return len(f.called("StartTests")) == 1 })
	b := node("B", "p", testrun.KindTest, testrun.Passed, "TestB", "/r/p")
	b.Location = &testrun.Location{Path: "/r/p/x_test.go", Line: 12}
	h.Do(func() {
		s.Bus.Publish(Event{ID: "id1", Tests: []testrun.Node{
			node("p", "", testrun.KindPackage, testrun.Passed, "", "/r/p"),
			node("A", "p", testrun.KindTest, testrun.Passed, "TestA", "/r/p"), b,
		}, Exit: &runner.Result{}})
	})
	var v *runView
	h.Eventually(t, func() bool { sess := a.sessions[TestsKey]; v = sess.view; return !sess.running })
	var r input.Router
	var ops op.Ops
	draw := func() {
		h.Do(func() {
			ops.Reset()
			gtx := layout.Context{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(1200, 600))}
			v.Layout(gtx)
			r.Frame(gtx.Ops)
		})
	}
	var now time.Duration
	click := func(x, y float32, n int) {
		p := f32.Pt(x, y)
		now += time.Second
		r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: p, Time: now})
		for range n {
			now += 10 * time.Millisecond
			r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p, Time: now},
				pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p, Time: now})
		}
		draw()
		draw()
	}
	rowY := func(i int) float32 { return float32(toolbarH) + float32(rowH)*(float32(i)+0.5) }
	draw()
	click(200, rowY(2), 1)
	h.Do(func() {
		if v.selected != "B" {
			t.Errorf("selected %q", v.selected)
		}
	})
	click(200, rowY(2), 2)
	h.Eventually(t, func() bool { return len(opened) > 0 })
	h.Do(func() {
		if len(opened) != 1 || opened[0] != (files.OpenFileRequest{Path: "/r/p/x_test.go", Line: 12}) {
			t.Errorf("opened %+v", opened)
		}
	})
	click(float32(indentStart)+7, rowY(0), 1)
	h.Do(func() {
		if !v.collapsed["p"] || v.selected != "B" {
			t.Errorf("collapsed %v selected %q", v.collapsed, v.selected)
		}
		if rows := VisibleRows(a.sessions[TestsKey].tree, v.collapsed, false); len(rows) != 1 {
			t.Errorf("rows %d", len(rows))
		}
	})
}
