package editor

import (
	"fmt"
	"image"
	"reflect"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"flint/nativeui/editor/buffer"
)

func pos(l, c int) buffer.Pos { return buffer.Pos{Line: l, Col: c} }

func sel(h *harness) (buffer.Pos, buffer.Pos) { return h.ed.doc.PrimaryCursor().Range() }

func (h *harness) move(x, y float32) {
	h.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, y), Time: time.Duration(h.now.UnixNano())})
	h.frame()
}

func (h *harness) wait(d time.Duration) {
	h.now = h.now.Add(d)
	h.frame()
}

// Search.

func TestSearchPanelKeys(t *testing.T) {
	h := newHarness(t, "foo bar foo\nbaz Foo\n")
	// Mod-f with a selection seeds the query and opens the panel.
	h.cursors(buffer.Cursor{Anchor: pos(0, 0), Head: pos(0, 3), Goal: -1})
	h.key("F", key.ModShortcut) // the field has the focus in the same frame
	if !h.ed.SearchOpen() || h.ed.Query().Search != "foo" {
		t.Fatalf("open: %v %q", h.ed.SearchOpen(), h.ed.Query().Search)
	}
	if !h.r.Source().Focused(&h.ed.search.find) {
		t.Fatal("the find field should have the focus")
	}
	if h.ed.panelHeight() == 0 || h.ed.size.Y != h.size.Y-h.ed.panelHeight() {
		t.Fatal("the panel takes room at the bottom")
	}
	// Enter in the field: next; Shift+Enter: previous (wrapping).
	h.key(key.NameReturn, 0)
	if f, to := sel(h); f != pos(0, 8) || to != pos(0, 11) {
		t.Fatalf("next: %v %v", f, to)
	}
	h.key(key.NameReturn, 0)
	if f, _ := sel(h); f != pos(1, 4) {
		t.Fatalf("next, case-insensitive: %v", f)
	}
	h.key(key.NameReturn, 0)
	if f, _ := sel(h); f != pos(0, 0) {
		t.Fatalf("wrap: %v", f)
	}
	h.key(key.NameReturn, key.ModShift)
	if f, _ := sel(h); f != pos(1, 4) {
		t.Fatalf("previous wraps: %v", f)
	}
	// Typing in the field changes the query.
	h.r.Queue(key.EditEvent{Range: key.Range{Start: 3, End: 3}, Text: " "})
	h.frame()
	if h.ed.Query().Search != "foo " {
		t.Fatalf("typed: %q", h.ed.Query().Search)
	}
	// Escape closes it and gives the focus back.
	h.key(key.NameEscape, 0)
	h.frame()
	if h.ed.SearchOpen() || !h.ed.Focused() {
		t.Fatalf("escape: open %v focused %v", h.ed.SearchOpen(), h.ed.Focused())
	}
	// F3 / Mod-g in the editor.
	h.ed.SetSearchQuery(SearchQuery{Search: "bar"})
	h.key(key.NameF3, 0)
	if f, _ := sel(h); f != pos(0, 4) {
		t.Fatalf("F3: %v", f)
	}
	h.ed.SetSearchQuery(SearchQuery{Search: "foo", CaseSensitive: true})
	h.key("G", key.ModShortcut|key.ModShift)
	if f, _ := sel(h); f != pos(0, 0) {
		t.Fatalf("Shift-Mod-g: %v", f)
	}
}

func TestSearchQueries(t *testing.T) {
	h := newHarness(t, "foo foobar Foo\nx1 y22 z333\n")
	count := func(q SearchQuery) int {
		h.ed.SetSearchQuery(q)
		return len(h.ed.SearchMatches())
	}
	if n := count(SearchQuery{Search: "foo"}); n != 3 {
		t.Errorf("plain: %d", n)
	}
	if n := count(SearchQuery{Search: "foo", CaseSensitive: true}); n != 2 {
		t.Errorf("case: %d", n)
	}
	if n := count(SearchQuery{Search: "foo", WholeWord: true}); n != 2 {
		t.Errorf("word: %d", n)
	}
	if n := count(SearchQuery{Search: `\d+`, Regexp: true}); n != 3 {
		t.Errorf("regexp: %d", n)
	}
	if n := count(SearchQuery{Search: `Foo\nx1`}); n != 1 {
		t.Errorf(`\n unquoted: %d`, n)
	}
	if n := count(SearchQuery{Search: `(`, Regexp: true}); n != 0 || (SearchQuery{Search: `(`, Regexp: true}).Valid() {
		t.Errorf("invalid regexp: %d", n)
	}
}

