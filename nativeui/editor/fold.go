package editor

// Code folding (@codemirror/language foldGutter and foldKeymap, both in
// lib/editorSetup.ts). The web editor takes fold ranges from the language's
// syntax tree; here a range is a bracket block: a line whose last opening
// bracket ({, ( or [) is closed on a later line folds up to that line, and
// the folded line shows "…" and the closing line's rest ("func f() {…}"),
// as foldInside does. Hooks for a language's own ranges: Editor.FoldRange.

import (
	"slices"

	"gioui.org/io/key"
	"gioui.org/op"

	"flint/nativeui/editor/buffer"
)

// foldRange hides lines start+1..end; the end line's text from endCol is
// shown after the placeholder.
type foldRange struct {
	start, end, endCol int
}

// foldState is the folded ranges, sorted and not overlapping.
type foldState struct {
	r []foldRange
}

// maxFoldScan bounds the search for a block's closing bracket, in lines.
const maxFoldScan = 5000

func (f *foldState) hidden() int {
	n := 0
	for _, r := range f.r {
		n += r.end - r.start
	}
	return n
}

// row returns the visual row of line l (a hidden line's row is its fold's).
func (f *foldState) row(l int) int {
	if len(f.r) == 0 {
		return l
	}
	n := l
	for _, r := range f.r {
		if r.end < l {
			n -= r.end - r.start
		} else if r.start < l {
			return n - (l - r.start)
		} else {
			break
		}
	}
	return n
}

// lineOfRow returns the line shown at visual row row.
func (f *foldState) lineOfRow(row int) int {
	l := row
	for _, r := range f.r {
		if r.start < l {
			l += r.end - r.start
		} else {
			break
		}
	}
	return l
}

// next returns the next visible line after l.
func (f *foldState) next(l int) int {
	if r, ok := f.at(l); ok {
		return r.end + 1
	}
	return l + 1
}

// at returns the fold that starts at line l.
func (f *foldState) at(l int) (foldRange, bool) {
	for _, r := range f.r {
		if r.start == l {
			return r, true
		}
		if r.start > l {
			break
		}
	}
	return foldRange{}, false
}

// hiddenLine reports whether line l is inside a fold.
func (f *foldState) hiddenLine(l int) bool {
	for _, r := range f.r {
		if l > r.start && l <= r.end {
			return true
		}
		if r.start >= l {
			break
		}
	}
	return false
}

func (f *foldState) add(n foldRange) {
	// Folding a block that contains folds replaces them.
	f.r = slices.DeleteFunc(f.r, func(r foldRange) bool { return r.start >= n.start && r.end <= n.end })
	for _, r := range f.r {
		if r.start <= n.start && r.end >= n.end {
			return // inside a fold already
		}
	}
	i, _ := slices.BinarySearchFunc(f.r, n.start, func(r foldRange, s int) int { return r.start - s })
	f.r = slices.Insert(f.r, i, n)
}

// edited keeps folds through an edit: an edit inside a fold (or one that
// adds or removes lines at its first line) unfolds it.
func (f *foldState) edited(changes []buffer.Change) {
	if len(f.r) == 0 {
		return
	}
	for _, c := range changes {
		out := f.r[:0]
		for _, r := range f.r {
			d := c.New - c.Old
			switch {
			case c.Old > 0 && c.Line+c.Old <= r.start, c.Old == 0 && c.Line <= r.start:
				r.start += d
				r.end += d
			case c.Line > r.end:
			case c.Line == r.start && c.Old == 1:
				// an edit on the folded line itself: the opener ends the
				// last of the lines it became
				r.start += d
				r.end += d
			default:
				continue
			}
			out = append(out, r)
		}
		f.r = out
	}
}

// foldableHint reports whether line l ends with an opening bracket, the
// cheap test the fold column draws its marker by (the range itself is
// found on click).
func (e *Editor) foldableHint(l int) bool {
	if e.Hooks.FoldRange != nil {
		_, ok := e.Hooks.FoldRange(l)
		return ok
	}
	s := e.lineText(l)
	for i := len(s) - 1; i >= 0; i-- {
		switch s[i] {
		case ' ', '\t':
			continue
		case '{', '(', '[':
			return true
		}
		return false
	}
	return false
}

// foldRangeAt returns the block that starts on line l.
func (e *Editor) foldRangeAt(l int) (foldRange, bool) {
	buf := e.doc.Buffer()
	if l < 0 || l >= buf.LineCount() {
		return foldRange{}, false
	}
	if e.Hooks.FoldRange != nil {
		end, ok := e.Hooks.FoldRange(l)
		if !ok || end <= l || end >= buf.LineCount() {
			return foldRange{}, false
		}
		s := buf.Line(end)
		col := len(s) - len(trimLeftSpace(s))
		return foldRange{start: l, end: end, endCol: col}, true
	}
	// The last opening bracket on the line that the line doesn't close.
	s := buf.Line(l)
	var stack []int
	scanBrackets(s, 0, func(i int, b byte) bool {
		if isOpen(b) {
			stack = append(stack, i)
		} else if len(stack) > 0 {
			stack = stack[:len(stack)-1]
		}
		return true
	})
	if len(stack) == 0 {
		return foldRange{}, false
	}
	at := buffer.Pos{Line: l, Col: stack[len(stack)-1]}
	m, ok := e.matchBracket(at, maxFoldScan*200)
	if !ok || m.Line <= l {
		return foldRange{}, false
	}
	return foldRange{start: l, end: m.Line, endCol: m.Col}, true
}

