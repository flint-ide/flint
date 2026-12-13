package main

import (
	"sort"
	"strings"
)

// Pos is a position in the buffer: a line index and a byte offset in that line.
type Pos struct {
	Line, Col int
}

func (a Pos) Less(b Pos) bool {
	return a.Line < b.Line || (a.Line == b.Line && a.Col < b.Col)
}

// Cursor is a selection: Anchor is where it started, Head where the caret is.
// An empty selection has Anchor == Head.
type Cursor struct {
	Anchor, Head Pos
	// Goal is the preferred x (in px) for vertical movement; <0 when unset.
	Goal float32
}

func (c Cursor) Empty() bool { return c.Anchor == c.Head }

func (c Cursor) Range() (from, to Pos) {
	if c.Head.Less(c.Anchor) {
		return c.Head, c.Anchor
	}
	return c.Anchor, c.Head
}

// Buffer is a line-based text buffer: one string per line, no trailing newline.
// Line splicing copies the slice header array (16 B per line), which is ~0.8 MB
// for 50k lines; fine for a prototype, a piece table or rope would avoid it.
type Buffer struct {
	Lines []string
}

func NewBuffer(text string) *Buffer {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return &Buffer{Lines: strings.Split(text, "\n")}
}

func (b *Buffer) Text() string { return strings.Join(b.Lines, "\n") }

func (b *Buffer) Clamp(p Pos) Pos {
	if p.Line < 0 {
		return Pos{}
	}
	if p.Line >= len(b.Lines) {
		l := len(b.Lines) - 1
		return Pos{l, len(b.Lines[l])}
	}
	if p.Col < 0 {
		p.Col = 0
	}
	if p.Col > len(b.Lines[p.Line]) {
		p.Col = len(b.Lines[p.Line])
	}
	return p
}

// Edit replaces [From, To) with Text.
type Edit struct {
	From, To Pos
	Text     string
}

// EditResult tells listeners (the highlighter) which lines changed.
type EditResult struct {
	Line     int // first line touched
	OldCount int // lines [Line, Line+OldCount) were replaced ...
	NewCount int // ... by this many lines
}

// Apply applies non-overlapping edits and returns, for each edit in the order
// given, the position just after its inserted text in the new document, plus
// the line changes in application order (descending).
func (b *Buffer) Apply(edits []Edit) (ends []Pos, changes []EditResult) {
	idx := make([]int, len(edits))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(i, j int) bool { return edits[idx[i]].From.Less(edits[idx[j]].From) })

	// Apply from the last to the first so earlier positions stay valid.
	for k := len(idx) - 1; k >= 0; k-- {
		e := edits[idx[k]]
		prefix := b.Lines[e.From.Line][:e.From.Col]
		suffix := b.Lines[e.To.Line][e.To.Col:]
		oldCount := e.To.Line - e.From.Line + 1
		if !strings.Contains(e.Text, "\n") {
			// Common case: no line splitting.
			b.Lines[e.From.Line] = prefix + e.Text + suffix
			if oldCount > 1 {
				b.Lines = append(b.Lines[:e.From.Line+1], b.Lines[e.To.Line+1:]...)
			}
			changes = append(changes, EditResult{e.From.Line, oldCount, 1})
			continue
		}
		newLines := strings.Split(prefix+e.Text+suffix, "\n")
		tail := b.Lines[e.To.Line+1:]
		out := make([]string, 0, len(b.Lines)-oldCount+len(newLines))
		out = append(out, b.Lines[:e.From.Line]...)
		out = append(out, newLines...)
		out = append(out, tail...)
		b.Lines = out
		changes = append(changes, EditResult{e.From.Line, oldCount, len(newLines)})
	}

	// Map each edit's end through the edits before it (ascending).
	ends = make([]Pos, len(edits))
	lineShift, lastOldLine, colShift := 0, -1, 0
	for _, i := range idx {
		e := edits[i]
		from := Pos{e.From.Line + lineShift, e.From.Col}
		if e.From.Line == lastOldLine {
			from.Col += colShift
		}
		nl := strings.Count(e.Text, "\n")
		var end Pos
		if nl == 0 {
			end = Pos{from.Line, from.Col + len(e.Text)}
		} else {
			end = Pos{from.Line + nl, len(e.Text) - strings.LastIndexByte(e.Text, '\n') - 1}
		}
		ends[i] = end
		lineShift += nl - (e.To.Line - e.From.Line)
		lastOldLine = e.To.Line
		colShift = end.Col - e.To.Col
	}
	return ends, changes
}