func TestReplace(t *testing.T) {
	h := newHarness(t, "a1 b2 a3\n")
	h.ed.SetSearchQuery(SearchQuery{Search: `a(\d)`, Replace: `<$1$&$$>`, Regexp: true})
	if n := h.ed.ReplaceAll(); n != 2 {
		t.Fatalf("replaced %d", n)
	}
	if h.line(0) != "<1a1$> b2 <3a3$>" {
		t.Fatalf("got %q", h.line(0))
	}
	// Replace all is one undo step.
	h.key("Z", key.ModShortcut)
	if h.line(0) != "a1 b2 a3" {
		t.Fatalf("undo: %q", h.line(0))
	}
	// Replace next: first selects the match, then replaces it and selects the next.
	h.ed.SetSearchQuery(SearchQuery{Search: "a", Replace: `x\ty`})
	h.cursors(caret(0, 0))
	h.ed.ReplaceNext()
	// The selection isn't a match yet: the first call selects the next one.
	if f, to := sel(h); f != pos(0, 0) || to != pos(0, 1) || h.line(0) != "a1 b2 a3" {
		t.Fatalf("select: %v %v %q", f, to, h.line(0))
	}
	h.ed.ReplaceNext()
	if h.line(0) != "x\ty1 b2 a3" {
		t.Fatalf("replace next: %q", h.line(0))
	}
	if f, _ := sel(h); f != pos(0, 8) {
		t.Fatalf("next selected: %v", f)
	}
}

func TestSelectOccurrences(t *testing.T) {
	h := newHarness(t, "ab x ab y ab\n")
	h.cursors(caret(0, 1))
	h.key("D", key.ModShortcut) // selects the word
	if f, to := sel(h); f != pos(0, 0) || to != pos(0, 2) {
		t.Fatalf("Mod-d word: %v %v", f, to)
	}
	h.key("D", key.ModShortcut)
	h.key("D", key.ModShortcut)
	if n := len(h.ed.doc.Cursors()); n != 3 {
		t.Fatalf("Mod-d x3: %d cursors", n)
	}
	h.cursors(buffer.Cursor{Anchor: pos(0, 5), Head: pos(0, 7), Goal: -1})
	h.key("L", key.ModShortcut|key.ModShift)
	if n := len(h.ed.doc.Cursors()); n != 3 || h.ed.doc.PrimaryCursor().Anchor != pos(0, 5) {
		t.Fatalf("Mod-Shift-l: %d, primary %v", n, h.ed.doc.PrimaryCursor())
	}
	h.ed.SetSearchQuery(SearchQuery{Search: "ab"})
	h.cursors(caret(0, 0))
	if !h.ed.SelectAllMatches() || len(h.ed.doc.Cursors()) != 3 {
		t.Fatal("select all matches")
	}
}

func TestGotoLine(t *testing.T) {
	h := newHarness(t, strings.Repeat("line\n", 100))
	for _, c := range []struct {
		spec string
		want buffer.Pos
	}{{"10", pos(9, 0)}, {"10:3", pos(9, 2)}, {"+5", pos(14, 0)}, {"-4", pos(10, 0)}, {"50%", pos(50, 0)} /* round(101 lines * 0.5) */, {"999", pos(100, 0)}} {
		if !h.ed.GotoLine(c.spec) || h.head() != c.want {
			t.Fatalf("%q: %v, want %v", c.spec, h.head(), c.want)
		}
	}
	h.key("G", key.ModShortcut|key.ModAlt)
	h.frame()
	h.r.Queue(key.EditEvent{Range: key.Range{}, Text: "3"})
	h.frame()
	h.key(key.NameReturn, 0)
	h.frame()
	if h.head() != pos(2, 0) || h.ed.search.goTo {
		t.Fatalf("Mod-Alt-g prompt: %v", h.head())
	}
}

// Diagnostics.

