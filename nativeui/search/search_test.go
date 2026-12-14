package search

import (
	"errors"
	"image"
	"path/filepath"
	"reflect"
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

	"flint/internal/fuzzy"
	"flint/internal/search"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func init() { debounce = 5 * time.Millisecond }

type startCall struct {
	id    string
	roots []string
	opts  search.Options
}

type fakeBackend struct {
	mu        sync.Mutex
	starts    []startCall
	cancels   int
	replaces  [][]search.ReplaceTarget
	replOpts  []search.Options
	replRes   search.ReplaceResult
	replErr   error
	undos     int
	undoRes   UndoResult
	undoErr   error
	indexed   []string
	findCalls []string
	found     fuzzy.Result
}

func (f *fakeBackend) Start(id string, roots []string, opts search.Options) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, startCall{id, slices.Clone(roots), opts})
}
func (f *fakeBackend) Cancel() { f.mu.Lock(); f.cancels++; f.mu.Unlock() }
func (f *fakeBackend) Replace(opts search.Options, t []search.ReplaceTarget) (search.ReplaceResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replaces = append(f.replaces, t)
	f.replOpts = append(f.replOpts, opts)
	return f.replRes, f.replErr
}
func (f *fakeBackend) UndoReplace() (UndoResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.undos++
	return f.undoRes, f.undoErr
}
func (f *fakeBackend) IndexFiles(root string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.indexed = append(f.indexed, root)
	return 1200, nil
}
func (f *fakeBackend) FindFiles(roots []string, q string, limit int) (fuzzy.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.findCalls = append(f.findCalls, q)
	if q == "boom" {
		return fuzzy.Result{}, errors.New("boom")
	}
	return f.found, nil
}

func (f *fakeBackend) lastStart() (startCall, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.starts) == 0 {
		return startCall{}, 0
	}
	return f.starts[len(f.starts)-1], len(f.starts)
}

func (f *fakeBackend) get(fn func()) { f.mu.Lock(); fn(); f.mu.Unlock() }

// setup installs the area on a test shell with the given folders open.
func setup(t *testing.T, roots ...string) (*shell.Shell, *shelltest.Host, *Area, *fakeBackend) {
	t.Helper()
	s, h := shelltest.New(t, false)
	b := &fakeBackend{}
	var a *Area
	h.Do(func() {
		s.AddPanel(shell.SidePanel{ID: "files", Title: "Files", Order: 10})
		a = Install(s, b)
		if len(roots) > 0 {
			s.SetWorkspace(shell.Workspace{Roots: roots})
		}
	})
	if len(roots) > 0 {
		h.Eventually(t, func() bool { return slices.Equal(a.roots, roots) })
	}
	return s, h, a, b
}

func do[T any](h *shelltest.Host, f func() T) T {
	var v T
	h.Do(func() { v = f() })
	return v
}

func TestInstallRegistersPanelCommandsAndTitleItem(t *testing.T) {
	s, h, _, _ := setup(t)
	h.Do(func() {
		if !slices.Contains(s.Panels(), PanelID) {
			t.Errorf("panels %v", s.Panels())
		}
		for _, id := range []string{"nav.goToFile", "nav.findInFiles", "nav.replaceInFiles", "nav.undoReplace", "view.search"} {
			if _, ok := s.Commands.Get(id); !ok {
				t.Errorf("command %s missing", id)
			}
		}
		if k := s.KeyHint("nav.goToFile"); k != "Ctrl+P" {
			t.Errorf("nav.goToFile keys %q", k)
		}
		if k := s.KeyHint("nav.findInFiles"); k != "Ctrl+Shift+F" {
			t.Errorf("nav.findInFiles keys %q", k)
		}
		c, _ := s.Commands.Get("nav.undoReplace")
		if c.When() {
			t.Error("Undo Last Replace offered before a replace")
		}
	})
}

