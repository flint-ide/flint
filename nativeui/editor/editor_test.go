package editor

import (
	"image"
	"image/color"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	giofont "gioui.org/font"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/nativeui/editor/buffer"
	"flint/nativeui/editor/syntax"
	"flint/nativeui/theme"
)

// testTheme has a distinct colour for every variable the editor reads.
func testTheme() *theme.Theme {
	vars := map[string]color.NRGBA{}
	names := []string{"--bg-editor", "--fg", "--fg-faint", "--fg-muted", "--accent", "--selection", "--active-line",
		"--syn-keyword", "--syn-string", "--syn-number", "--syn-comment", "--syn-function",
		"--syn-type", "--syn-property", "--syn-definition", "--syn-punct"}
	for i, n := range names {
		vars[n] = color.NRGBA{R: uint8(10 * i), G: 0x80, B: uint8(255 - 10*i), A: 0xff}
	}
	return &theme.Theme{Dark: true, Vars: vars, MonoSize: 13}
}

var testFace = GoMono()

// newTestEditor uses Go Mono only (no system fonts), as the spike's tests did.
func newTestEditor(hl syntax.Highlighter) *Editor {
	sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection([]giofont.FontFace{testFace}))
	return New(Config{Theme: testTheme(), Face: testFace, Shaper: sh, Highlighter: hl})
}

// harness runs an editor through Gio's real input.Router, playing the
// platform's side: it queues events and reads the state the widget
// published (what app/os_*.go do).
type harness struct {
	t    testing.TB
	r    input.Router
	ed   *Editor
	now  time.Time
	size image.Point
	plat key.Range // the platform's copy of the selection (app.editorState)
	ops  op.Ops
}

func newHarness(t testing.TB, txt string) *harness {
	h := &harness{t: t, ed: newTestEditor(syntax.NewGo()), now: time.Unix(1000, 0), size: image.Pt(800, 600)}
	h.ed.SetText(txt)
	h.ed.Focus()
	h.frame()
	h.frame()
	return h
}