func TestDiagnostics(t *testing.T) {
	h := newHarness(t, "package x\n\nfunc f() {\n\tbad()\n}\n")
	w0 := h.ed.gutterW
	ran := false
	h.ed.SetDiagnostics([]Diagnostic{
		{From: pos(3, 1), To: pos(3, 4), Severity: SeverityError, Message: "undefined: bad", Source: "compiler",
			Actions: []DiagnosticAction{{Name: "Quick fix…", Run: func() { ran = true }}}},
		{From: pos(0, 8), To: pos(0, 8), Severity: SeverityHint, Message: "hint"},
	})
	h.frame()
	if h.ed.gutterW <= w0 {
		t.Fatal("the lint column should widen the gutter")
	}
	if d := h.ed.Diagnostics()[0]; d.To != pos(0, 9) {
		t.Fatalf("empty range widened: %v", d)
	}
	// F8: the next diagnostic is selected, wrapping.
	h.cursors(caret(1, 0))
	h.key(key.NameF8, 0)
	if f, to := sel(h); f != pos(3, 1) || to != pos(3, 4) {
		t.Fatalf("F8: %v %v", f, to)
	}
	h.key(key.NameF8, 0)
	if f, _ := sel(h); f != pos(0, 8) {
		t.Fatalf("F8 wraps: %v", f)
	}
	// Hover: the message after the pointer rests 300 ms.
	h.move(h.xOf(pos(3, 2)), h.yOf(3))
	if _, ok := h.ed.HoverShown(); ok {
		t.Fatal("shown before the delay")
	}
	h.wait(lintHoverTime)
	txt, ok := h.ed.HoverShown()
	if !ok || !strings.Contains(txt, "undefined: bad") {
		t.Fatalf("hover: %q %v", txt, ok)
	}
	// The action button runs.
	var act image.Rectangle
	for _, p := range h.ed.popups {
		if p.kind == popHover && len(p.rows) > 0 {
			act = p.rows[0]
		}
	}
	if act.Empty() {
		t.Fatal("no action row")
	}
	c := act.Min.Add(act.Size().Div(2))
	h.click(float32(c.X), float32(c.Y), 0)
	if !ran {
		t.Fatal("action not run")
	}
	// Edits above move the diagnostics.
	h.cursors(caret(1, 0))
	h.key(key.NameReturn, 0)
	if d := h.ed.DiagnosticsAt(pos(4, 2)); len(d) != 1 {
		t.Fatalf("moved: %v", h.ed.Diagnostics())
	}
	// The gutter marker's tooltip.
	h.move(h.ed.cols.lintX+2, h.yOf(4))
	h.wait(lintHoverTime)
	if txt, ok := h.ed.HoverShown(); !ok || !strings.Contains(txt, "undefined") {
		t.Fatalf("gutter hover: %q", txt)
	}
}

// Completion.

func TestFuzzy(t *testing.T) {
	type r struct {
		word string
		ok   bool
	}
	score := func(p, w string) float64 {
		s, _, ok := fuzzy(p, w)
		if !ok {
			return -1e9
		}
		return s
	}
	if !(score("foo", "foo") > score("foo", "foobar")) || !(score("foo", "foobar") > score("foo", "xfoo")) {
		t.Fatal("exact > prefix > inside")
	}
	if !(score("fb", "fooBar") > score("fb", "xfxb")) {
		t.Fatal("by word")
	}
	if _, _, ok := fuzzy("x", "abc"); ok {
		t.Fatal("one character must match the start")
	}
	if _, m, ok := fuzzy("Pr", "Println"); !ok || !reflect.DeepEqual(m, []int{0, 2}) {
		t.Fatalf("matched %v", m)
	}
	if s, _, ok := fuzzy("pr", "Println"); !ok || s >= score("Pr", "Println") {
		t.Fatal("case fold costs")
	}
}

func TestCompletion(t *testing.T) {
	h := newHarness(t, "package x\n\n")
	var asked []buffer.Pos
	var explicit []bool
	h.ed.Hooks.Complete = func(p buffer.Pos, ex bool) { asked = append(asked, p); explicit = append(explicit, ex) }
	h.cursors(caret(2, 0))
	h.typeText("f")
	h.frame()
	if len(asked) != 1 || asked[0] != pos(2, 1) || explicit[0] {
		t.Fatalf("asked %v %v", asked, explicit)
	}
	items := []CompletionItem{
		{Label: "format", Type: "function", Boost: 0},
		{Label: "fmt", Type: "namespace", Detail: "package", Boost: -0.1},
		{Label: "Fprintf", Type: "function", Info: "Fprintf formats…", Boost: -0.2},
	}
	h.ed.ShowCompletions(pos(2, 0), items, false)
	h.frame()
	labels, ok := h.ed.CompletionOpen()
	if !ok || len(labels) != 3 {
		t.Fatalf("open: %v", labels)
	}
	h.typeText("m")
	h.frame()
	// A two-letter pattern with a gap doesn't match (FuzzyMatcher: "fm"
	// misses "format"); three letters may.
	if labels, _ = h.ed.CompletionOpen(); !reflect.DeepEqual(labels, []string{"fmt"}) {
		t.Fatalf("filtered %v", labels)
	}
	h.typeText("t")
	h.frame()
	labels, _ = h.ed.CompletionOpen()
	if !reflect.DeepEqual(labels, []string{"fmt", "format"}) {
		t.Fatalf("filtered %v", labels)
	}
	if len(asked) != 1 {
		t.Fatal("a complete list is filtered, not asked again")
	}
	h.key(key.NameDownArrow, 0)
	if h.ed.CompletionSelected() != 1 {
		t.Fatal("down")
	}
	h.key(key.NameDownArrow, 0)
	if h.ed.CompletionSelected() != 0 {
		t.Fatal("down wraps")
	}
	h.key(key.NameReturn, 0)
	if h.line(2) != "fmt" {
		t.Fatalf("accept: %q", h.line(2))
	}
	if _, ok := h.ed.CompletionOpen(); ok {
		t.Fatal("still open")
	}
	// Ctrl-Space asks explicitly; Escape closes; a click accepts.
	h.key(key.NameSpace, key.ModCtrl)
	if !explicit[len(explicit)-1] {
		t.Fatal("Ctrl-Space not explicit")
	}
	h.typeText(".")
	h.frame()
	if asked[len(asked)-1] != pos(2, 4) {
		t.Fatalf("'.' triggers: %v", asked)
	}
	h.ed.ShowCompletions(pos(2, 4), []CompletionItem{{Label: "Println", Apply: "Println"}, {Label: "Printf"}}, false)
	h.frame()
	h.key(key.NameEscape, 0)
	if _, ok := h.ed.CompletionOpen(); ok {
		t.Fatal("escape")
	}
	h.ed.ShowCompletions(pos(2, 4), []CompletionItem{{Label: "Println"}, {Label: "Printf"}}, false)
	h.frame()
	// Sorted by score, then label: Printf first.
	if labels, _ := h.ed.CompletionOpen(); !reflect.DeepEqual(labels, []string{"Printf", "Println"}) {
		t.Fatalf("order %v", labels)
	}
	var row image.Rectangle
	for _, p := range h.ed.popups {
		if p.kind == popCompletion && len(p.rows) > 1 {
			row = p.rows[0]
		}
	}
	c := row.Min.Add(row.Size().Div(2))
	h.click(float32(c.X), float32(c.Y), 0)
	if h.line(2) != "fmt.Printf" {
		t.Fatalf("click: %q", h.line(2))
	}
	// One undo step per accepted completion.
	h.key("Z", key.ModShortcut)
	if h.line(2) != "fmt." {
		t.Fatalf("undo: %q", h.line(2))
	}
}

