package main

// IME glue. Gio's text-input contract (gioui.org/io/key) addresses the
// document in runes from its start: the widget reports its selection
// (key.SelectionCmd, with the caret's position for the candidate window and
// the composition's bounds) and a snippet of text around it (key.SnippetCmd);
// the platform layer (app/os_*.go) answers with key.EditEvent (replace a rune
// range with text: typing, preedit updates and commits all come this way),
// key.SelectionEvent, key.CompositionEvent (the range of the preedit, which
// lives *in the document*) and key.SnippetEvent (please send this range).
//
// A code editor stores lines, so the glue keeps a lazily computed table of
// rune offsets of line starts (valid up to the first edited line).

import (
	"fmt"
	"image"
	"strconv"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/layout"
)

type lineRunes struct {
	buf    *Buffer
	starts []int // starts[i]: rune offset of line i (a newline counts as 1)
	valid  int   // starts[0..valid] are valid
}

func (lr *lineRunes) reset(b *Buffer) {
	lr.buf = b
	lr.starts = make([]int, len(b.Lines)+1)
	lr.valid = 0
}

func (lr *lineRunes) changed(c EditResult) {
	if n := len(lr.buf.Lines) + 1; n != len(lr.starts) {
		if n > cap(lr.starts) {
			s := make([]int, n, n+n/8)
			copy(s, lr.starts[:lr.valid+1])
			lr.starts = s
		} else {
			lr.starts = lr.starts[:n]
		}
	}
	lr.valid = min(lr.valid, c.Line)
}

func (lr *lineRunes) ensure(l int) {
	if l >= len(lr.starts) {
		l = len(lr.starts) - 1
	}
	for lr.valid < l {
		lr.starts[lr.valid+1] = lr.starts[lr.valid] + utf8.RuneCountInString(lr.buf.Lines[lr.valid]) + 1
		lr.valid++
	}
}

func (lr *lineRunes) offset(p Pos) int {
	lr.ensure(p.Line)
	return lr.starts[p.Line] + utf8.RuneCountInString(lr.buf.Lines[p.Line][:p.Col])
}

// pos converts a rune offset to a position. hint is a line near it (the
// caret's), so the table is only extended as far as needed.
func (lr *lineRunes) pos(r int, hint int) Pos {
	if r < 0 {
		return Pos{}
	}
	lr.ensure(hint)
	l := hint
	if r >= lr.starts[hint] {
		for l+1 < len(lr.buf.Lines) {
			lr.ensure(l + 1)
			if lr.starts[l+1] > r {
				break
			}
			l++
		}
	} else {
		lo, hi := 0, hint
		for lo < hi {
			m := (lo + hi + 1) / 2
			if lr.starts[m] <= r {
				lo = m
			} else {
				hi = m - 1
			}
		}
		l = lo
	}
	s := lr.buf.Lines[l]
	n := r - lr.starts[l]
	b := 0
	for n > 0 && b < len(s) {
		_, sz := utf8.DecodeRuneInString(s[b:])
		b += sz
		n--
	}
	return Pos{l, b}
}

type imeState struct {
	lines   lineRunes
	compose key.Range // rune range of the preedit in the document; -1 when none
	// plat is the selection as the platform layer believes it is (our last
	// SelectionCmd, or its last SelectionEvent).
	plat              key.Range
	expectSel         key.Range
	expectValid       bool
	sentRange         key.Range
	sentCaret         key.Caret
	sentBounds        image.Rectangle
	sentValid         bool
	wantSnippet       key.Range
	snippet           key.Snippet
	snippetVersion    int
	version           int
	EditEvents        int
	CompositionEvents int
}

func (s *imeState) reset() {
	s.compose = key.Range{Start: -1, End: -1}
	s.wantSnippet = key.Range{Start: -1, End: -1}
}

func normR(r key.Range) key.Range {
	if r.Start > r.End {
		r.Start, r.End = r.End, r.Start
	}
	return r
}

// imeEdit applies a key.EditEvent.
func (e *Editor) imeEdit(ke key.EditEvent) {
	e.ime.EditEvents++
	e.ime.version++
	composing := e.ime.compose.Start >= 0
	r := normR(ke.Range)
	if !composing && r == normR(e.ime.plat) {
		// Plain typing at the caret as the platform sees it: insert at
		// every cursor. This also absorbs ranges that are stale because a
		// key we handled ourselves (Enter, Backspace) moved the caret after
		// the platform's copy of the selection was last updated.
		e.Insert(ke.Text)
		n := r.Start + utf8.RuneCountInString(ke.Text)
		e.ime.plat = key.Range{Start: n, End: n}
		e.ime.expectSel, e.ime.expectValid = e.ime.plat, true
		return
	}
	// An input method replacing a specific range (preedit, commit,
	// surrounding-text deletion): apply it literally, at one cursor.
	hint := e.cursors[e.primary].Head.Line
	from := e.ime.lines.pos(r.Start, hint)
	to := e.ime.lines.pos(r.End, hint)
	e.cursors = []Cursor{{Anchor: from, Head: from, Goal: -1}}
	e.primary = 0
	e.applyEdits([]Edit{{From: from, To: to, Text: ke.Text}})
	e.ime.expectValid = false
}

