package run

// The ▶ marks in file editors' gutters: next to tests (lib/testGutter.ts,
// store/run.ts testGutterHooks, store/testMenu.ts), showing the last
// result, and next to func main of a Go program (lib/mainGutter.ts,
// store/mainRun.ts, lib/goMain.ts).

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"

	"flint/internal/runconfig"
	"flint/internal/testrun"
	"flint/nativeui/editor"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// MarksOwner is the editor gutter marks owner of this area.
const MarksOwner = "run"

// markDebounce: test marks are found again this long after the last edit
// (testGutter.ts DEBOUNCE_MS).
const markDebounce = 300 * time.Millisecond

// markEditor is an open editor of a test file or a Go program file.
type markEditor struct {
	path   string
	ed     *editor.Editor
	marks  []testrun.Mark // tests: found by RunAPI.TestMarks
	main   int            // Go programs: func main's 1-based line, 0 for none
	drawn  []testrun.Status
	gen    int
	timer  *time.Timer
	closed bool
}

// IsGoProgramFile: a Go file that can hold a program's entry point
// (goMain.ts isGoProgramFile).
func IsGoProgramFile(p string) bool {
	return strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go")
}

var (
	packageMain = regexp.MustCompile(`(?m)^package\s+main\b`)
	funcMain    = regexp.MustCompile(`(?m)^func\s+main\s*\(\s*\)`)
)

// GoMainLine is the 1-based line of `func main()` in a `package main`
// file, 0 for none (goMain.ts goMainLine).
func GoMainLine(content string) int {
	if !packageMain.MatchString(content) {
		return 0
	}
	loc := funcMain.FindStringIndex(content)
	if loc == nil {
		return 0
	}
	return strings.Count(content[:loc[0]], "\n") + 1
}

// relativeDir is p's folder relative to root ("" for root itself); false
// when p is outside root (goMain.ts relativeDir).
func relativeDir(root, p string) (string, bool) {
	dir := p[:max(strings.LastIndex(p, "/"), 0)]
	if dir == root {
		return "", true
	}
	if strings.HasPrefix(dir, root+"/") {
		return dir[len(root)+1:], true
	}
	return "", false
}

func goPackageOf(rel string) string {
	if rel == "" {
		return "."
	}
	return "./" + rel
}

func normalizeDir(dir string) string {
	return strings.TrimRight(strings.TrimPrefix(dir, "./"), "/")
}

func normalizePackage(pkg string) string {
	if pkg == "" {
		return ""
	}
	t := strings.TrimRight(pkg, "/")
	if t == "." || t == "" {
		return "."
	}
	if strings.HasPrefix(t, "./") {
		return t
	}
	return "./" + t
}

// MainConfigFor is the configuration ▶ at func main runs: a Go
// configuration of the file's package, else a new one built in the file's
// folder; false outside root (goMain.ts mainConfigFor).
func MainConfigFor(root, p string, configs []runconfig.Config) (runconfig.Config, bool) {
	rel, ok := relativeDir(root, p)
	if !ok {
		return runconfig.Config{}, false
	}
	pkg := goPackageOf(rel)
	for _, c := range configs {
		if c.Type == runconfig.TypeGo && ((c.Cwd == "" && normalizePackage(c.Package) == pkg) ||
			(rel != "" && normalizeDir(c.Cwd) == rel && normalizePackage(c.Package) == ".")) {
			return c, true
		}
	}
	dir := path.Base(root)
	if rel != "" {
		dir = path.Base(rel)
	}
	if dir == "" || dir == "/" || dir == "." {
		dir = "main"
	}
	return runconfig.Config{ID: "detected:go-main:" + pkg, Name: dir, Type: runconfig.TypeGo, Package: ".", Cwd: rel}, true
}

// mainTarget is the folder and configuration ▶ at p's func main starts
// (mainRun.ts targetFor); false outside the workspace, with a toast unless
// quiet.
func (a *Area) mainTarget(p string, quiet bool) (string, runconfig.Config, bool) {
	root := shell.RootOf(a.s.Workspace().Roots, p)
	var known []runconfig.Config
	if root != "" && root == a.root {
		known = a.AllConfigs()
	}
	var c runconfig.Config
	ok := false
	if root != "" {
		c, ok = MainConfigFor(root, p, known)
	}
	if !ok {
		if !quiet {
			a.s.Toast("Can't run "+path.Base(p)+": it isn't inside an open folder.", shell.ToastInfo)
		}
		return "", runconfig.Config{}, false
	}
	return root, c, true
}

// saveFirst saves p's file tab when it has unsaved changes (the build
// reads files from disk), then runs then.
func (a *Area) saveFirst(p string, then func()) {
	t, ok := a.s.Tab(files.TabID(p))
	var sv shell.Saver
	if ok && t.Dirty {
		sv, _ = t.Content.(shell.Saver)
	}
	if sv == nil {
		then()
		return
	}
	sv.Save(func(err error) {
		if err != nil {
			a.s.Toast("Not saved: "+err.Error(), shell.ToastError)
			return
		}
		then()
	})
}