// Hover (language server) and signature help.

func TestHoverHook(t *testing.T) {
	h := newHarness(t, "package x\n\nvar v = 1\n")
	var asked []buffer.Pos
	h.ed.Hooks.Hover = func(p buffer.Pos) { asked = append(asked, p) }
	h.move(h.xOf(pos(2, 4)), h.yOf(2))
	h.wait(lintHoverTime)
	if len(asked) != 0 {
		t.Fatal("asked before 350 ms")
	}
	h.wait(lspHoverTime - lintHoverTime)
	if len(asked) != 1 || asked[0] != pos(2, 4) {
		t.Fatalf("asked %v", asked)
	}
	h.ed.ShowHover(pos(0, 0), "stale")
	if _, ok := h.ed.HoverShown(); ok {
		t.Fatal("an answer for another position is dropped")
	}
	h.ed.ShowHover(pos(2, 4), "```go\nvar v int\n```")
	h.frame()
	if txt, ok := h.ed.HoverShown(); !ok || txt != "var v int" {
		t.Fatalf("hover %q", txt)
	}
	// The Markdown hook draws it when set.
	var md string
	h.ed.HoverRenderer = func(gtx layout.Context, s string) layout.Dimensions {
		md = s
		return layout.Dimensions{Size: image.Pt(100, 20)}
	}
	h.frame()
	if md != "```go\nvar v int\n```" {
		t.Fatalf("renderer got %q", md)
	}
	// A key press elsewhere (typing) hides it.
	h.typeText("x")
	h.frame()
	if _, ok := h.ed.HoverShown(); ok {
		t.Fatal("edit should hide the hover")
	}
}

func TestSignatureHelp(t *testing.T) {
	h := newHarness(t, "package x\n\nfunc g() { f }\n")
	var asked []bool
	h.ed.Hooks.Signature = func(p buffer.Pos, ex bool) { asked = append(asked, ex) }
	h.cursors(caret(2, 12))
	h.typeText("(")
	h.frame()
	if len(asked) != 1 || asked[0] {
		t.Fatalf("asked %v", asked)
	}
	help := &SignatureHelp{Signatures: []Signature{{Label: "f(a int, b string)", Parameters: []SignatureParam{{Start: 2, End: 7}, {Start: 9, End: 17, Documentation: "b's doc"}}}}, ActiveParameter: 1}
	h.ed.ShowSignature(help)
	h.frame()
	if l, a, ok := h.ed.SignatureShown(); !ok || l != "f(a int, b string)" || a != "b string" {
		t.Fatalf("shown %q %q", l, a)
	}
	// Moving the cursor while open asks again.
	h.key(key.NameLeftArrow, 0)
	if len(asked) != 2 {
		t.Fatalf("follow: %v", asked)
	}
	// Escape closes it (lib/lsp.ts keymap).
	h.ed.sig.askedAt = h.head()
	h.ed.ShowSignature(help)
	h.key(key.NameEscape, 0)
	if _, _, ok := h.ed.SignatureShown(); ok {
		t.Fatal("escape")
	}
	h.key(key.NameSpace, key.ModShortcut|key.ModShift)
	if !asked[len(asked)-1] {
		t.Fatal("Mod-Shift-Space is explicit")
	}
	h.ed.SetSignatureTriggers([]string{"<"})
	n := len(asked)
	h.typeText("(")
	h.frame()
	if len(asked) != n {
		t.Fatal("( is no trigger any more")
	}
}