func TestFindAndReplaceInFilesCommandsShowThePanel(t *testing.T) {
	s, h, a, _ := setup(t, "/p")
	h.Do(func() {
		s.ShowPanel("files")
		s.Commands.Run("nav.findInFiles")
		if id, vis := s.ActivePanel(); id != PanelID || !vis {
			t.Errorf("active panel %q %v", id, vis)
		}
		if !a.p.focusReq {
			t.Error("the query field was not asked to take the focus")
		}
		s.ShowPanel("files")
		s.Commands.Run("nav.replaceInFiles")
		if id, _ := s.ActivePanel(); id != PanelID || !a.Params().ReplaceOn {
			t.Errorf("replace: panel %q, replaceOn %v", id, a.Params().ReplaceOn)
		}
	})
}

func TestTypingSearchesAfterTheDebounceOnce(t *testing.T) {
	_, h, a, b := setup(t, "/p", "/q")
	h.Do(func() {
		a.SetParams(func(q *Query) { q.Query = "fo" })
		a.SetParams(func(q *Query) { q.Query = "foo"; q.CaseSensitive = true; q.Include = "*.go" })
	})
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 1 })
	c, _ := b.lastStart()
	want := search.Options{Query: "foo", CaseSensitive: true, Include: "*.go", MaxResults: 5000}
	if !reflect.DeepEqual(c.opts, want) || !slices.Equal(c.roots, []string{"/p", "/q"}) {
		t.Fatalf("Start(%v, %+v)", c.roots, c.opts)
	}
	// The same query again doesn't search again.
	h.Do(func() {
		a.SetParams(func(q *Query) { q.Query = "fooX" })
		a.SetParams(func(q *Query) { q.Query = "foo" })
	})
	time.Sleep(30 * time.Millisecond)
	if _, n := b.lastStart(); n != 1 {
		t.Fatalf("%d searches, want 1", n)
	}
	// Enter searches at once, even unchanged.
	h.Do(a.Run)
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 2 })
	// Clearing the query cancels and clears.
	h.Do(func() { a.SetParams(func(q *Query) { q.Query = "" }) })
	h.Eventually(t, func() bool { var n int; b.get(func() { n = b.cancels }); return n == 1 })
	if do(h, a.Running) {
		t.Error("still running with an empty query")
	}
}

func TestScopeLimitsTheSearchToItsFolder(t *testing.T) {
	s, h, a, b := setup(t, "/p", "/q")
	h.Do(func() {
		s.ShowPanel("files")
		s.Bus.Publish(FindInFolderRequest{Folder: "/q/src/lib"})
	})
	h.Eventually(t, func() bool { return (a.Params().Include == "src/lib/**") })
	h.Do(func() {
		if p := a.Params(); p.Scope != "/q" || !a.Scoped() {
			t.Errorf("scope %q", p.Scope)
		}
		if id, _ := s.ActivePanel(); id != PanelID {
			t.Errorf("panel %q", id)
		}
		if !a.p.showFilters {
			t.Error("filters hidden with an include glob")
		}
		a.SetParams(func(q *Query) { q.Query = "x" })
	})
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 1 })
	if c, _ := b.lastStart(); !slices.Equal(c.roots, []string{"/q"}) || c.opts.Include != "src/lib/**" {
		t.Fatalf("Start(%v, %+v)", c.roots, c.opts)
	}
	// With one folder there is no scope; the folder itself has no glob.
	_, h1, a1, _ := setup(t, "/p")
	h1.Do(func() {
		a1.FindInFolder("/p")
		if p := a1.Params(); p.Scope != "" || p.Include != "" {
			t.Errorf("one folder: %+v", p)
		}
	})
}

func match(root, path string, line int, text string, ranges ...search.Range) search.Match {
	return search.Match{Root: root, Path: path, Line: line, Text: text, Ranges: ranges}
}

