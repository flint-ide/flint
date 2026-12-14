package editor

// Decorations that areas put in the text: a background over a range or
// whole lines, and dim text after the end of a line (the highlight and
// inline decorations of extensions, lib/editorDecorations.ts). Each owner
// (an area's own name, such as an extension's decoration set) replaces its
// own; they move with edits line by line, as diagnostics do.

import (
	"image"
	"maps"
	"slices"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"flint/nativeui/editor/buffer"
)

// Highlight is a background over [From, To), or over the lines From.Line to
// To.Line when Lines is set (.cm-ext-highlight, .cm-ext-highlight-line).
type Highlight struct {
	From, To buffer.Pos
	Lines    bool
	// Color is a theme variable ("--warn"), drawn at 14 % over the text's
	// background.
	Color string
	// Data is the owner's own value, kept as edits move the highlight.
	Data any
}

// LineNote is dim text after the end of a line (.cm-ext-inline).
type LineNote struct {
	Line int // 0-based
	Text string
	// Tooltip is shown when the pointer rests on the text.
	Tooltip string
	// Click, if set, runs on a primary press on the text, with its line as
	// edits have moved it; the text then shows as a link on hover.
	Click func(line int)
	// Data is the owner's own value, kept as edits move the note.
	Data any
}

// maxHighlightLines bounds one line-level highlight (MAX_HIGHLIGHT_LINES).
const maxHighlightLines = 2000

type decoState struct {
	hl    map[string][]Highlight
	notes map[string][]LineNote
	// drawn are the notes' boxes in the last frame, hoverBox the one under
	// the pointer.
	drawn    []drawnNote
	hoverBox image.Rectangle
}

type drawnNote struct {
	r    image.Rectangle
	note LineNote
}

func (d *decoState) edited(changes []buffer.Change) {
	for _, c := range changes {
		for _, hs := range d.hl {
			for i := range hs {
				hs[i].From.Line = mapLine(hs[i].From.Line, c)
				hs[i].To.Line = mapLine(hs[i].To.Line, c)
			}
		}
		for _, ns := range d.notes {
			for i := range ns {
				ns[i].Line = mapLine(ns[i].Line, c)
			}
		}
	}
}

// SetHighlights replaces the highlights of owner; nil or empty removes
// them.
func (e *Editor) SetHighlights(owner string, hs []Highlight) {
	if len(hs) == 0 {
		delete(e.deco.hl, owner)
		return
	}
	if e.deco.hl == nil {
		e.deco.hl = map[string][]Highlight{}
	}
	buf := e.doc.Buffer()
	out := make([]Highlight, len(hs))
	for i, h := range hs {
		h.From, h.To = buf.Clamp(h.From), buf.Clamp(h.To)
		if h.To.Less(h.From) {
			h.To = h.From
		}
		out[i] = h
	}
	e.deco.hl[owner] = out
}

// HighlightsFor are owner's highlights where edits have moved them.
func (e *Editor) HighlightsFor(owner string) []Highlight { return slices.Clone(e.deco.hl[owner]) }

// SetLineNotes replaces the notes of owner; nil or empty removes them.
func (e *Editor) SetLineNotes(owner string, ns []LineNote) {
	if len(ns) == 0 {
		delete(e.deco.notes, owner)
		return
	}
	if e.deco.notes == nil {
		e.deco.notes = map[string][]LineNote{}
	}
	lines := e.doc.Buffer().LineCount()
	out := make([]LineNote, len(ns))
	for i, n := range ns {
		n.Line = min(max(n.Line, 0), lines-1)
		out[i] = n
	}
	e.deco.notes[owner] = out
}

// LineNotesFor are owner's notes where edits have moved them.
func (e *Editor) LineNotesFor(owner string) []LineNote { return slices.Clone(e.deco.notes[owner]) }