// Gutter.

func TestGutterColumns(t *testing.T) {
	h := newHarness(t, "a\nb\nc\nd\n")
	w0 := h.ed.gutterW
	var blamed, toggled []int
	var moved []int
	h.ed.Hooks.BlameClick = func(l int) { blamed = append(blamed, l) }
	h.ed.Hooks.ToggleBreakpoint = func(l int) { toggled = append(toggled, l) }
	h.ed.Hooks.BreakpointsMoved = func(ls []int) { moved = ls }
	h.ed.SetBlame([]BlameEntry{{Label: "abc1234 Ann"}, {Label: "def5678 Bob"}, {}, {Label: "Not Committed Yet", Uncommitted: true}})
	h.ed.SetBreakpointColumn(true)
	h.ed.SetBreakpoints([]int{2, 1})
	h.ed.SetGitMarks([]GitMark{{Line: 0, Kind: LineAdded}, {Line: 3, Kind: LineModified}})
	h.ed.SetPausedLine(2)
	h.frame()
	c := h.ed.cols
	if h.ed.gutterW <= w0 || c.blameW == 0 || c.bpW == 0 || c.numX != c.blameW || c.foldX < c.numX || c.bpX < c.foldX || c.gitX < c.bpX {
		t.Fatalf("columns %+v", c)
	}
	h.click(c.blameX+5, h.yOf(1), 0)
	h.click(c.blameX+5, h.yOf(2), 0) // no entry: no click
	h.click(c.bpX+3, h.yOf(3), 0)
	if !reflect.DeepEqual(blamed, []int{1}) || !reflect.DeepEqual(toggled, []int{3}) {
		t.Fatalf("blame %v breakpoints %v", blamed, toggled)
	}
	if h.head() != pos(0, 0) {
		t.Fatal("gutter clicks don't move the cursor")
	}
	// Edits move the marks.
	h.cursors(caret(0, 0))
	h.key(key.NameReturn, 0)
	if !reflect.DeepEqual(h.ed.Breakpoints(), []int{2, 3}) || h.ed.gut.paused != 3 || h.ed.gut.git[1].Line != 4 {
		t.Fatalf("after Enter: bp %v paused %d git %v", h.ed.Breakpoints(), h.ed.gut.paused, h.ed.gut.git)
	}
	if !reflect.DeepEqual(moved, []int{2, 3}) {
		t.Fatalf("moved hook: %v", moved)
	}
	if b, ok := h.ed.BlameAt(2); !ok || b.Label != "def5678 Bob" {
		t.Fatalf("blame moved: %v", h.ed.gut.blame)
	}
	// Blame hover tooltip.
	h.ed.SetBlame([]BlameEntry{{Label: "abc", Tooltip: "abc1234 Ann: fix"}})
	h.frame()
	h.move(h.ed.cols.blameX+5, h.yOf(0))
	h.wait(lintHoverTime)
	if txt, ok := h.ed.HoverShown(); !ok || txt != "abc1234 Ann: fix" {
		t.Fatalf("blame tooltip %q", txt)
	}
	var menu int = -1
	h.ed.Hooks.GutterMenu = func(l int, _ f32.Point) { menu = l }
	h.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: f32.Pt(h.ed.cols.numX+2, h.yOf(1))},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(h.ed.cols.numX+2, h.yOf(1))})
	h.frame()
	if menu != 1 {
		t.Fatalf("gutter menu %d", menu)
	}
	h.ed.SetBlame(nil)
	h.frame()
	if h.ed.BlameShown() || h.ed.cols.blameW != 0 {
		t.Fatal("blame off")
	}
}

// Edits from outside.

func TestApplyEdits(t *testing.T) {
	h := newHarness(t, "func f(){\nx:=1\n}\n")
	h.cursors(caret(1, 3))
	n := h.ed.ApplyEdits([]buffer.Edit{
		{From: pos(0, 8), To: pos(0, 8), Text: " "},
		{From: pos(1, 0), To: pos(1, 0), Text: "\t"},
		{From: pos(1, 1), To: pos(1, 3), Text: " := "},
		{From: pos(2, 0), To: pos(2, 1), Text: "}"}, // no change: dropped
	})
	if n != 3 || h.ed.Text() != "func f() {\n\tx := 1\n}\n" {
		t.Fatalf("%d %q", n, h.ed.Text())
	}
	if h.head() != pos(1, 6) {
		t.Fatalf("cursor mapped to %v", h.head())
	}
	h.key("Z", key.ModShortcut)
	if h.ed.Text() != "func f(){\nx:=1\n}\n" {
		t.Fatalf("one undo step: %q", h.ed.Text())
	}
	h.ed.SetText("a😀b\n")
	if p := h.ed.PosFromUTF16(0, 3); p != pos(0, 5) {
		t.Fatalf("utf16 → %v", p)
	}
	if l, c := h.ed.UTF16Pos(pos(0, 6)); l != 0 || c != 4 {
		t.Fatalf("→ utf16 %d", c)
	}
}

