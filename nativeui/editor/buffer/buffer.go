package buffer

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// The buffer is an array of lines cut into chunks (a two-level B-tree, in
// effect). The phase-0 spike used one flat []string: reading a line is a
// slice index, but every edit that adds or removes a line copies the whole
// slice (0.8 MB for 50,000 lines), and Enter at 100 cursors did that 100
// times (124 ms worst frame in E5). Here an edit touches one chunk of at most
// chunkMax lines, plus a prefix-sum pass over the chunk table (about 200
// entries for 50,000 lines). Each chunk also keeps the rune count of every
// line, so converting between positions and document rune offsets (which
// Gio's IME protocol uses) is a binary search plus a scan of one chunk, not
// a scan of the document.
//
// A piece table or a rope would make huge single-line files cheaper to edit
// (a line here is an immutable Go string, rebuilt on every edit to it); code
// is short lines, so lines were kept as the unit.
const (
	chunkMax = 512 // a chunk with more lines is split in two
	chunkMin = 64  // a chunk with fewer lines is merged into a neighbour
)

type chunk struct {
	lines  []string
	runes  []int32 // rune count of each line
	nbytes int     // sum of len(lines[i])
	nrunes int     // sum of runes[i]
}

func runeCount(s string) int32 { return int32(utf8.RuneCountInString(s)) }

func (c *chunk) set(i int, s string) {
	r := runeCount(s)
	c.nbytes += len(s) - len(c.lines[i])
	c.nrunes += int(r - c.runes[i])
	c.lines[i], c.runes[i] = s, r
}

// replace replaces lines [i, j) with ins.
func (c *chunk) replace(i, j int, ins []string) {
	for k := i; k < j; k++ {
		c.nbytes -= len(c.lines[k])
		c.nrunes -= int(c.runes[k])
	}
	rs := make([]int32, len(ins))
	for k, s := range ins {
		rs[k] = runeCount(s)
		c.nbytes += len(s)
		c.nrunes += int(rs[k])
	}
	c.lines = slices.Replace(c.lines, i, j, ins...)
	c.runes = slices.Replace(c.runes, i, j, rs...)
}

func newChunk(lines []string) *chunk {
	c := &chunk{}
	c.replace(0, 0, lines)
	return c
}

// Buffer is a text buffer indexed by line. The zero value is not usable;
// create one with New. A Buffer is not safe for concurrent use.
type Buffer struct {
	chunks []*chunk
	// Prefix sums over chunks: lineStart[i] is the index of chunks[i]'s first
	// line, byteStart and runeStart its offset in the document (a line break
	// counts as one byte and one rune). Entries [0, valid] are up to date.
	lineStart, byteStart, runeStart []int
	valid                           int
	nlines                          int
	eol                             string
	version                         uint64
}

// New returns a buffer holding text. A text that contains "\r\n" is
// normalized to "\n" and EOL reports "\r\n"; a lone "\r" stays in the line.
func New(text string) *Buffer {
	b := &Buffer{}
	b.SetText(text)
	return b
}

