package editor

import (
	"reflect"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"flint/nativeui/editor/buffer"
)

func TestGutterMarks(t *testing.T) {
	h := newHarness(t, "a\nb\nc\nd\n")
	h.frame()
	w0 := h.ed.gutterW
	if h.ed.cols.marksW != 0 {
		t.Fatal("the marks column takes no room without marks")
	}
	var clicks []key.Modifiers
	var menus []int
	h.ed.SetGutterMarks("run", []GutterMark{
		{Line: 2, Shape: MarkFailed, Color: "--danger", Tooltip: "Run TestB", Click: func(_ int, m key.Modifiers) { clicks = append(clicks, m) }},
		{Line: 0, Shape: MarkRun, Tooltip: "Run tests in file", Menu: func(l int, _ f32.Point) { menus = append(menus, l) }},
	})
	h.ed.SetGutterMarks("http", []GutterMark{{Line: 2, Shape: MarkDot}, {Line: 3, Shape: MarkDot}})
	h.frame()
	c := h.ed.cols
	if h.ed.gutterW <= w0 || c.marksW == 0 || c.marksX < c.gitX+c.gitW {
		t.Fatalf("columns %+v", c)
	}
	if m, ok := h.ed.GutterMarkAt(2); !ok || m.Shape != MarkDot {
		t.Fatalf("first owner by name wins: %+v %v", m, ok)
	}
	h.ed.SetGutterMarks("http", nil)
	h.frame()
	if m, ok := h.ed.GutterMarkAt(2); !ok || m.Shape != MarkFailed {
		t.Fatalf("run's mark: %+v %v", m, ok)
	}
	h.click(c.marksX+c.marksW/2, h.yOf(2), key.ModShift)
	if h.head() != pos(0, 0) {
		t.Fatal("a click on a mark doesn't move the cursor")
	}
	h.click(c.marksX+c.marksW/2, h.yOf(1), 0) // no mark
	if !reflect.DeepEqual(clicks, []key.Modifiers{key.ModShift}) {
		t.Fatalf("clicks %v", clicks)
	}
	gutterMenu := -1
	h.ed.Hooks.GutterMenu = func(l int, _ f32.Point) { gutterMenu = l }
	rclick := func(l int) {
		at := f32.Pt(c.marksX+c.marksW/2, h.yOf(l))
		h.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		h.frame()
	}
	rclick(0)
	if !reflect.DeepEqual(menus, []int{0}) || gutterMenu != -1 {
		t.Fatalf("mark menu %v, gutter menu %d", menus, gutterMenu)
	}
	rclick(2) // a mark without a menu: the editor's own gutter menu
	if gutterMenu != 2 {
		t.Fatalf("gutter menu %d", gutterMenu)
	}
	// The tooltip.
	h.move(c.marksX+c.marksW/2, h.yOf(2))
	h.wait(lintHoverTime)
	if txt, ok := h.ed.HoverShown(); !ok || txt != "Run TestB" {
		t.Fatalf("tooltip %q", txt)
	}
	// Edits move the marks.
	h.cursors(caret(0, 0))
	h.key(key.NameReturn, 0)
	got := h.ed.GutterMarks("run")
	if len(got) != 2 || got[0].Line != 0 || got[1].Line != 3 {
		t.Fatalf("after Enter: %+v", got)
	}
	h.ed.SetGutterMarks("run", nil)
	h.frame()
	if h.ed.cols.marksW != 0 {
		t.Fatal("no marks, no column")
	}
}

func TestDiagnosticLayers(t *testing.T) {
	h := newHarness(t, "one\ntwo\nthree\n")
	h.ed.SetDiagnostics([]Diagnostic{{From: buffer.Pos{Line: 0}, To: buffer.Pos{Line: 0, Col: 3}, Message: "lsp"}})
	h.ed.SetDiagnosticsFor("ext:a", []Diagnostic{{From: buffer.Pos{Line: 1}, To: buffer.Pos{Line: 1, Col: 3}, Message: "ext", Data: 7}})
	if ds := h.ed.Diagnostics(); len(ds) != 1 || ds[0].Message != "lsp" {
		t.Fatalf("Diagnostics: %+v", ds)
	}
	if ds := h.ed.DiagnosticsFor("ext:a"); len(ds) != 1 || ds[0].Data != 7 {
		t.Fatalf("DiagnosticsFor: %+v", ds)
	}
	if len(h.ed.DiagnosticsAt(buffer.Pos{Line: 1, Col: 1})) != 1 {
		t.Fatal("every owner's diagnostics are hovered")
	}
	// Replacing one owner's keeps the other's.
	h.ed.SetDiagnostics(nil)
	if ds := h.ed.DiagnosticsFor("ext:a"); len(ds) != 1 {
		t.Fatalf("ext kept: %+v", ds)
	}
	h.cursors(caret(0, 0))
	h.key(key.NameReturn, 0)
	if ds := h.ed.DiagnosticsFor("ext:a"); ds[0].From.Line != 2 {
		t.Fatalf("moved: %+v", ds)
	}
	h.ed.SetDiagnosticsFor("ext:a", nil)
	if len(h.ed.DiagnosticsAt(buffer.Pos{Line: 2, Col: 1})) != 0 {
		t.Fatal("cleared")
	}
	// An owner without diagnostics doesn't show the column.
	h2 := newHarness(t, "x")
	h2.ed.SetDiagnosticsFor("ext:a", nil)
	if h2.ed.diags.on {
		t.Fatal("column shown")
	}
}