func TestEventsOfTheRunningSearchOnly(t *testing.T) {
	s, h, a, b := setup(t, "/p")
	h.Do(func() { a.SetParams(func(q *Query) { q.Query = "x" }) })
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 1 })
	c, _ := b.lastStart()
	h.Do(func() {
		s.Bus.Publish(Batch{ID: "old", Matches: []search.Match{match("/p", "z.go", 1, "x")}})
		s.Bus.Publish(Batch{ID: c.id, Matches: []search.Match{match("/p", "a.go", 1, "x"), match("/p", "a.go", 4, "xx")}})
		s.Bus.Publish(Batch{ID: c.id, Matches: []search.Match{match("/p", "b/c.go", 2, "x")}})
	})
	h.Eventually(t, func() bool { return (len(a.Matches())) == 3 })
	if st, _ := do2(h, a.Status); st != "Searching… 3 matches" {
		t.Errorf("status %q", st)
	}
	h.Do(func() {
		s.Bus.Publish(Done{ID: "old", Summary: search.Summary{Matches: 99}})
		s.Bus.Publish(Done{ID: c.id, Summary: search.Summary{Matches: 3, Files: 2, Truncated: true, ElapsedMs: 12}})
	})
	h.Eventually(t, func() bool { return !a.Running() })
	if st, isErr := do2(h, a.Status); st != "3 matches in 2 files (truncated) · 12 ms" || isErr {
		t.Errorf("status %q %v", st, isErr)
	}
	h.Do(func() {
		rows := a.visibleRows()
		if len(rows) != 5 || !rows[0].file || rows[0].count != 2 || rows[3].path != "/p/b/c.go" {
			t.Errorf("rows %+v", rows)
		}
		a.ToggleFile("/p/a.go")
		if rows := a.visibleRows(); len(rows) != 3 {
			t.Errorf("collapsed rows %+v", rows)
		}
	})
	// A failed search shows its error.
	h.Do(a.Run)
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 2 })
	c, _ = b.lastStart()
	h.Do(func() { s.Bus.Publish(Done{ID: c.id, Error: "bad regex"}) })
	h.Eventually(t, func() bool { st, isErr := a.Status(); return st == "bad regex" && isErr })
}

func do2[A, B any](h *shelltest.Host, f func() (A, B)) (A, B) {
	var a A
	var b B
	h.Do(func() { a, b = f() })
	return a, b
}

func TestOpenPublishesTheFileAndLine(t *testing.T) {
	s, h, a, _ := setup(t, "/p")
	var got []files.OpenFileRequest
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { got = append(got, r) })
		a.Open(match("/q", "src/a.go", 7, "x"))
		a.Open(match("", "b.go", 2, "x"))
	})
	h.Eventually(t, func() bool { return (len(got)) == 2 })
	want := []files.OpenFileRequest{{Path: filepath.FromSlash("/q/src/a.go"), Line: 7}, {Path: filepath.FromSlash("/p/b.go"), Line: 2}}
	h.Do(func() {
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
	})
}

func TestMatchSpans(t *testing.T) {
	// "\t😀 foo(foo)": the emoji is two UTF-16 units, so "foo" is at 4..7.
	m := match("/p", "a.go", 1, "\t😀 foo(foo)", search.Range{Start: 4, End: 7}, search.Range{Start: 8, End: 11})
	got := matchSpans(m, false)
	want := []span{{"😀 ", spanPlain}, {"foo", spanMark}, {"(", spanPlain}, {"foo", spanMark}, {")", spanPlain}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spans %q", got)
	}
	m.Replacements = []string{"bar", ""}
	got = matchSpans(m, true)
	want = []span{{"😀 ", spanPlain}, {"foo", spanDel}, {"bar", spanIns}, {"(", spanPlain}, {"foo", spanDel}, {")", spanPlain}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("replace spans %q", got)
	}
	// A range in the indentation starts at the text.
	m = match("/p", "a.go", 1, "  ab", search.Range{Start: 0, End: 3})
	if got := matchSpans(m, false); !reflect.DeepEqual(got, []span{{"a", spanMark}, {"b", spanPlain}}) {
		t.Errorf("indented %q", got)
	}
}