// SetText replaces the whole content, as New does.
func (b *Buffer) SetText(text string) {
	b.eol = "\n"
	if strings.Contains(text, "\r\n") {
		b.eol = "\r\n"
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	lines := strings.Split(text, "\n")
	b.chunks = b.chunks[:0]
	const fill = chunkMax / 2
	for i := 0; i < len(lines); i += fill {
		b.chunks = append(b.chunks, newChunk(lines[i:min(i+fill, len(lines))]))
	}
	b.nlines = len(lines)
	b.valid = 0
	b.version++
}

// EOL returns the line ending of the text the buffer was created with: "\n"
// or "\r\n". WriteTo uses it.
func (b *Buffer) EOL() string { return b.eol }

// SetEOL sets the line ending WriteTo writes ("\n" or "\r\n").
func (b *Buffer) SetEOL(eol string) { b.eol = eol }

// Version is incremented by every change to the content.
func (b *Buffer) Version() uint64 { return b.version }

// LineCount returns the number of lines; it is at least 1 (an empty buffer
// has one empty line), and a text that ends with a newline has an empty
// last line.
func (b *Buffer) LineCount() int { return b.nlines }

// index brings the prefix sums up to date.
func (b *Buffer) index() {
	n := len(b.chunks)
	if b.valid == n && len(b.lineStart) == n+1 {
		return
	}
	if len(b.lineStart) != n+1 {
		if cap(b.lineStart) < n+1 {
			grow := func(s []int) []int { t := make([]int, n+1, n+1+n/4); copy(t, s); return t }
			b.lineStart, b.byteStart, b.runeStart = grow(b.lineStart), grow(b.byteStart), grow(b.runeStart)
		} else {
			b.lineStart, b.byteStart, b.runeStart = b.lineStart[:n+1], b.byteStart[:n+1], b.runeStart[:n+1]
		}
		b.valid = min(b.valid, n)
	}
	b.lineStart[0], b.byteStart[0], b.runeStart[0] = 0, 0, 0
	for i := b.valid; i < n; i++ {
		c := b.chunks[i]
		b.lineStart[i+1] = b.lineStart[i] + len(c.lines)
		b.byteStart[i+1] = b.byteStart[i] + c.nbytes + len(c.lines)
		b.runeStart[i+1] = b.runeStart[i] + c.nrunes + len(c.lines)
	}
	b.valid = n
}

func (b *Buffer) invalidate(ci int) { b.valid = min(b.valid, max(ci, 0)) }

// locate returns the chunk holding line l and the line's index in it. For
// l == LineCount() it returns the end of the last chunk.
func (b *Buffer) locate(l int) (ci, off int) {
	b.index()
	n := len(b.chunks)
	ci = sort.Search(n, func(i int) bool { return b.lineStart[i+1] > l })
	if ci == n {
		ci = n - 1
	}
	return ci, l - b.lineStart[ci]
}

// Line returns line l (0 ≤ l < LineCount()) without its line ending.
func (b *Buffer) Line(l int) string {
	ci, off := b.locate(l)
	return b.chunks[ci].lines[off]
}

// LineRunes returns the number of runes in line l.
func (b *Buffer) LineRunes(l int) int {
	ci, off := b.locate(l)
	return int(b.chunks[ci].runes[off])
}

// Len returns the length of the text in bytes, with "\n" line breaks.
func (b *Buffer) Len() int {
	b.index()
	return b.byteStart[len(b.chunks)] - 1
}

// RuneCount returns the length of the text in runes, a line break counting
// as one.
func (b *Buffer) RuneCount() int {
	b.index()
	return b.runeStart[len(b.chunks)] - 1
}

// Text returns the whole text with "\n" line breaks.
func (b *Buffer) Text() string {
	var sb strings.Builder
	sb.Grow(b.Len())
	b.writeLines(&sb, "\n")
	return sb.String()
}

func (b *Buffer) writeLines(sb *strings.Builder, eol string) {
	first := true
	for _, c := range b.chunks {
		for _, s := range c.lines {
			if !first {
				sb.WriteString(eol)
			}
			first = false
			sb.WriteString(s)
		}
	}
}

// WriteTo writes the text with the line ending EOL returns.
func (b *Buffer) WriteTo(w io.Writer) (int64, error) {
	var sb strings.Builder
	b.writeLines(&sb, b.eol)
	n, err := io.WriteString(w, sb.String())
	return int64(n), err
}

// End returns the position after the last character.
func (b *Buffer) End() Pos {
	l := b.nlines - 1
	return Pos{l, len(b.Line(l))}
}

// isBoundary reports whether col is a rune boundary of s, as utf8 decoding
// steps through s (an invalid byte is a rune of its own).
func isBoundary(s string, col int) bool {
	if col <= 0 || col >= len(s) || utf8.RuneStart(s[col]) {
		return true
	}
	for i := col - 1; i >= max(0, col-3); i-- {
		if utf8.RuneStart(s[i]) {
			_, n := utf8.DecodeRuneInString(s[i:])
			return i+n <= col
		}
	}
	return true
}

// Valid reports whether p is a position in the buffer on a rune boundary.
func (b *Buffer) Valid(p Pos) bool {
	if p.Line < 0 || p.Line >= b.nlines || p.Col < 0 {
		return false
	}
	s := b.Line(p.Line)
	return p.Col <= len(s) && isBoundary(s, p.Col)
}

// Clamp returns the valid position nearest to p: the line and column are
// limited to the buffer, and a column inside a UTF-8 sequence moves back to
// the sequence's start.
func (b *Buffer) Clamp(p Pos) Pos {
	if p.Line < 0 {
		return Pos{}
	}
	if p.Line >= b.nlines {
		return b.End()
	}
	s := b.Line(p.Line)
	p.Col = min(max(p.Col, 0), len(s))
	for !isBoundary(s, p.Col) {
		p.Col--
	}
	return p
}

// Slice returns the text in [from, to) with "\n" line breaks. Both must be
// valid and from must not come after to.
func (b *Buffer) Slice(from, to Pos) string {
	if from.Line == to.Line {
		return b.Line(from.Line)[from.Col:to.Col]
	}
	var sb strings.Builder
	sb.WriteString(b.Line(from.Line)[from.Col:])
	for l := from.Line + 1; l < to.Line; l++ {
		sb.WriteByte('\n')
		sb.WriteString(b.Line(l))
	}
	sb.WriteByte('\n')
	sb.WriteString(b.Line(to.Line)[:to.Col])
	return sb.String()
}

// RuneOffset returns the offset of p from the start of the document in
// runes, a line break counting as one rune (the unit of Gio's IME protocol).
func (b *Buffer) RuneOffset(p Pos) int {
	ci, off := b.locate(p.Line)
	c := b.chunks[ci]
	r := b.runeStart[ci]
	for k := 0; k < off; k++ {
		r += int(c.runes[k]) + 1
	}
	return r + utf8.RuneCountInString(c.lines[off][:p.Col])
}

// PosAtRune is the inverse of RuneOffset. An offset out of range is clamped
// to the document.
func (b *Buffer) PosAtRune(r int) Pos {
	if r <= 0 {
		return Pos{}
	}
	b.index()
	n := len(b.chunks)
	if r >= b.runeStart[n]-1 {
		return b.End()
	}
	ci := sort.Search(n, func(i int) bool { return b.runeStart[i+1] > r })
	c := b.chunks[ci]
	r -= b.runeStart[ci]
	k := 0
	for ; k < len(c.lines)-1 && r > int(c.runes[k]); k++ {
		r -= int(c.runes[k]) + 1
	}
	s := c.lines[k]
	col := 0
	for ; r > 0 && col < len(s); r-- {
		_, sz := utf8.DecodeRuneInString(s[col:])
		col += sz
	}
	return Pos{b.lineStart[ci] + k, col}
}

// splice replaces lines [l, l+del) with ins.
func (b *Buffer) splice(l, del int, ins []string) {
	ci, off := b.locate(l)
	c := b.chunks[ci]
	b.invalidate(ci)
	n := min(del, len(c.lines)-off)
	rem := del - n
	c.replace(off, off+n, ins)
	for rem > 0 {
		d := b.chunks[ci+1]
		if rem >= len(d.lines) {
			rem -= len(d.lines)
			b.chunks = slices.Delete(b.chunks, ci+1, ci+2)
			continue
		}
		d.replace(0, rem, nil)
		rem = 0
	}
	b.nlines += len(ins) - del
	b.rebalance(ci)
}

// rebalance splits chunk ci if it is too large, or merges it into a
// neighbour if it is too small.
func (b *Buffer) rebalance(ci int) {
	c := b.chunks[ci]
	switch {
	case len(c.lines) > chunkMax:
		const fill = chunkMax / 2
		var parts []*chunk
		for i := 0; i < len(c.lines); i += fill {
			j := min(i+fill, len(c.lines))
			p := &chunk{lines: slices.Clone(c.lines[i:j]), runes: slices.Clone(c.runes[i:j])}
			for k := range p.lines {
				p.nbytes += len(p.lines[k])
				p.nrunes += int(p.runes[k])
			}
			parts = append(parts, p)
		}
		b.chunks = slices.Replace(b.chunks, ci, ci+1, parts...)
		b.invalidate(ci)
	case len(c.lines) < chunkMin && len(b.chunks) > 1:
		a := ci
		if a == len(b.chunks)-1 {
			a--
		}
		x, y := b.chunks[a], b.chunks[a+1]
		if len(x.lines)+len(y.lines) > chunkMax {
			if len(c.lines) == 0 {
				b.chunks = slices.Delete(b.chunks, ci, ci+1)
				b.invalidate(ci)
			}
			return
		}
		x.lines = append(x.lines, y.lines...)
		x.runes = append(x.runes, y.runes...)
		x.nbytes += y.nbytes
		x.nrunes += y.nrunes
		b.chunks = slices.Delete(b.chunks, a+1, a+2)
		b.invalidate(a)
	}
}

// ErrOverlap is returned by Apply for edits whose ranges overlap.
var ErrOverlap = errors.New("buffer: overlapping edits")

// Result describes an applied set of edits. Starts, Ends and Removed are in
// the order the edits were given.
type Result struct {
	// Starts and Ends are where each edit's inserted text starts and ends in
	// the new document.
	Starts, Ends []Pos
	// Removed is the text each edit replaced.
	Removed []string
	// Order lists the edits' indices in document order (ties in the order
	// given). Edits that undo these must be given in this order.
	Order []int
	// Changes lists the replaced lines, in the order they were applied (from
	// the end of the document to the start), so that a listener applying
	// them one by one always sees valid line numbers.
	Changes []Change
}

// Apply applies edits at once: their positions all refer to the document
// before the call, as when typing at several cursors. Ranges must be valid
// positions (Valid) with From not after To, and must not overlap (two empty
// ranges at the same position are allowed: the first given comes first).
// On error the buffer is unchanged.
func (b *Buffer) Apply(edits []Edit) (Result, error) { return b.apply(edits, true) }

// inBounds is Valid without the rune boundary check.
func (b *Buffer) inBounds(p Pos) bool {
	return p.Line >= 0 && p.Line < b.nlines && p.Col >= 0 && p.Col <= len(b.Line(p.Line))
}

// apply is Apply; with runes false it doesn't require rune boundaries. Undo
// needs that: an edit can join invalid UTF-8 bytes into a rune (inserting
// "\xa5" after "\xe6\x97" makes "日"), and undoing it splits the rune again.
func (b *Buffer) apply(edits []Edit, runes bool) (Result, error) {
	valid := b.Valid
	if !runes {
		valid = b.inBounds
	}
	idx := make([]int, len(edits))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool { return edits[idx[i]].From.Less(edits[idx[j]].From) })
	for k, i := range idx {
		e := edits[i]
		if !valid(e.From) || !valid(e.To) || e.To.Less(e.From) {
			return Result{}, fmt.Errorf("buffer: invalid edit range %v-%v", e.From, e.To)
		}
		if k > 0 && e.From.Less(edits[idx[k-1]].To) {
			return Result{}, ErrOverlap
		}
	}
	res := Result{
		Starts:  make([]Pos, len(edits)),
		Ends:    make([]Pos, len(edits)),
		Removed: make([]string, len(edits)),
		Changes: make([]Change, 0, len(edits)),
		Order:   idx,
	}
	for i, e := range edits {
		res.Removed[i] = b.Slice(e.From, e.To)
	}
	// Apply from the last to the first, so earlier positions stay valid.
	for k := len(idx) - 1; k >= 0; k-- {
		e := edits[idx[k]]
		first := b.Line(e.From.Line)
		last := first
		if e.To.Line != e.From.Line {
			last = b.Line(e.To.Line)
		}
		joined := first[:e.From.Col] + e.Text + last[e.To.Col:]
		old := e.To.Line - e.From.Line + 1
		if old == 1 && !strings.Contains(e.Text, "\n") {
			ci, off := b.locate(e.From.Line)
			b.chunks[ci].set(off, joined)
			b.invalidate(ci)
			res.Changes = append(res.Changes, Change{e.From.Line, 1, 1})
			continue
		}
		ins := strings.Split(joined, "\n")
		b.splice(e.From.Line, old, ins)
		res.Changes = append(res.Changes, Change{e.From.Line, old, len(ins)})
	}
	// Map each edit's start and end through the edits before it.
	lineShift, lastOldLine, colShift := 0, -1, 0
	for _, i := range idx {
		e := edits[i]
		from := Pos{e.From.Line + lineShift, e.From.Col}
		if e.From.Line == lastOldLine {
			from.Col += colShift
		}
		end := from
		if nl := strings.Count(e.Text, "\n"); nl == 0 {
			end.Col += len(e.Text)
		} else {
			end = Pos{from.Line + nl, len(e.Text) - strings.LastIndexByte(e.Text, '\n') - 1}
		}
		res.Starts[i], res.Ends[i] = from, end
		lineShift += end.Line - from.Line - (e.To.Line - e.From.Line)
		lastOldLine = e.To.Line
		colShift = end.Col - e.To.Col
	}
	b.version++
	return res, nil
}