func (h *harness) frame() {
	h.ops.Reset()
	gtx := layout.Context{Ops: &h.ops, Source: h.r.Source(), Constraints: layout.Exact(h.size), Now: h.now,
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	h.ed.Layout(gtx)
	h.r.Frame(&h.ops)
	h.plat = h.r.EditorState().Selection.Range
}

func (h *harness) line(l int) string { return h.ed.doc.Buffer().Line(l) }

func (h *harness) key(name key.Name, mods key.Modifiers) {
	h.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	h.frame()
}

// typeText inserts text the way the X11 and Windows backends do for plain
// keys (EditorInsert: replace the selection, then move the selection).
func (h *harness) typeText(s string) {
	r := normR(h.plat)
	n := len([]rune(s))
	h.r.Queue(key.EditEvent{Range: r, Text: s}, key.SelectionEvent{Start: r.Start + n, End: r.Start + n})
	h.plat = key.Range{Start: r.Start + n, End: r.Start + n}
}

func (h *harness) cursors(cs ...buffer.Cursor) {
	h.ed.doc.SetCursors(cs, len(cs)-1)
	h.frame()
}

func (h *harness) heads() []buffer.Pos {
	var out []buffer.Pos
	for _, c := range h.ed.doc.Cursors() {
		out = append(out, c.Head)
	}
	return out
}

func caret(l, c int) buffer.Cursor { return buffer.Caret(buffer.Pos{Line: l, Col: c}) }

func TestIMETypingMultiCursor(t *testing.T) {
	h := newHarness(t, "ab\ncd\nef\n")
	h.cursors(caret(0, 1), caret(1, 1), caret(2, 1))
	h.typeText("X")
	h.frame()
	h.typeText("Y")
	h.frame()
	if h.line(0) != "aXYb" || h.line(1) != "cXYd" || h.line(2) != "eXYf" {
		t.Fatalf("got %q %q %q", h.line(0), h.line(1), h.line(2))
	}
	// One undo group for the typing.
	h.key("Z", key.ModShortcut)
	if h.ed.Text() != "ab\ncd\nef\n" {
		t.Fatalf("undo: %q", h.ed.Text())
	}
}

// A key we handle ourselves (Enter) between two platform inserts in the
// same frame: the platform's range for the second insert is stale.
func TestIMEStaleRange(t *testing.T) {
	h := newHarness(t, "func f() {\n}\n")
	h.cursors(caret(0, 10))
	h.typeText("a")
	h.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	h.typeText("b")
	h.frame()
	if h.line(0) != "func f() {a" || h.line(1) != "b" || h.line(2) != "}" {
		t.Fatalf("got %q %q %q", h.line(0), h.line(1), h.line(2))
	}
}

// A Hangul composition as IBus, macOS and Windows drive it: the preedit is
// written into the document and marked as the composing range, then
// replaced by the commit.
func TestIMEComposition(t *testing.T) {
	h := newHarness(t, "x := \"\"\n")
	h.cursors(caret(0, 6))
	start := h.r.EditorState().Selection.Start
	for i, pre := range []string{"ㅎ", "하", "한"} {
		rng := key.Range{Start: start, End: start + 1} // the composing range
		if i == 0 {
			rng.End = start // the first preedit replaces the (empty) selection
		}
		h.r.Queue(key.EditEvent{Range: rng, Text: pre})
		h.r.Queue(key.CompositionEvent{Start: start, End: start + 1}, key.SelectionEvent{Start: start + 1, End: start + 1})
		h.frame()
		if h.ed.ime.compose.Start != start {
			t.Fatalf("compose %v", h.ed.ime.compose)
		}
		if want := "x := \"" + pre + "\""; h.line(0) != want {
			t.Fatalf("preedit %q: got %q", pre, h.line(0))
		}
		// The caret the platform positions the candidate window with.
		st := h.r.EditorState()
		if c := st.Selection.Caret; c.Pos.X <= h.ed.textX() {
			t.Fatalf("caret %v", c)
		}
	}
	h.r.Queue(key.EditEvent{Range: key.Range{Start: start, End: start + 1}, Text: "한"},
		key.CompositionEvent{Start: -1, End: -1}, key.SelectionEvent{Start: start + 1, End: start + 1})
	h.frame()
	h.typeText("글")
	h.frame()
	if h.line(0) != "x := \"한글\"" || h.ed.ime.compose.Start != -1 {
		t.Fatalf("commit: got %q compose %v", h.line(0), h.ed.ime.compose)
	}
	// The snippet the platform reads around the caret holds the text.
	if sn := h.r.EditorState().Snippet; !strings.Contains(sn.Text, "한글") {
		t.Fatalf("snippet %+v", sn)
	}
}

func TestKeys(t *testing.T) {
	h := newHarness(t, "foo bar\n\tbaz\n")
	h.cursors(caret(0, 0))
	h.key(key.NameRightArrow, key.ModShortcutAlt) // word right
	if got := h.heads(); got[0] != (buffer.Pos{Line: 0, Col: 3}) {
		t.Fatalf("word right: %v", got)
	}
	h.key(key.NameEnd, key.ModShift)
	if s := h.ed.SelectedText(); s != " bar" {
		t.Fatalf("shift+end selected %q", s)
	}
	h.key(key.NameDeleteBackward, 0)
	if h.line(0) != "foo" {
		t.Fatalf("delete selection: %q", h.line(0))
	}
	h.key(key.NameDownArrow, 0)
	h.key(key.NameEnd, 0)
	h.key(key.NameHome, 0) // smart home: after the indent
	if got := h.heads(); got[0] != (buffer.Pos{Line: 1, Col: 1}) {
		t.Fatalf("home: %v", got)
	}
	h.key(key.NameDownArrow, key.ModShortcut|key.ModAlt) // add a cursor below
	if len(h.ed.doc.Cursors()) != 2 {
		t.Fatalf("add cursor: %v", h.ed.doc.Cursors())
	}
	h.key(key.NameEscape, 0)
	if len(h.ed.doc.Cursors()) != 1 {
		t.Fatalf("escape: %v", h.ed.doc.Cursors())
	}
	h.key("A", key.ModShortcut)
	h.key(key.NameTab, 0) // indent every selected line
	if h.ed.Text() != "\tfoo\n\t\tbaz\n" {
		t.Fatalf("indent: %q", h.ed.Text())
	}
	h.key(key.NameTab, key.ModShift)
	h.key(key.NameTab, key.ModShift)
	if h.ed.Text() != "foo\nbaz\n" {
		t.Fatalf("outdent: %q", h.ed.Text())
	}
	h.key("Z", key.ModShortcut)
	h.key("Z", key.ModShortcut)
	h.key("Z", key.ModShortcut)
	if h.ed.Text() != "foo\n\tbaz\n" {
		t.Fatalf("undo: %q", h.ed.Text())
	}
	h.key("Y", key.ModShortcut)
	if h.ed.Text() != "\tfoo\n\t\tbaz\n" {
		t.Fatalf("redo: %q", h.ed.Text())
	}
}

func TestGraphemeKeys(t *testing.T) {
	h := newHarness(t, "é👍🏽x")
	h.cursors(caret(0, 0))
	h.key(key.NameRightArrow, 0)
	if got := h.heads()[0]; got.Col != 3 {
		t.Fatalf("right over a combining mark: %v", got)
	}
	h.key(key.NameDeleteForward, 0)
	if h.line(0) != "éx" {
		t.Fatalf("delete an emoji with a modifier: %q", h.line(0))
	}
	h.key(key.NameDeleteBackward, 0)
	if h.line(0) != "x" {
		t.Fatalf("backspace a cluster: %q", h.line(0))
	}
}

func TestClipboard(t *testing.T) {
	h := newHarness(t, "one\ntwo\nthree")
	h.cursors(buffer.Cursor{Anchor: buffer.Pos{Line: 0}, Head: buffer.Pos{Line: 0, Col: 3}, Goal: -1},
		buffer.Cursor{Anchor: buffer.Pos{Line: 1}, Head: buffer.Pos{Line: 1, Col: 3}, Goal: -1})
	h.key("C", key.ModShortcut)
	mime, data, ok := h.r.WriteClipboard()
	if !ok || mime != "application/text" || string(data) != "one\ntwo" {
		t.Fatalf("copy: %v %q %q", ok, mime, data)
	}
	h.key("X", key.ModShortcut)
	if h.ed.Text() != "\n\nthree" {
		t.Fatalf("cut: %q", h.ed.Text())
	}
	// Paste with as many lines as cursors: one line each.
	h.key("V", key.ModShortcut)
	if !h.r.ClipboardRequested() {
		t.Fatal("paste did not ask for the clipboard")
	}
	h.r.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser {
		return io.NopCloser(strings.NewReader("uno\r\ndos"))
	}})
	h.frame()
	if h.ed.Text() != "uno\ndos\nthree" {
		t.Fatalf("paste: %q", h.ed.Text())
	}
}

