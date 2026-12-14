package editor

// Clickable gutter marks that areas put next to lines: run's ▶ next to
// tests and func main (lib/testGutter.ts, lib/mainGutter.ts), HTTP's ▶ next
// to each request (lib/httpEditor.ts) and the markers of extensions'
// decorations (lib/editorDecorations.ts). In the web editor each is its own
// CodeMirror gutter; here they share one column between the git marks and
// the diagnostics, which takes room only while some owner has a mark
// (.cm-test-gutter and .cm-ext-gutter have no width without markers).
//
// Marks are drawn as shapes, since the editor's monospace face has no
// symbol glyphs (▶ ✓ ✗ ◌ ↷ ●).

import (
	"math"
	"slices"
	"sort"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/op"

	"flint/nativeui/editor/buffer"
)

// MarkShape is what a gutter mark draws.
type MarkShape uint8

const (
	MarkRun     MarkShape = iota // ▶
	MarkPassed                   // ✓
	MarkFailed                   // ✗
	MarkRunning                  // ◌
	MarkSkipped                  // ↷
	MarkDot                      // ●
	MarkAlert                    // !
	MarkInfo                     // i
	MarkArrow                    // →
)

// GutterMark is a mark next to a line.
type GutterMark struct {
	Line  int // 0-based
	Shape MarkShape
	// Color is a theme variable ("--danger"); "" is --ok.
	Color string
	// Tooltip is shown when the pointer rests on the mark.
	Tooltip string
	// Click runs on a primary press on the mark, with its line as edits
	// have moved it and the modifiers held (Shift: debug, Alt: the wider
	// scope in the test gutter). On macOS a Ctrl-press is a secondary
	// press, as in the web editor.
	Click func(line int, mods key.Modifiers)
	// Menu runs on a secondary press on the mark; at is the pointer in the
	// editor's coordinates.
	Menu func(line int, at f32.Point)
}

// SetGutterMarks replaces the marks of owner (an area's own name); nil or
// empty removes them. When owners mark the same line, the first owner in
// name order is drawn and clicked.
func (e *Editor) SetGutterMarks(owner string, marks []GutterMark) {
	if len(marks) == 0 {
		delete(e.gut.marks, owner)
		return
	}
	if e.gut.marks == nil {
		e.gut.marks = map[string][]GutterMark{}
	}
	ms := slices.Clone(marks)
	slices.SortStableFunc(ms, func(a, b GutterMark) int { return a.Line - b.Line })
	e.gut.marks[owner] = ms
}

// GutterMarks returns owner's marks, moved by the edits since they were
// set.
func (e *Editor) GutterMarks(owner string) []GutterMark { return slices.Clone(e.gut.marks[owner]) }

// GutterMarkAt returns the mark drawn next to line l.
func (e *Editor) GutterMarkAt(l int) (GutterMark, bool) {
	owners := make([]string, 0, len(e.gut.marks))
	for o := range e.gut.marks {
		owners = append(owners, o)
	}
	sort.Strings(owners)
	for _, o := range owners {
		ms := e.gut.marks[o]
		i := sort.Search(len(ms), func(i int) bool { return ms[i].Line >= l })
		if i < len(ms) && ms[i].Line == l {
			return ms[i], true
		}
	}
	return GutterMark{}, false
}

// hasMarks reports whether any owner has a mark.
func (g *gutterState) hasMarks() bool { return len(g.marks) > 0 }

func (g *gutterState) editedMarks(c buffer.Change) {
	for _, ms := range g.marks {
		for i := range ms {
			ms[i].Line = mapLine(ms[i].Line, c)
		}
	}
}

// markPress handles a press in the marks column; it reports whether a
// mark took it.
func (e *Editor) markPress(l int, mods key.Modifiers, secondary bool, at f32.Point) bool {
	m, ok := e.GutterMarkAt(l)
	if !ok || e.folds.hiddenLine(l) {
		return false
	}
	if isMac() && mods.Contain(key.ModCtrl) {
		secondary = true // ⌃-click is a right click on macOS
	}
	switch {
	case secondary && m.Menu != nil:
		m.Menu(l, at)
		return true
	case !secondary && m.Click != nil:
		m.Click(l, mods)
		return true
	}
	return false
}

func (e *Editor) drawMarks(ops *op.Ops, first, last int) {
	c := &e.cols
	for l := first; l <= last; l = e.folds.next(l) {
		m, ok := e.GutterMarkAt(l)
		if !ok {
			continue
		}
		name := m.Color
		if name == "" {
			name = "--ok"
		}
		y := e.lineTop(l)
		e.drawMarkShape(ops, m.Shape, c.marksX+c.marksW/2, y+e.lineH/2, e.th.Color(name))
	}
}

// drawMarkShape draws a shape about 10px (the web gutter's font size)
// high, centred at (cx, cy).
func (e *Editor) drawMarkShape(ops *op.Ops, s MarkShape, cx, cy float32, col color4) {
	r := 4 * e.pxPerDp // half the glyph's size
	w := max(1, 1.4*e.pxPerDp)
	pt := func(x, y float32) f32.Point { return f32.Point{X: cx + x*r, Y: cy + y*r} }
	switch s {
	case MarkRun:
		fillPath(ops, []f32.Point{pt(-0.8, -1), pt(1, 0), pt(-0.8, 1)}, col)
	case MarkPassed:
		strokePath(ops, []f32.Point{pt(-0.9, 0), pt(-0.25, 0.7), pt(0.9, -0.8)}, w, col)
	case MarkFailed:
		strokePath(ops, []f32.Point{pt(-0.75, -0.75), pt(0.75, 0.75)}, w, col)
		strokePath(ops, []f32.Point{pt(0.75, -0.75), pt(-0.75, 0.75)}, w, col)
	case MarkRunning:
		ring := make([]f32.Point, 0, 13)
		for i := 0; i <= 12; i++ {
			a := float64(i) * math.Pi / 6
			ring = append(ring, pt(0.8*float32(math.Cos(a)), 0.8*float32(math.Sin(a))))
		}
		strokePath(ops, ring, max(1, e.pxPerDp), col)
	case MarkSkipped:
		arc := make([]f32.Point, 0, 9)
		for i := 0; i <= 8; i++ {
			a := math.Pi + float64(i)*math.Pi/8 // the upper half, left to right
			arc = append(arc, pt(0.8*float32(math.Cos(a)), 0.3+0.8*float32(math.Sin(a))))
		}
		strokePath(ops, arc, w, col)
		fillPath(ops, []f32.Point{pt(0.4, 0.2), pt(1.2, 0.2), pt(0.8, 0.9)}, col)
	case MarkDot:
		fillEllipse(ops, cx-0.7*r, cy-0.7*r, cx+0.7*r, cy+0.7*r, col)
	case MarkAlert:
		strokePath(ops, []f32.Point{pt(0, -1), pt(0, 0.35)}, w, col)
		fillEllipse(ops, cx-0.18*r, cy+0.7*r, cx+0.18*r, cy+r, col)
	case MarkInfo:
		fillEllipse(ops, cx-0.18*r, cy-r, cx+0.18*r, cy-0.65*r, col)
		strokePath(ops, []f32.Point{pt(0, -0.3), pt(0, 1)}, w, col)
	case MarkArrow:
		strokePath(ops, []f32.Point{pt(-1, 0), pt(0.9, 0)}, w, col)
		strokePath(ops, []f32.Point{pt(0.3, -0.6), pt(0.95, 0), pt(0.3, 0.6)}, w, col)
	}
}