// Fold folds the block that starts on line l, or else the innermost block
// around it (foldCode's foldableContainer). It reports whether it folded.
func (e *Editor) Fold(l int) bool {
	for s := l; s >= 0 && s > l-maxFoldScan; s-- {
		if r, ok := e.foldRangeAt(s); ok && r.end >= l && (s == l || r.end > l) {
			e.folds.add(r)
			e.keepCursorsVisible()
			return true
		}
	}
	return false
}

// Unfold removes the folds on or around line l; it reports whether there
// were any.
func (e *Editor) Unfold(l int) bool {
	n := len(e.folds.r)
	e.folds.r = slices.DeleteFunc(e.folds.r, func(r foldRange) bool { return l >= r.start && l <= r.end })
	return len(e.folds.r) != n
}

// FoldAll folds every top-level block (foldAll).
func (e *Editor) FoldAll() {
	buf := e.doc.Buffer()
	for l := 0; l < buf.LineCount(); l++ {
		if !e.foldableHint(l) {
			continue
		}
		if r, ok := e.foldRangeAt(l); ok {
			e.folds.add(r)
			l = r.end - 1
		}
	}
	e.keepCursorsVisible()
}

// UnfoldAll removes every fold (unfoldAll).
func (e *Editor) UnfoldAll() { e.folds.r = nil }

// Folds returns the folded ranges as (first line, last line) pairs: lines
// first+1..last are hidden.
func (e *Editor) Folds() [][2]int {
	out := make([][2]int, len(e.folds.r))
	for i, r := range e.folds.r {
		out[i] = [2]int{r.start, r.end}
	}
	return out
}

// unfoldAt unfolds the folds that hide line l (a cursor moved there).
func (e *Editor) unfoldAt(l int) {
	if e.folds.hiddenLine(l) {
		e.folds.r = slices.DeleteFunc(e.folds.r, func(r foldRange) bool { return l > r.start && l <= r.end })
	}
}

// keepCursorsVisible moves cursors out of folded lines to the fold's line.
func (e *Editor) keepCursorsVisible() {
	cs := append([]buffer.Cursor(nil), e.doc.Cursors()...)
	moved := false
	for i, c := range cs {
		if e.folds.hiddenLine(c.Head.Line) {
			for _, r := range e.folds.r {
				if c.Head.Line > r.start && c.Head.Line <= r.end {
					p := buffer.Pos{Line: r.start, Col: len(e.lineText(r.start))}
					cs[i] = buffer.Caret(p)
					moved = true
				}
			}
		}
	}
	if moved {
		e.doc.SetCursors(cs, e.doc.Primary())
	}
}

// foldKey handles foldKeymap: Ctrl-Shift-[ fold and Ctrl-Shift-] unfold
// (Cmd-Alt-[ and Cmd-Alt-] on macOS), Ctrl-Alt-[ fold all and Ctrl-Alt-]
// unfold all.
func (e *Editor) foldKey(k key.Event) bool {
	m := k.Modifiers
	open := k.Name == "[" || k.Name == "{"
	if !open && k.Name != "]" && k.Name != "}" {
		return false
	}
	line := e.doc.PrimaryCursor().Head.Line
	switch {
	case (!isMac() && m == key.ModCtrl|key.ModShift) || (isMac() && m == key.ModCommand|key.ModAlt):
		if open {
			e.Fold(line)
		} else {
			e.Unfold(line)
		}
		return true
	case m == key.ModCtrl|key.ModAlt:
		if open {
			e.FoldAll()
		} else {
			e.UnfoldAll()
		}
		return true
	}
	return false
}

// drawFoldPlaceholder draws "…" (.cm-foldPlaceholder: --bg-raised,
// --fg-muted) after a folded line, then the closing line's rest.
func (e *Editor) drawFoldPlaceholder(ops *op.Ops, r foldRange, sl *shapedLine, y float32) {
	x := e.textX() + sl.width + e.ls.cellW/2
	ph := e.ls.line("…")
	w := max(ph.width, e.ls.cellW) + e.ls.cellW/2
	pad := float32(int(e.lineH * 0.15))
	fillRect(ops, rectF(x, y+pad, x+w, y+e.lineH-pad), e.th.Color("--bg-raised"))
	e.drawGlyphRuns(ops, ph, nil, x+(w-ph.width)/2, y, e.th.Color("--fg-muted"))
	rest := e.lineText(r.end)[min(r.endCol, len(e.lineText(r.end))):]
	if rest != "" {
		e.drawGlyphRuns(ops, e.ls.line(rest), nil, x+w+e.ls.cellW/2, y, e.th.Color("--fg"))
	}
}

func trimLeftSpace(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[i:]
}