func (h *harness) click(x, y float32, mods key.Modifiers) {
	pos := f32.Pt(x, y)
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos, Modifiers: mods, Time: time.Duration(h.now.UnixNano())},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos, Modifiers: mods, Time: time.Duration(h.now.UnixNano())},
	)
	h.frame()
}

// xOf returns the screen x of a column.
func (h *harness) xOf(p buffer.Pos) float32 {
	return h.ed.textX() + h.ed.ls.line(h.line(p.Line)).x(p.Col)
}

func (h *harness) yOf(l int) float32 { return (float32(l)+0.5)*h.ed.lineH - h.ed.scrollY }

func TestMouse(t *testing.T) {
	h := newHarness(t, "hello world\nsecond line\nthird")
	h.click(h.xOf(buffer.Pos{Line: 1, Col: 3}), h.yOf(1), 0)
	if got := h.heads(); len(got) != 1 || got[0] != (buffer.Pos{Line: 1, Col: 3}) {
		t.Fatalf("click: %v", got)
	}
	// Double click selects the word, triple click the line.
	h.now = h.now.Add(time.Second)
	x := h.xOf(buffer.Pos{Line: 0, Col: 8})
	h.click(x, h.yOf(0), 0)
	h.now = h.now.Add(50 * time.Millisecond)
	h.click(x, h.yOf(0), 0)
	if s := h.ed.SelectedText(); s != "world" {
		t.Fatalf("double click: %q", s)
	}
	h.now = h.now.Add(50 * time.Millisecond)
	h.click(x, h.yOf(0), 0)
	if s := h.ed.SelectedText(); s != "hello world\n" {
		t.Fatalf("triple click: %q", s)
	}
	// Drag from line 0 col 2 to line 2 col 3.
	h.now = h.now.Add(time.Second)
	p0 := f32.Pt(h.xOf(buffer.Pos{Line: 0, Col: 2}), h.yOf(0))
	p1 := f32.Pt(h.xOf(buffer.Pos{Line: 2, Col: 3}), h.yOf(2))
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p0, Time: time.Duration(h.now.UnixNano())},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p1},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p1},
	)
	h.frame()
	if s := h.ed.SelectedText(); s != "llo world\nsecond line\nthi" {
		t.Fatalf("drag: %q", s)
	}
	// Alt+click adds a cursor.
	h.now = h.now.Add(time.Second)
	h.click(h.xOf(buffer.Pos{Line: 1, Col: 0}), h.yOf(1), key.ModAlt)
	if len(h.ed.doc.Cursors()) != 1 { // inside the selection: merged
		t.Fatalf("alt+click inside a selection: %v", h.ed.doc.Cursors())
	}
}