// Language server keys and clicks.

func TestLSPKeys(t *testing.T) {
	h := newHarness(t, "package x\n\nvar v = w\n")
	var got []string
	at := func(name string) func(buffer.Pos) {
		return func(p buffer.Pos) { got = append(got, name+":"+fmtPos(p)) }
	}
	h.ed.Hooks.Definition = at("def")
	h.ed.Hooks.FindUsages = at("usages")
	h.ed.Hooks.Rename = at("rename")
	h.ed.Hooks.Implementation = at("impl")
	h.ed.Hooks.TypeDefinition = at("type")
	h.ed.Hooks.Format = func() { got = append(got, "format") }
	h.ed.Hooks.OrganizeImports = func() { got = append(got, "imports") }
	h.ed.Hooks.Outline = func() { got = append(got, "outline") }
	h.ed.Hooks.ProblemsPanel = func() { got = append(got, "problems") }
	h.ed.Hooks.CodeActions = func(f, t buffer.Pos, p f32.Point) { got = append(got, "actions:"+fmtPos(f)+fmtPos(t)) }
	h.cursors(caret(2, 4))
	keys := []struct {
		n key.Name
		m key.Modifiers
	}{
		{"B", key.ModShortcut}, {key.NameF12, 0}, {key.NameF7, key.ModAlt}, {key.NameF12, key.ModShift},
		{key.NameF2, 0}, {key.NameF6, key.ModShift}, {"B", key.ModShortcut | key.ModAlt}, {"B", key.ModShortcut | key.ModShift},
		{"L", key.ModShortcut | key.ModAlt}, {"F", key.ModShift | key.ModAlt}, {"O", key.ModShift | key.ModAlt},
		{key.NameF12, key.ModShortcut}, {"M", key.ModShortcut | key.ModShift}, {key.NameReturn, key.ModAlt}, {".", key.ModShortcut},
	}
	for _, k := range keys {
		h.key(k.n, k.m)
	}
	want := "def:2.4 def:2.4 usages:2.4 usages:2.4 rename:2.4 rename:2.4 impl:2.4 type:2.4 format format imports outline problems actions:2.42.4 actions:2.42.4"
	if s := strings.Join(got, " "); s != want {
		t.Fatalf("got  %s\nwant %s", s, want)
	}
	// Ctrl/Cmd+click: definition at the clicked position, cursor unmoved.
	got = nil
	h.click(h.xOf(pos(2, 8)), h.yOf(2), key.ModShortcut)
	if len(got) != 1 || got[0] != "def:2.8" || h.head() != pos(2, 4) {
		t.Fatalf("click %v at %v", got, h.head())
	}
	// A nil hook leaves the key alone: F2 without Rename does nothing.
	h.ed.Hooks.Rename = nil
	h.key(key.NameF2, 0)
}

func fmtPos(p buffer.Pos) string {
	return fmt.Sprintf("%d.%d", p.Line, p.Col)
}

// Brackets.

func TestBracketMatching(t *testing.T) {
	h := newHarness(t, "f(a[1], \"(\") {\n}\n")
	h.cursors(caret(0, 2)) // after "("
	a, m, ok := h.ed.MatchingBracket()
	if !ok || a != pos(0, 1) || m != pos(0, 11) {
		t.Fatalf("( : %v %v %v (the one in the string doesn't count)", a, m, ok)
	}
	h.key("\\", key.ModShortcut|key.ModShift)
	if h.head() != pos(0, 11) {
		t.Fatalf("jump: %v", h.head())
	}
	h.cursors(caret(0, 13)) // before "{"
	if a, m, ok := h.ed.MatchingBracket(); !ok || a != pos(0, 13) || m != pos(1, 0) {
		t.Fatalf("{ : %v %v", a, m)
	}
	h.key("|", key.ModShortcut|key.ModShift) // Shift+\ arrives as |
	if h.head() != pos(1, 1) {
		t.Fatalf("jump after: %v", h.head())
	}
	h.ed.SetText("(]")
	h.cursors(caret(0, 1))
	if _, _, ok := h.ed.MatchingBracket(); ok || !h.ed.match.ok {
		t.Fatal("mismatched pair is reported unmatched")
	}
}

// Folding.