func (e *Editor) imeSelection(ke key.SelectionEvent) {
	r := key.Range(ke)
	if e.ime.expectValid && normR(r) == normR(e.ime.expectSel) {
		e.ime.expectValid = false
		return
	}
	e.ime.expectValid = false
	e.ime.plat = r
	hint := e.cursors[e.primary].Head.Line
	head := e.ime.lines.pos(r.Start, hint)
	anchor := e.ime.lines.pos(r.End, hint)
	e.cursors = []Cursor{{Anchor: anchor, Head: head, Goal: -1}}
	e.primary = 0
}

// composeOnLine returns the x range of the composition on line l.
func (e *Editor) composeOnLine(l int, sl *shapedLine) (float32, float32, bool) {
	c := normR(e.ime.compose)
	hint := e.cursors[e.primary].Head.Line
	if hint < l-1 || hint > l+1 {
		return 0, 0, false
	}
	from := e.ime.lines.pos(c.Start, hint)
	to := e.ime.lines.pos(c.End, hint)
	if l < from.Line || l > to.Line {
		return 0, 0, false
	}
	a, b := float32(0), sl.width
	if l == from.Line {
		a = sl.X(from.Col)
	}
	if l == to.Line {
		b = sl.X(to.Col)
	}
	return min(a, b), max(a, b), true
}

// updateIME reports the primary selection, the caret rectangle and the
// composition bounds (for the candidate window), and the snippet.
func (e *Editor) updateIME(gtx layout.Context) {
	c := e.cursors[e.primary]
	rng := key.Range{Start: e.ime.lines.offset(c.Head), End: e.ime.lines.offset(c.Anchor)}
	y := float32(c.Head.Line)*e.lineH - e.scrollY
	base := y + e.lineBase()
	caret := key.Caret{
		Pos:     f32.Pt(e.textX()+e.colX(c.Head.Line, c.Head.Col), base),
		Ascent:  e.ascent,
		Descent: e.descent,
	}
	var bounds image.Rectangle
	if e.ime.compose.Start >= 0 {
		sl := e.ls.Line(e.buf.Lines[c.Head.Line])
		if a, b, ok := e.composeOnLine(c.Head.Line, sl); ok {
			bounds = rectF(e.textX()+a, base-e.ascent, e.textX()+b, base+e.descent)
		}
	}
	if !e.ime.sentValid || rng != e.ime.sentRange || caret != e.ime.sentCaret || bounds != e.ime.sentBounds {
		e.logIME("->", "SelectionCmd", "range=[%d,%d) caret=(%.1f,%.1f asc=%.1f desc=%.1f) compositionBounds=%v", rng.Start, rng.End, caret.Pos.X, caret.Pos.Y, caret.Ascent, caret.Descent, bounds)
		gtx.Execute(key.SelectionCmd{Tag: e, Range: rng, Caret: caret, CompositionBounds: bounds})
		e.ime.sentRange, e.ime.sentCaret, e.ime.sentBounds, e.ime.sentValid = rng, caret, bounds, true
		e.ime.plat = rng
	}
	// Snippet: what the platform asked for, else the caret's surroundings.
	want := e.ime.wantSnippet
	if want.Start < 0 {
		want = key.Range{Start: max(0, rng.Start-256), End: rng.Start + 256}
	}
	want = normR(want)
	if want != e.ime.snippet.Range || e.ime.version != e.ime.snippetVersion {
		hint := c.Head.Line
		from := e.ime.lines.pos(want.Start, hint)
		to := e.ime.lines.pos(want.End, hint)
		sn := key.Snippet{Range: key.Range{Start: e.ime.lines.offset(from), End: e.ime.lines.offset(to)}, Text: e.textRange(from, to)}
		if sn != e.ime.snippet {
			e.logIME("->", "SnippetCmd", "range=[%d,%d) text=%s", sn.Range.Start, sn.Range.End, quoteCP(sn.Text))
			gtx.Execute(key.SnippetCmd{Tag: e, Snippet: sn})
			e.ime.snippet = sn
		}
		e.ime.snippetVersion = e.ime.version
	}
}

func (e *Editor) logIME(dir, kind, f string, a ...any) {
	if e.IMELog != nil {
		e.IMELog(dir, kind, fmt.Sprintf(f, a...))
	}
}

// quoteCP quotes s and lists its code points (so that a missing glyph in the
// test screen's font cannot hide what the input method actually sent).
func quoteCP(s string) string {
	out := strconv.Quote(s)
	if s == "" {
		return out
	}
	out += " ["
	n := 0
	for _, r := range s {
		if n == 12 {
			out += " ..."
			break
		}
		if n > 0 {
			out += " "
		}
		out += fmt.Sprintf("U+%04X", r)
		n++
	}
	return out + "]"
}