func TestReplaceTargets(t *testing.T) {
	r := func(m search.Match, with ...string) search.Match { m.Replacements = with; return m }
	ms := []search.Match{
		r(match("/p", "a.go", 1, "x"), "y"),
		r(match("/p", "a.go", 1, "x x"), "y", "y"), // same line again
		r(match("/p", "a.go", 3, "x"), "y"),
		r(match("/p", "b.go", 1, "x"), "y"),
		r(match("/p", "c.go", 1, "x"), "y"),
		r(match("/p", "d.go", 1, "x"), "y"),
		match("/p", "e.go", 1, "x"), // no replacement
	}
	excluded := map[string]bool{"/p/a.go:3": true, "/p/b.go": true}
	dirty := map[string]bool{filepath.FromSlash("/p/c.go"): true}
	targets, skipped, count := replaceTargets(ms, excluded, dirty)
	want := []search.ReplaceTarget{{Root: "/p", Path: "a.go", Lines: []int{1}}, {Root: "/p", Path: "d.go", Lines: []int{1}}}
	if !reflect.DeepEqual(targets, want) || !slices.Equal(skipped, []string{"/p/c.go"}) || count != 4 {
		t.Errorf("targets %+v skipped %v count %d", targets, skipped, count)
	}
}

func TestReplaceAllAndUndo(t *testing.T) {
	s, h, a, b := setup(t, "/p")
	b.replRes = search.ReplaceResult{Files: 1, Replacements: 2, Undoable: true}
	b.undoRes = UndoResult{Restored: 1}
	h.Do(func() {
		a.SetParams(func(q *Query) { q.Query = "x"; q.ReplaceOn = true; q.Replace = "y" })
	})
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 1 })
	c, _ := b.lastStart()
	if !c.opts.ReplaceOn || c.opts.Replace != "y" {
		t.Fatalf("search not in replace mode: %+v", c.opts)
	}
	// Nothing found: nothing to replace.
	h.Do(a.ReplaceAll)
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Nothing to replace") })

	m1 := match("/p", "a.go", 1, "x x")
	m1.Replacements = []string{"y", "y"}
	m2 := match("/p", "dirty.go", 2, "x")
	m2.Replacements = []string{"y"}
	h.Do(func() {
		s.Bus.Publish(Batch{ID: c.id, Matches: []search.Match{m1, m2}})
		s.Bus.Publish(Done{ID: c.id})
		s.RegisterTabKind(shell.TabKind{ID: files.TabKind})
		s.OpenTab(shell.Tab{ID: files.TabID("/p/dirty.go"), Kind: files.TabKind, Title: "dirty.go", Path: filepath.FromSlash("/p/dirty.go"), Dirty: true})
	})
	h.Eventually(t, func() bool { return !a.Running() && len(a.Matches()) == 2 })
	h.Do(a.ReplaceAll)
	h.Eventually(t, func() bool { var n int; b.get(func() { n = len(b.replaces) }); return n == 1 })
	b.get(func() {
		if want := []search.ReplaceTarget{{Root: "/p", Path: "a.go", Lines: []int{1}}}; !reflect.DeepEqual(b.replaces[0], want) {
			t.Errorf("targets %+v", b.replaces[0])
		}
		if o := b.replOpts[0]; o.Replace != "y" || o.MaxResults != 0 || o.Query != "x" {
			t.Errorf("replace options %+v", o)
		}
	})
	h.Eventually(t, func() bool {
		return slices.Contains(s.Toasts(), "Replaced 2 of 2 in 1 files · 1 skipped (edited or changed since the search)")
	})
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 2 }) // searched again
	h.Do(func() {
		c, _ := s.Commands.Get("nav.undoReplace")
		if l := a.LastReplace(); l == nil || !l.Undoable || !c.When() {
			t.Errorf("last replace %+v", l)
		}
		s.Commands.Run("nav.undoReplace")
	})
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Restored 1 files") })
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 3 })
	if do(h, a.LastReplace) != nil {
		t.Error("undo kept the last replace")
	}
	// A failing undo says why.
	b.get(func() { b.undoErr = errors.New("nothing to undo") })
	h.Do(a.UndoReplace)
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "nothing to undo") })
}