func TestFolding(t *testing.T) {
	h := newHarness(t, "func f() {\n\ta()\n\tb()\n}\nnext\n")
	if !h.ed.foldableHint(0) || h.ed.foldableHint(1) {
		t.Fatal("hint")
	}
	h.cursors(caret(1, 1))
	h.key("{", key.ModCtrl|key.ModShift) // Ctrl-Shift-[
	if !reflect.DeepEqual(h.ed.Folds(), [][2]int{{0, 3}}) {
		t.Fatalf("folds %v", h.ed.Folds())
	}
	if h.head() != pos(0, 10) {
		t.Fatalf("cursor left the fold: %v", h.head())
	}
	if h.ed.folds.row(4) != 1 || h.ed.folds.lineOfRow(1) != 4 || h.ed.folds.next(0) != 4 {
		t.Fatal("row mapping")
	}
	// Down moves past the fold; a click on row 1 is line 4.
	h.key(key.NameDownArrow, 0)
	if h.head().Line != 4 {
		t.Fatalf("down: %v", h.head())
	}
	h.click(h.xOf(pos(4, 2)), (1.5)*h.ed.lineH, 0)
	if h.head() != pos(4, 2) {
		t.Fatalf("click: %v", h.head())
	}
	// Typing above shifts it; Ctrl-Shift-] unfolds.
	h.cursors(caret(0, 0))
	h.ed.Insert("// x\n")
	if !reflect.DeepEqual(h.ed.Folds(), [][2]int{{1, 4}}) {
		t.Fatalf("shifted %v", h.ed.Folds())
	}
	h.cursors(caret(1, 0))
	h.key("}", key.ModCtrl|key.ModShift)
	if len(h.ed.Folds()) != 0 {
		t.Fatal("unfold")
	}
	// Fold all / unfold all; a click in the fold column.
	h.key("[", key.ModCtrl|key.ModAlt)
	if len(h.ed.Folds()) != 1 {
		t.Fatalf("fold all %v", h.ed.Folds())
	}
	h.key("]", key.ModCtrl|key.ModAlt)
	h.click(h.ed.cols.foldX+2, h.yOf(1), 0)
	if !reflect.DeepEqual(h.ed.Folds(), [][2]int{{1, 4}}) {
		t.Fatalf("fold click %v", h.ed.Folds())
	}
	// Revealing a hidden line (a search hit) unfolds.
	h.ed.SetSearchQuery(SearchQuery{Search: "b()"})
	h.cursors(caret(0, 0))
	h.ed.FindNext()
	h.frame()
	if len(h.ed.Folds()) != 0 {
		t.Fatal("reveal unfolds")
	}
}

// Inline suggestions.

func TestGhostText(t *testing.T) {
	h := newHarness(t, "x := f()\n")
	var asked []buffer.Pos
	h.ed.Hooks.InlineSuggest = func(p buffer.Pos) { asked = append(asked, p) }
	h.cursors(caret(0, 7)) // before ")"
	h.typeText("a")
	h.frame()
	if len(asked) != 1 || asked[0] != pos(0, 8) {
		t.Fatalf("asked %v", asked)
	}
	h.ed.ShowSuggestion(pos(0, 8), "bc, d)")
	if _, txt, ok := h.ed.Suggestion(); !ok || txt != "bc, d" {
		t.Fatalf("cleaned: %q", txt)
	}
	h.frame()
	h.typeText("b")
	h.frame()
	if p, txt, ok := h.ed.Suggestion(); !ok || txt != "c, d" || p != pos(0, 9) {
		t.Fatalf("advanced: %v %q", p, txt)
	}
	h.key(key.NameTab, 0)
	if h.line(0) != "x := f(abc, d)" || h.head() != pos(0, 13) {
		t.Fatalf("accept: %q %v", h.line(0), h.head())
	}
	h.ed.ShowSuggestion(h.head(), "zz")
	h.frame()
	h.key(key.NameEscape, 0)
	if _, _, ok := h.ed.Suggestion(); ok {
		t.Fatal("escape")
	}
	// Typing in the middle of a word doesn't ask.
	h.ed.SetText("abc def\n")
	h.cursors(caret(0, 1))
	n := len(asked)
	h.typeText("z")
	h.frame()
	if len(asked) != n {
		t.Fatal("asked mid-word")
	}
	h.ed.ShowSuggestion(pos(0, 99), "x")
	if _, _, ok := h.ed.Suggestion(); ok {
		t.Fatal("stale position")
	}
}