func TestScroll(t *testing.T) {
	h := newHarness(t, strings.Repeat("line\n", 1000))
	h.r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(100, 100), Scroll: f32.Pt(0, 10)})
	h.frame()
	want := float32(10) // macOS, Windows: the step's own distance
	if runtime.GOOS == "linux" {
		want = 3 * h.ed.lineH // an X11 notch (package wheel)
	}
	if h.ed.scrollY != want {
		t.Fatalf("wheel notch scrolled %v, want %v", h.ed.scrollY, want)
	}
	// A touchpad's small step scrolls by its own distance, not by lines.
	h.r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(100, 100), Scroll: f32.Pt(0, 3)})
	h.frame()
	if h.ed.scrollY != want+3 {
		t.Fatalf("touchpad step scrolled to %v, want %v", h.ed.scrollY, want+3)
	}
	h.key(key.NameEnd, key.ModShortcut) // reveal the end
	if want := 1000*h.ed.lineH + h.ed.lineH - float32(h.size.Y); h.ed.scrollY != want {
		t.Fatalf("reveal end: scrollY %v, want %v", h.ed.scrollY, want)
	}
	// A click on the scrollbar track at the top jumps there.
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(float32(h.size.X)-3, 1)},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(float32(h.size.X)-3, 1)},
	)
	h.frame()
	if h.ed.scrollY != 0 {
		t.Fatalf("scrollbar click: scrollY %v", h.ed.scrollY)
	}
	if got := h.heads()[0]; got.Line != 1000 {
		t.Fatalf("scrollbar click moved the cursor: %v", got)
	}
}

// The caret blinks while focused: the editor asks for a frame at the next
// change.
func TestBlink(t *testing.T) {
	h := newHarness(t, "x")
	if at, ok := h.r.WakeupTime(); !ok || at.Sub(h.now) > time.Second/2 {
		t.Fatalf("no blink wakeup: %v %v", at, ok)
	}
	h.now = h.now.Add(11 * time.Second)
	h.frame()
	if _, ok := h.r.WakeupTime(); ok {
		t.Fatal("still blinking after 10 s")
	}
}

func TestReadOnly(t *testing.T) {
	h := newHarness(t, "abc")
	h.ed.ReadOnly = true
	h.typeText("x")
	h.key(key.NameDeleteBackward, 0)
	h.key(key.NameReturn, 0)
	if h.ed.Text() != "abc" {
		t.Fatalf("read-only edited: %q", h.ed.Text())
	}
}

