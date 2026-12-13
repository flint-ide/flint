package main

import (
	"image"
	"testing"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
)

// imeHarness plays the platform side of Gio's text-input contract (what
// app/os_*.go do through input.Router): it reads the editor state the widget
// published and queues EditEvent / SelectionEvent / CompositionEvent.
type imeHarness struct {
	t    *testing.T
	r    input.Router
	ed   *Editor
	plat key.Range // the platform's copy of the selection (app.editorState)
}

func newIMEHarness(t *testing.T, txt string) *imeHarness {
	sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	h := &imeHarness{t: t, ed: NewEditor(sh, font.Font{Typeface: "Go Mono"}, 14)}
	h.ed.SetText(txt)
	h.ed.Focus()
	h.frame()
	h.frame()
	return h
}

func (h *imeHarness) frame() {
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Source: h.r.Source(), Constraints: layout.Exact(image.Pt(800, 600))}
	h.ed.Layout(gtx)
	h.r.Frame(ops)
	h.plat = h.r.EditorState().Selection.Range
}

func (h *imeHarness) sel() key.Range { return h.r.EditorState().Selection.Range }

func (h *imeHarness) line(l int) string { return h.ed.buf.Lines[l] }

// type inserts text the way the X11/Windows backends do for plain keys
// (EditorInsert: replace the selection, then move the selection).
func (h *imeHarness) typeText(s string, n int) {
	r := h.plat
	if r.Start > r.End {
		r.Start, r.End = r.End, r.Start
	}
	h.r.Queue(key.EditEvent{Range: r, Text: s}, key.SelectionEvent{Start: r.Start + n, End: r.Start + n})
	h.plat = key.Range{Start: r.Start + n, End: r.Start + n}
}

func TestIMETypingMultiCursor(t *testing.T) {
	h := newIMEHarness(t, "ab\ncd\nef\n")
	h.ed.SetCursors([]Cursor{{Anchor: Pos{0, 1}, Head: Pos{0, 1}, Goal: -1}, {Anchor: Pos{1, 1}, Head: Pos{1, 1}, Goal: -1}, {Anchor: Pos{2, 1}, Head: Pos{2, 1}, Goal: -1}})
	h.frame()
	h.typeText("X", 1)
	h.frame()
	h.typeText("Y", 1)
	h.frame()
	if h.line(0) != "aXYb" || h.line(1) != "cXYd" || h.line(2) != "eXYf" {
		t.Fatalf("got %q %q %q", h.line(0), h.line(1), h.line(2))
	}
}

// A key we handle ourselves (Enter) between two platform inserts in the
// same frame: the platform's range for the second insert is stale.
func TestIMEStaleRange(t *testing.T) {
	h := newIMEHarness(t, "func f() {\n}\n")
	h.ed.SetCursors([]Cursor{{Anchor: Pos{0, 10}, Head: Pos{0, 10}, Goal: -1}})
	h.frame()
	h.typeText("a", 1)
	h.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	h.typeText("b", 1)
	h.frame()
	if h.line(0) != "func f() {a" || h.line(1) != "b" || h.line(2) != "}" {
		t.Fatalf("got %q %q %q", h.line(0), h.line(1), h.line(2))
	}
}

// A Hangul composition as IBus/macOS/Windows drive it: the preedit is
// written into the document and marked as the composing range, then
// replaced by the commit.
func TestIMEComposition(t *testing.T) {
	h := newIMEHarness(t, "x := \"\"\n")
	h.ed.SetCursors([]Cursor{{Anchor: Pos{0, 6}, Head: Pos{0, 6}, Goal: -1}})
	h.frame()
	start := h.sel().Start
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
		if c := h.r.EditorState().Selection.Caret; c.Pos.X <= h.ed.textX() {
			t.Fatalf("caret %v", c)
		}
	}
	h.r.Queue(key.EditEvent{Range: key.Range{Start: start, End: start + 1}, Text: "한"},
		key.CompositionEvent{Start: -1, End: -1}, key.SelectionEvent{Start: start + 1, End: start + 1})
	h.frame()
	h.typeText("글", 1)
	h.frame()
	if h.line(0) != "x := \"한글\"" || h.ed.ime.compose.Start != -1 {
		t.Fatalf("commit: got %q compose %v", h.line(0), h.ed.ime.compose)
	}
}