// Escape: completion first, then the suggestion, then the selection, then
// the search panel, then signature help.
func TestEscapeOrder(t *testing.T) {
	h := newHarness(t, "ab\n")
	h.ed.OpenSearch()
	h.frame()
	h.ed.Focus()
	h.frame()
	h.ed.sig.help = &SignatureHelp{Signatures: []Signature{{Label: "f()"}}}
	h.cursors(caret(0, 2))
	h.ed.ShowCompletions(pos(0, 0), []CompletionItem{{Label: "abc"}}, false)
	h.frame()
	if _, open := h.ed.CompletionOpen(); !open {
		t.Fatal("not open")
	}
	h.key(key.NameEscape, 0)
	if _, open := h.ed.CompletionOpen(); open || !h.ed.SearchOpen() {
		t.Fatal("1st Esc: completion")
	}
	h.cursors(caret(1, 0), caret(0, 2))
	h.key(key.NameEscape, 0)
	if len(h.ed.doc.Cursors()) != 1 || !h.ed.SearchOpen() {
		t.Fatal("2nd Esc: selection")
	}
	h.key(key.NameEscape, 0)
	if h.ed.SearchOpen() || h.ed.sig.help == nil {
		t.Fatal("3rd Esc: search panel")
	}
	h.key(key.NameEscape, 0)
	if h.ed.sig.help != nil {
		t.Fatal("4th Esc: signature")
	}
}

// An action's RunWith gets the click's modifiers (⌥-click sends a "Fix
// with agent" right away).
func TestDiagnosticActionModifiers(t *testing.T) {
	h := newHarness(t, "package x\n\nfunc f() {\n\tbad()\n}\n")
	var got []key.Modifiers
	h.ed.SetDiagnostics([]Diagnostic{{From: pos(3, 1), To: pos(3, 4), Severity: SeverityError, Message: "undefined: bad",
		Actions: []DiagnosticAction{{Name: "Fix with agent", RunWith: func(m key.Modifiers) { got = append(got, m) }}}}})
	h.frame()
	for _, mods := range []key.Modifiers{0, key.ModAlt} {
		h.move(h.xOf(pos(3, 2)), h.yOf(3))
		h.wait(lintHoverTime)
		if _, ok := h.ed.HoverShown(); !ok {
			t.Fatal("no hover")
		}
		var act image.Rectangle
		for _, p := range h.ed.popups {
			if p.kind == popHover && len(p.rows) > 0 {
				act = p.rows[0]
			}
		}
		c := act.Min.Add(act.Size().Div(2))
		h.click(float32(c.X), float32(c.Y), mods)
		h.frame()
	}
	if len(got) != 2 || got[0] != 0 || got[1] != key.ModAlt {
		t.Fatalf("modifiers: %v", got)
	}
}

// Highlights and line notes: drawn, moved by edits, a note's tooltip and
// click.
func TestHighlightsAndLineNotes(t *testing.T) {
	h := newHarness(t, "package x\n\nfunc f() {\n\tbad()\n}\n")
	var clicked []int
	h.ed.SetHighlights("ext:a", []Highlight{{From: pos(3, 1), To: pos(3, 4), Color: "--warn", Data: "r"}, {From: pos(0, 0), To: pos(1, 0), Lines: true, Color: "--info"}})
	h.ed.SetLineNotes("ext:a", []LineNote{{Line: 3, Text: "3 refs", Tooltip: "References", Click: func(l int) { clicked = append(clicked, l) }},
		{Line: 99, Text: "clamped"}})
	h.frame()
	if n := h.ed.LineNotesFor("ext:a"); len(n) != 2 || n[1].Line != 5 {
		t.Fatalf("notes %+v", n)
	}
	if len(h.ed.deco.drawn) != 2 || h.ed.deco.drawn[0].r.Min.X <= int(h.ed.textX()) {
		t.Fatalf("drawn %+v", h.ed.deco.drawn)
	}
	// A line inserted above moves them.
	h.cursors(caret(1, 0))
	h.key(key.NameReturn, 0)
	h.frame()
	if hs := h.ed.HighlightsFor("ext:a"); hs[0].From.Line != 4 || hs[0].Data != "r" || hs[1].To.Line != 1 {
		t.Fatalf("highlights %+v", hs)
	}
	r := h.ed.deco.drawn[0].r
	c := r.Min.Add(r.Size().Div(2))
	h.move(float32(c.X), float32(c.Y))
	h.wait(lintHoverTime)
	if txt, ok := h.ed.HoverShown(); !ok || txt != "References" {
		t.Fatalf("tooltip %q %v", txt, ok)
	}
	if h.ed.deco.hoverBox != r {
		t.Error("the clickable note is not hovered")
	}
	head := h.head()
	h.click(float32(c.X), float32(c.Y), 0)
	if len(clicked) != 1 || clicked[0] != 4 || h.head() != head {
		t.Fatalf("clicked %v, head %v", clicked, h.head())
	}
	h.ed.SetHighlights("ext:a", nil)
	h.ed.SetLineNotes("ext:a", nil)
	h.frame()
	if len(h.ed.HighlightsFor("ext:a")) != 0 || len(h.ed.deco.drawn) != 0 {
		t.Error("not removed")
	}
}
