// Package buffer is the text model of the native code editor: a line-indexed
// text buffer, positions, edits that apply at several places at once (one per
// cursor), multiple cursors and selections, and undo/redo with grouping.
//
// It is pure Go and knows nothing about drawing or input, so it is tested on
// its own (unit, race and fuzz tests).
//
// Positions are a line index and a byte offset in that line (Pos). The
// document is UTF-8; lines are stored without their line ending, and "\r\n"
// is normalized to "\n" on load (the original ending is kept in EOL). Columns
// should be grapheme boundaries for anything a user sees (NextGrapheme,
// PrevGrapheme); the buffer itself only requires rune boundaries.
package buffer

// Pos is a position in the buffer: a line index (from 0) and a byte offset in
// that line (Col, from 0 to len(line)).
type Pos struct {
	Line, Col int
}

// Less reports whether p comes before q.
func (p Pos) Less(q Pos) bool {
	return p.Line < q.Line || (p.Line == q.Line && p.Col < q.Col)
}

// Cursor is one caret with its selection: Anchor is where the selection
// started, Head is where the caret is. An empty selection has Anchor == Head.
type Cursor struct {
	Anchor, Head Pos
	// Goal is the preferred x position, in pixels, for moving up and down
	// (so the caret keeps its column across short lines); negative when
	// unset. The buffer stores it but never reads it.
	Goal float32
}

// Caret returns an empty selection at p with no goal column.
func Caret(p Pos) Cursor { return Cursor{Anchor: p, Head: p, Goal: -1} }

// Empty reports whether the selection is empty.
func (c Cursor) Empty() bool { return c.Anchor == c.Head }

// Range returns the selection's start and end, in document order.
func (c Cursor) Range() (from, to Pos) {
	if c.Head.Less(c.Anchor) {
		return c.Head, c.Anchor
	}
	return c.Anchor, c.Head
}

// Edit replaces the text in [From, To) with Text. Text may contain "\n".
type Edit struct {
	From, To Pos
	Text     string
}

// Change tells listeners (a highlighter, a line cache) which lines an edit
// replaced: lines [Line, Line+Old) of the document before the change became
// lines [Line, Line+New) after it.
type Change struct {
	Line int
	Old  int
	New  int
}