// drawHighlights draws the highlights' backgrounds, under the selection.
func (e *Editor) drawHighlights(ops *op.Ops, first, last int) {
	if len(e.deco.hl) == 0 {
		return
	}
	tx := e.textX()
	right := float32(e.size.X) - e.sbW
	for _, owner := range slices.Sorted(maps.Keys(e.deco.hl)) {
		for _, h := range e.deco.hl[owner] {
			c := e.th.Color(h.Color)
			c.A = uint8(int(c.A) * 14 / 100)
			to := h.To.Line
			if h.Lines {
				to = min(to, h.From.Line+maxHighlightLines-1)
			}
			for l := max(h.From.Line, first); l <= min(to, last); l++ {
				if e.folds.hiddenLine(l) {
					continue
				}
				y := e.lineTop(l)
				if h.Lines {
					fillRect(ops, rectF(e.gutterW, y, right, y+e.lineH), c)
					continue
				}
				sl := e.ls.line(e.lineText(l))
				a, b := float32(0), sl.width
				if l == h.From.Line {
					a = sl.x(h.From.Col)
				}
				if l == h.To.Line {
					b = sl.x(h.To.Col)
				}
				if b > a {
					fillRect(ops, rectF(tx+a, y, tx+b, y+e.lineH), c)
				}
			}
		}
	}
}

// drawLineNotes draws line l's notes after its text, 2 em apart, and keeps
// their boxes for the pointer. A folded line and the line of an inline
// suggestion show none.
func (e *Editor) drawLineNotes(ops *op.Ops, l int, sl *shapedLine, y float32) {
	if len(e.deco.notes) == 0 {
		return
	}
	if _, folded := e.folds.at(l); folded || (e.ghost.shown && e.ghost.pos.Line == l) {
		return
	}
	x := e.textX() + sl.width
	for _, owner := range slices.Sorted(maps.Keys(e.deco.notes)) {
		for _, n := range e.deco.notes[owner] {
			if n.Line != l || n.Text == "" {
				continue
			}
			x += 2 * e.px
			sl := e.ls.line(expandTabs(n.Text, e.tabWidth))
			r := rectF(x, y, x+sl.width, y+e.lineH)
			hovered := n.Click != nil && e.deco.hoverBox == r
			c := e.th.Color("--fg-faint")
			if hovered {
				c = e.th.Color("--accent")
				base := y + e.baseline() + e.descent*0.6
				fillRect(ops, rectF(x, base, x+sl.width, base+max(1, e.pxPerDp)), c)
			}
			e.drawGlyphRuns(ops, sl, nil, x, y, c)
			if n.Click != nil {
				st := clip.Rect(r).Push(ops)
				pointer.CursorPointer.Add(ops)
				st.Pop()
			}
			e.deco.drawn = append(e.deco.drawn, drawnNote{r: r, note: n})
			x += sl.width
		}
	}
}

// noteAt is the note under p, -1 for none.
func (e *Editor) noteAt(p image.Point) int {
	for i, n := range e.deco.drawn {
		if p.In(n.r) {
			return i
		}
	}
	return -1
}

// notePointer handles the pointer over the notes: their tooltip, the link
// look of a clickable one, and its click. It reports whether the event
// was a note's.
func (e *Editor) notePointer(gtx layout.Context, pe pointer.Event) bool {
	i := e.noteAt(image.Pt(int(pe.Position.X), int(pe.Position.Y)))
	switch pe.Kind {
	case pointer.Move:
		box := image.Rectangle{}
		if i >= 0 {
			box = e.deco.drawn[i].r
		}
		if box != e.deco.hoverBox {
			e.deco.hoverBox = box
			gtx.Execute(op.InvalidateCmd{})
		}
		if i < 0 {
			return false
		}
		n := e.deco.drawn[i].note
		if n.Tooltip != "" {
			e.startHover(gtx, pe, buffer.Pos{Line: n.Line, Col: len(e.lineText(n.Line))}, -1, n.Tooltip)
		} else {
			e.closeHover()
		}
		return true
	case pointer.Press:
		if i < 0 || (pe.Buttons != 0 && !pe.Buttons.Contain(pointer.ButtonPrimary)) {
			return false
		}
		n := e.deco.drawn[i].note
		if n.Click == nil {
			return false
		}
		n.Click(n.Line)
		return true
	}
	return false
}