// RunMain runs the program whose func main is in p (mainRun.ts runMain).
func (a *Area) RunMain(p string) {
	root, c, ok := a.mainTarget(p, false)
	if !ok {
		return
	}
	a.saveFirst(p, func() { a.RunConfiguration(c, root, nil) })
}

// DebugMain debugs the program whose func main is in p (debugMain).
func (a *Area) DebugMain(p string) {
	root, c, ok := a.mainTarget(p, false)
	if !ok {
		return
	}
	a.saveFirst(p, func() { a.DebugConfiguration(c, root) })
}

// MainMenu is the menu of the ▶ at func main (mainRun.ts mainItems).
func (a *Area) MainMenu(p string) []shell.MenuItem {
	root, c, ok := a.mainTarget(p, true)
	if !ok {
		return nil
	}
	items := []shell.MenuItem{
		{Label: "Run '" + c.Name + "'", Run: func() { a.RunMain(p) }},
		{Label: "Debug '" + c.Name + "'", Run: func() { a.DebugMain(p) }},
	}
	if root == a.root {
		verb := "Edit"
		if strings.HasPrefix(c.ID, "detected:") {
			verb = "Save"
		}
		items = append(items, shell.MenuItem{Separator: true},
			shell.MenuItem{Label: verb + " Run Configuration '" + c.Name + "'…", Run: func() { a.EditConfig(c) }})
	}
	return items
}

// modName is lib/platform.ts modifierName.
func (a *Area) modName(m string) string {
	if a.s.Commands.Mac() {
		return map[string]string{"Mod": "⌘", "Alt": "⌥", "Shift": "⇧", "Ctrl": "⌃"}[m]
	}
	if m == "Mod" {
		return "Ctrl"
	}
	return m
}

// ---------- the editors ----------

func (a *Area) markEditorOpened(e files.EditorOpened) {
	if e.Editor == nil || (TestLang(e.Path) == "" && !IsGoProgramFile(e.Path)) {
		return
	}
	if old := a.markEds[e.Path]; old != nil {
		a.dropMarks(old)
	}
	me := &markEditor{path: e.Path, ed: e.Editor}
	a.markEds[e.Path] = me
	a.findMarks(me)
}

func (a *Area) markEditorEdited(e files.Edited) {
	me := a.markEds[e.Path]
	if me == nil {
		return
	}
	if TestLang(me.path) == "" {
		a.findMarks(me) // a regex over the file is cheap (mainGutter.ts)
		return
	}
	if me.timer != nil {
		me.timer.Stop()
	}
	me.timer = time.AfterFunc(markDebounce, func() { a.s.Post(func() { a.findMarks(me) }) })
}

func (a *Area) markEditorClosed(e files.EditorClosed) {
	if me := a.markEds[e.Path]; me != nil {
		a.dropMarks(me)
		delete(a.markEds, e.Path)
	}
}

func (a *Area) dropMarks(me *markEditor) {
	me.closed = true
	if me.timer != nil {
		me.timer.Stop()
	}
}

// findMarks finds the tests (in Go, off the UI goroutine) or func main.
func (a *Area) findMarks(me *markEditor) {
	if me.closed {
		return
	}
	me.gen++
	gen, p, text := me.gen, me.path, me.ed.Text()
	if TestLang(p) == "" {
		me.main = GoMainLine(text)
		a.drawMarks(me, true)
		return
	}
	shell.Go(a.s, func() ([]testrun.Mark, error) { return a.b.TestMarks(p, text), nil }, func(marks []testrun.Mark, _ error) {
		if me.closed || gen != me.gen {
			return // a newer edit asked again
		}
		me.marks = marks
		a.drawMarks(me, true)
	})
}

// testStatus is a test's status in the Tests tab's results, by its full
// name, in the package directory that holds p (runTree.ts statusOf).
func (a *Area) testStatus(p, name string) testrun.Status {
	sess := a.sessions[TestsKey]
	if sess == nil || sess.tree == nil || name == "" {
		return ""
	}
	dir := path.Dir(p)
	var st testrun.Status
	found := false
	sess.tree.walk("", func(n testrun.Node) {
		if !found && n.Test == name && (n.Dir == "" || n.Dir == dir || strings.HasPrefix(dir, n.Dir+"/")) {
			st, found = n.Status, true
		}
	})
	return st
}

// testResultsChanged redraws the test marks whose status changed.
func (a *Area) testResultsChanged() {
	for _, me := range a.markEds {
		if len(me.marks) > 0 {
			a.drawMarks(me, false)
		}
	}
}

