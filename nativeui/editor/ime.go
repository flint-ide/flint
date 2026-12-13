package editor

// IME glue. Gio's text-input contract (gioui.org/io/key) addresses the
// document in runes from its start: the widget reports its selection
// (key.SelectionCmd, with the caret's position for the candidate window and
// the composition's bounds) and a snippet of text around it (key.SnippetCmd);
// the platform layer (app/os_*.go) answers with key.EditEvent (replace a
// rune range with text: typing, preedit updates and commits all come this
// way), key.SelectionEvent, key.CompositionEvent (the range of the preedit,
// which lives in the document) and key.SnippetEvent (send this range).
//
// Rune offsets come from the buffer's line index (Buffer.RuneOffset and
// PosAtRune), which keeps per-line rune counts.
//
// Known platform gaps (upstream Gio, not patched here; see the spike's
// REPORT.md): on X11, IBus gets the raw X keycode instead of keycode-8
// (app/os_x11.go:612 in v0.10.3), which breaks most IBus engines, and the
// first preedit of each composition is dropped (app/ibus.go); macOS ignores
// the range in firstRectForCharacterRange; Windows has IMM32 only. IME on
// Wayland, macOS and Windows has been read in source, not run.

import (
	"image"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/layout"

	"flint/nativeui/editor/buffer"
)

type imeState struct {
	compose key.Range // rune range of the preedit in the document; -1 when none
	// plat is the selection as the platform layer believes it is (our last
	// SelectionCmd, or its last SelectionEvent).
	plat           key.Range
	expectSel      key.Range
	expectValid    bool
	sentRange      key.Range
	sentCaret      key.Caret
	sentBounds     image.Rectangle
	sentValid      bool
	wantSnippet    key.Range
	snippet        key.Snippet
	snippetVersion int
	version        int // incremented by every change to the text
}

func (s *imeState) reset() {
	s.compose = key.Range{Start: -1, End: -1}
	s.wantSnippet = key.Range{Start: -1, End: -1}
	s.expectValid = false
	s.sentValid = false
}

func normR(r key.Range) key.Range {
	if r.Start > r.End {
		r.Start, r.End = r.End, r.Start
	}
	return r
}

// imeEdit applies a key.EditEvent.
func (e *Editor) imeEdit(ke key.EditEvent) {
	if e.ReadOnly {
		return
	}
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
	buf := e.doc.Buffer()
	from, to := buf.PosAtRune(r.Start), buf.PosAtRune(r.End)
	e.apply([]buffer.Edit{{From: from, To: to, Text: ke.Text}}, buffer.EditInsert)
	e.ime.expectValid = false
}

// imeSelection applies a key.SelectionEvent, unless it is the echo of the
// selection we expect after our own insert.
func (e *Editor) imeSelection(ke key.SelectionEvent) {
	r := key.Range(ke)
	if e.ime.expectValid && normR(r) == normR(e.ime.expectSel) {
		e.ime.expectValid = false
		return
	}
	e.ime.expectValid = false
	e.ime.plat = r
	buf := e.doc.Buffer()
	e.doc.SetCursors([]buffer.Cursor{{Anchor: buf.PosAtRune(r.End), Head: buf.PosAtRune(r.Start), Goal: -1}}, 0)
	e.reveal = true
}

// compositionRange returns the preedit's range in the document.
func (e *Editor) compositionRange() (from, to buffer.Pos, ok bool) {
	if e.ime.compose.Start < 0 {
		return from, to, false
	}
	c := normR(e.ime.compose)
	buf := e.doc.Buffer()
	return buf.PosAtRune(c.Start), buf.PosAtRune(c.End), true
}

// updateIME reports the primary selection, the caret rectangle and the
// composition bounds (for the candidate window), and the snippet.
func (e *Editor) updateIME(gtx layout.Context) {
	buf := e.doc.Buffer()
	c := e.doc.PrimaryCursor()
	rng := key.Range{Start: buf.RuneOffset(c.Head), End: buf.RuneOffset(c.Anchor)}
	base := float32(c.Head.Line)*e.lineH - e.scrollY + e.baseline()
	caret := key.Caret{
		Pos:     f32.Pt(e.textX()+e.ls.line(buf.Line(c.Head.Line)).x(c.Head.Col), base),
		Ascent:  e.ascent,
		Descent: e.descent,
	}
	var bounds image.Rectangle
	if from, to, ok := e.compositionRange(); ok && from.Line == to.Line {
		sl := e.ls.line(buf.Line(from.Line))
		a, b := sl.x(from.Col), sl.x(to.Col)
		y := float32(from.Line)*e.lineH - e.scrollY + e.baseline()
		bounds = rectF(e.textX()+min(a, b), y-e.ascent, e.textX()+max(a, b), y+e.descent)
	}
	if !e.ime.sentValid || rng != e.ime.sentRange || caret != e.ime.sentCaret || bounds != e.ime.sentBounds {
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
		from, to := buf.PosAtRune(want.Start), buf.PosAtRune(want.End)
		sn := key.Snippet{Range: key.Range{Start: buf.RuneOffset(from), End: buf.RuneOffset(to)}, Text: buf.Slice(from, to)}
		if sn != e.ime.snippet {
			gtx.Execute(key.SnippetCmd{Tag: e, Snippet: sn})
			e.ime.snippet = sn
		}
		e.ime.snippetVersion = e.ime.version
	}
}