func TestReplaceOnlyDirtyFilesAsksToSave(t *testing.T) {
	s, h, a, b := setup(t, "/p")
	h.Do(func() { a.SetParams(func(q *Query) { q.Query = "x"; q.ReplaceOn = true }) })
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 1 })
	c, _ := b.lastStart()
	m := match("/p", "a.go", 1, "x")
	m.Replacements = []string{""}
	h.Do(func() {
		s.Bus.Publish(Batch{ID: c.id, Matches: []search.Match{m}})
		s.RegisterTabKind(shell.TabKind{ID: files.TabKind})
		s.OpenTab(shell.Tab{ID: "file:a", Kind: files.TabKind, Path: filepath.FromSlash("/p/a.go"), Dirty: true})
	})
	h.Eventually(t, func() bool { return len(a.Matches()) == 1 })
	h.Do(a.ReplaceAll)
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Save or revert the edited files first") })
}

func TestQuickOpen(t *testing.T) {
	s, h, a, b := setup(t, "/p", "/q")
	h.Eventually(t, func() bool { return a.FileCount() == 2400 })
	b.get(func() {
		if !slices.Equal(b.indexed, []string{"/p", "/q"}) {
			t.Errorf("indexed %v", b.indexed)
		}
		b.found = fuzzy.Result{Total: 2, Matches: []fuzzy.Match{
			{Path: "q/src/main.go", Indices: []int{2, 6, 7}, Root: "/q", Offset: 2},
			{Path: "p/README.md", Indices: []int{0}, Root: "/p", Offset: 2},
		}}
	})
	h.Do(func() { s.Commands.Run("nav.goToFile") })
	h.Eventually(t, func() bool { var n int; b.get(func() { n = len(b.findCalls) }); return n == 1 })
	if !do(h, s.PickerOpen) {
		t.Fatal("no picker")
	}
	var items []shell.PickItem
	h.Do(func() { a.findFiles("mai", func(it []shell.PickItem) { items = it }) })
	h.Eventually(t, func() bool { return (len(items)) == 2 })
	var opened []files.OpenFileRequest
	h.Do(func() {
		if it := items[0]; it.Label != "main.go" || !slices.Equal(it.Positions, []int{0, 1}) || it.Detail != "q/src/main.go" {
			t.Errorf("item %+v", it)
		}
		shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
		items[0].Run()
	})
	h.Eventually(t, func() bool { return (len(opened)) == 1 })
	if want := filepath.FromSlash("/q/src/main.go"); opened[0].Path != want || opened[0].Line != 0 {
		t.Errorf("opened %+v", opened[0])
	}
	// An error lists nothing.
	items = []shell.PickItem{{}}
	h.Do(func() { a.findFiles("boom", func(it []shell.PickItem) { items = it }) })
	h.Eventually(t, func() bool { return (items == nil) })
}

func TestQuickOpenWithoutFolder(t *testing.T) {
	s, h, a, b := setup(t)
	h.Do(func() { s.Commands.Run("nav.goToFile") })
	called := false
	h.Do(func() { a.findFiles("x", func(it []shell.PickItem) { called = it == nil }) })
	if !called || !do(h, s.PickerOpen) {
		t.Error("no empty answer without a folder")
	}
	b.get(func() {
		if len(b.findCalls) != 0 || len(b.indexed) != 0 {
			t.Errorf("backend called without a folder: %v %v", b.findCalls, b.indexed)
		}
	})
}

func TestHelpers(t *testing.T) {
	if g := groupThousands(1234567); g != "1,234,567" {
		t.Error(g)
	}
	if g := groupThousands(999); g != "999" {
		t.Error(g)
	}
	if g := folderGlob("/p", "/p/a/b"); g != "a/b/**" {
		t.Error(g)
	}
	if p := matchPath(fuzzy.Match{Path: "a/b.go"}, "/r"); p != filepath.FromSlash("/r/a/b.go") {
		t.Error(p)
	}
}

// ---- the panel through Gio's input router ----

type ui struct {
	t   *testing.T
	h   *shelltest.Host
	a   *Area
	r   input.Router
	ops op.Ops
	now time.Time
}

func newUI(t *testing.T, h *shelltest.Host, a *Area) *ui {
	return &ui{t: t, h: h, a: a, now: time.Unix(1000, 0)}
}