// The glyph cache recognizes the configured face and draws its glyphs; a
// second frame of the same text composes nothing new.
func TestGlyphCache(t *testing.T) {
	h := newHarness(t, "package main\n\nfunc main() {}\n")
	if h.ed.images.faceIdx < 0 {
		t.Fatal("the glyph cache did not recognize Go Mono")
	}
	if h.ed.images.gc.rasterized == 0 || h.ed.images.composed == 0 {
		t.Fatalf("nothing rasterized (%d) or composed (%d)", h.ed.images.gc.rasterized, h.ed.images.composed)
	}
	n, g := h.ed.images.composed, h.ed.images.gc.rasterized
	h.frame()
	if h.ed.images.composed != n || h.ed.images.gc.rasterized != g {
		t.Fatalf("second frame composed %d, rasterized %d", h.ed.images.composed-n, h.ed.images.gc.rasterized-g)
	}
	// A shared cache serves a second editor without rasterizing again.
	sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection([]giofont.FontFace{testFace}))
	e2 := New(Config{Theme: testTheme(), Face: testFace, Shaper: sh, Glyphs: h.ed.images.gc})
	e2.SetText("package main\n")
	var ops op.Ops
	var r input.Router
	e2.Layout(layout.Context{Ops: &ops, Source: r.Source(), Constraints: layout.Exact(h.size), Metric: unit.Metric{PxPerDp: 1}})
	if h.ed.images.gc.rasterized != g {
		t.Fatalf("shared cache rasterized %d more", h.ed.images.gc.rasterized-g)
	}
}

// Line images stay within their memory budget.
func TestLineImagesBudget(t *testing.T) {
	h := newHarness(t, "")
	var sb strings.Builder
	for i := 0; i < 3000; i++ {
		sb.WriteString(strings.Repeat("x", 60+i%7))
		sb.WriteString("\n")
	}
	h.ed.SetText(sb.String())
	for i := 0; i < 100; i++ {
		h.ed.ScrollBy(float32(h.size.Y))
		h.frame()
	}
	if h.ed.images.bytes > lineImagesBudget {
		t.Fatalf("line images use %d bytes", h.ed.images.bytes)
	}
}

// HiDPI: at 2 px per dp the line height doubles and the caches are rebuilt.
func TestScale(t *testing.T) {
	h := newHarness(t, "abc")
	lh := h.ed.lineH
	h.ops.Reset()
	h.ed.Layout(layout.Context{Ops: &h.ops, Source: h.r.Source(), Constraints: layout.Exact(h.size), Now: h.now,
		Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}})
	if h.ed.lineH < 2*lh-1 || h.ed.lineH > 2*lh+1 {
		t.Fatalf("line height %v at 2x, %v at 1x", h.ed.lineH, lh)
	}
}

func TestNewlineIndent(t *testing.T) {
	h := newHarness(t, "    if x {")
	h.cursors(caret(0, 10))
	h.key(key.NameReturn, 0)
	if h.ed.Text() != "    if x {\n        " {
		t.Fatalf("got %q", h.ed.Text())
	}
	if !h.ed.Changed() || h.ed.Changed() {
		t.Fatal("Changed should report once")
	}
}

// Token kinds are drawn in their theme variables' colours.
func TestPalette(t *testing.T) {
	h := newHarness(t, "func f() {}")
	th := testTheme()
	for k := syntax.Kind(0); k < syntax.NumKinds; k++ {
		if h.ed.palette[k] != th.Color(k.ThemeVar()) {
			t.Errorf("kind %d: %v", k, h.ed.palette[k])
		}
	}
	if spans := h.ed.hl.Spans(0); len(spans) == 0 || spans[0].Kind != syntax.Keyword {
		t.Fatalf("spans %v", spans)
	}
}

// Two windows (goroutines), each with its own editor and shaper, share one
// glyph cache. Run with -race.
func TestSharedGlyphCacheConcurrent(t *testing.T) {
	gc := NewGlyphCache(testFace, 64) // small: generations turn over
	done := make(chan bool)
	for w := 0; w < 2; w++ {
		go func() {
			defer func() { done <- true }()
			sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection([]giofont.FontFace{testFace}))
			ed := New(Config{Theme: testTheme(), Face: testFace, Shaper: sh, Glyphs: gc, Highlighter: syntax.NewGo()})
			ed.SetText(strings.Repeat("func main() { println(\"héllo, wörld\", 42) }\n", 200))
			var r input.Router
			var ops op.Ops
			for i := 0; i < 20; i++ {
				ops.Reset()
				ed.ScrollBy(100)
				ed.Layout(layout.Context{Ops: &ops, Source: r.Source(), Constraints: layout.Exact(image.Pt(400, 300)),
					Metric: unit.Metric{PxPerDp: 1 + float32(i%2)}})
				r.Frame(&ops)
			}
		}()
	}
	<-done
	<-done
}