var markShapes = map[testrun.Status]editor.MarkShape{
	"": editor.MarkRun, testrun.Running: editor.MarkRunning, testrun.Passed: editor.MarkPassed,
	testrun.Failed: editor.MarkFailed, testrun.Skipped: editor.MarkSkipped, testrun.Cancelled: editor.MarkFailed,
}

// markColor is .cm-test-run's colour per status; --run is not a theme
// variable, --ok stands for it.
func markColor(st testrun.Status) string {
	switch st {
	case testrun.Failed, testrun.Cancelled:
		return "--danger"
	case testrun.Skipped:
		return "--warn"
	case testrun.Running:
		return "--fg-muted"
	}
	return "--ok"
}

// drawMarks sets the editor's marks; unless force, only when a status
// changed (results stream in for every test file).
func (a *Area) drawMarks(me *markEditor, force bool) {
	p := me.path
	if TestLang(p) == "" {
		var ms []editor.GutterMark
		if me.main > 0 && me.main <= me.ed.Doc().Buffer().LineCount() {
			ms = []editor.GutterMark{{Line: me.main - 1, Shape: editor.MarkRun,
				Tooltip: "Run program (" + a.modName("Shift") + "-click: debug, right click: more)",
				Click: func(_ int, m key.Modifiers) {
					if m.Contain(key.ModShift) {
						a.DebugMain(p)
					} else {
						a.RunMain(p)
					}
				},
				Menu: func(int, f32.Point) { a.s.OpenMenu(a.MainMenu(p)) }}}
		}
		me.ed.SetGutterMarks(MarksOwner, ms)
		a.s.Invalidate()
		return
	}
	statuses := make([]testrun.Status, len(me.marks))
	for i, m := range me.marks {
		statuses[i] = a.testStatus(p, m.Name)
	}
	if !force && slices.Equal(statuses, me.drawn) {
		return
	}
	me.drawn = statuses
	debuggable := CanDebugTests(p)
	lines := me.ed.Doc().Buffer().LineCount()
	var ms []editor.GutterMark
	for i, m := range me.marks {
		if m.Line < 1 || m.Line > lines {
			continue
		}
		st := statuses[i]
		ms = append(ms, editor.GutterMark{Line: m.Line - 1, Shape: markShapes[st], Color: markColor(st),
			Tooltip: a.markTooltip(m, st, debuggable),
			Click: func(_ int, mods key.Modifiers) {
				switch {
				case mods.Contain(key.ModShift) && debuggable:
					a.DebugTestMark(p, m)
				case m.Kind == "file" && mods.Contain(key.ModAlt):
					a.RunTestsInPackage(p)
				case m.Kind == "file":
					a.RunTestsInFile(p)
				default:
					a.RunTestAt(p, m.Name)
				}
			},
			Menu: func(int, f32.Point) { a.s.OpenMenu(a.TestMarkMenu(p, m)) }})
	}
	me.ed.SetGutterMarks(MarksOwner, ms)
	a.s.Invalidate()
}

// markTooltip is TestMarker's title.
func (a *Area) markTooltip(m testrun.Mark, st testrun.Status, debuggable bool) string {
	if m.Kind == "file" {
		s := "Run tests in file (" + a.modName("Alt") + "-click: whole package"
		if debuggable {
			s += ", " + a.modName("Shift") + "-click: debug"
		}
		return s + ")"
	}
	s := "Run " + m.Name
	if st != "" {
		s += " — last run: " + string(st)
	}
	if debuggable {
		s += " (" + a.modName("Shift") + "-click: debug, right click: more)"
	}
	return s
}

// ---------- the file tree menu ----------

// treeMenu is fileTreeMenu.ts's entries of this area for one file: run,
// debug and profile its tests, or debug it with Flint's own debugger.
// Extensions' test runners and debuggers are not in the native window yet.
func (a *Area) treeMenu(targets []files.TreeTarget) []shell.MenuItem {
	if len(targets) != 1 || targets[0].IsDir {
		return nil
	}
	p := targets[0].Path
	name := path.Base(p)
	var items []shell.MenuItem
	if lang := TestLang(p); lang != "" {
		items = append(items,
			shell.MenuItem{Label: "Run Tests", Hint: name, Run: func() { a.RunTestsInFile(p) }},
			shell.MenuItem{Label: "Debug Tests", Hint: name, Run: func() { a.DebugTestsInFile(p) }})
		if lang == testrun.LangGo {
			items = append(items, shell.MenuItem{Label: "Profile Tests", Hint: name, Run: func() { a.ProfileTestsInFile(p) }})
		}
	}
	if CanDebugFile(p) {
		items = append(items, shell.MenuItem{Separator: true},
			shell.MenuItem{Label: "Debug File", Hint: DebuggerLabels[BuiltinDebugger(p)], Run: func() { a.DebugFile(p) }})
	}
	return items
}