// frame lays out w (on the UI goroutine).
func (u *ui) frame(w func(gtx layout.Context)) {
	u.h.Do(func() {
		u.ops.Reset()
		u.now = u.now.Add(20 * time.Millisecond)
		gtx := layout.Context{Ops: &u.ops, Source: u.r.Source(), Constraints: layout.Exact(image.Pt(320, 600)), Now: u.now,
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		w(gtx)
		u.r.Frame(&u.ops)
	})
}

func (u *ui) panel(gtx layout.Context) { u.a.p.Layout(gtx) }

func (u *ui) frames(n int, w func(gtx layout.Context)) {
	for range n {
		u.frame(w)
	}
}

func (u *ui) click(w func(gtx layout.Context), x, y float32) {
	p := f32.Pt(x, y)
	u.h.Do(func() {
		u.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: p},
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: p, Buttons: pointer.ButtonPrimary},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p})
	})
	u.frames(2, w)
}

func TestPanelTypingFocusAndReplaceKey(t *testing.T) {
	s, h, a, b := setup(t, "/p")
	u := newUI(t, h, a)
	u.frames(2, u.panel)
	h.Do(func() { s.FocusPanel(PanelID) })
	u.frames(2, u.panel)
	h.Do(func() {
		if !a.p.query.Focused(layout.Context{Source: u.r.Source()}) {
			t.Fatal("⇧⌘F didn't focus the query field")
		}
		u.r.Queue(key.EditEvent{Text: "needle"})
	})
	u.frames(2, u.panel)
	if q := do(h, a.Params).Query; q != "needle" {
		t.Fatalf("query %q", q)
	}
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 1 })
	// Focusing again selects the text, so typing replaces it.
	h.Do(func() { s.FocusPanel(PanelID) })
	u.frames(2, u.panel)
	h.Do(func() {
		if a0, b0 := a.p.query.Selection(); a0 != 0 || b0 != 6 {
			t.Errorf("selection %d..%d", a0, b0)
		}
	})
	// Mod+Enter in the replace field replaces.
	h.Do(func() { a.SetParams(func(q *Query) { q.ReplaceOn = true }) })
	u.frames(2, u.panel)
	u.frame(func(gtx layout.Context) { a.p.replace.Focus(gtx); u.panel(gtx) })
	u.frames(1, u.panel)
	h.Do(func() { u.r.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModShortcut, State: key.Press}) })
	u.frames(2, u.panel)
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Nothing to replace") })
}

func TestPanelResultClicks(t *testing.T) {
	s, h, a, b := setup(t, "/p")
	h.Do(func() { a.SetParams(func(q *Query) { q.Query = "x"; q.ReplaceOn = true }) })
	h.Eventually(t, func() bool { _, n := b.lastStart(); return n == 1 })
	c, _ := b.lastStart()
	var opened []files.OpenFileRequest
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
		s.Bus.Publish(Batch{ID: c.id, Matches: []search.Match{match("/p", "a.go", 3, "x := 1", search.Range{Start: 0, End: 1})}})
	})
	h.Eventually(t, func() bool { return len(a.Matches()) == 1 })
	u := newUI(t, h, a)
	results := func(gtx layout.Context) { a.p.results(gtx) }
	u.frames(2, results)
	u.click(results, 150, 33) // the match row (22..44)
	h.Eventually(t, func() bool { return (len(opened)) == 1 })
	if opened[0].Line != 3 || !strings.HasSuffix(opened[0].Path, "a.go") {
		t.Errorf("opened %+v", opened[0])
	}
	u.click(results, 150, 11) // the file row folds it
	if n := do(h, func() int { return len(a.visibleRows()) }); n != 1 {
		t.Errorf("rows after folding: %d", n)
	}
	// In replace mode a tick leads each row; unticking a file leaves it out.
	u.click(results, 34, 11) // the file's tick (8 + 18 dp)
	if !do(h, func() bool { return a.Excluded("/p/a.go") }) {
		t.Error("clicking the file's tick didn't untick it")
	}
	if n := do(h, func() int { return len(a.visibleRows()) }); n != 1 {
		t.Errorf("the tick also folded or unfolded: %d rows", n)
	}
}
