package vt

import "strings"

// Pos is a cell position: an absolute row (0 is the oldest scrollback line)
// and a column.
type Pos struct{ Row, Col int }

// Less reports whether p comes before q in reading order.
func (p Pos) Less(q Pos) bool { return p.Row < q.Row || (p.Row == q.Row && p.Col < q.Col) }

// Selection is a range of cells in reading order, from where it was started
// (Anchor) to where it was extended to (Head); both ends are included.
//
// TODO(block-selection): only the linear (stream) selection is done; xterm's
// Alt-drag block selection is not.
type Selection struct {
	Active       bool
	Anchor, Head Pos
}

// Bounds returns the selection's ends in reading order.
func (s Selection) Bounds() (from, to Pos) {
	if s.Head.Less(s.Anchor) {
		return s.Head, s.Anchor
	}
	return s.Anchor, s.Head
}

// Contains reports whether the selection includes cell p.
func (s Selection) Contains(p Pos) bool {
	if !s.Active {
		return false
	}
	from, to := s.Bounds()
	return inRange(p, from, to)
}

func inRange(p, from, to Pos) bool { return !p.Less(from) && !to.Less(p) }

// wordSeparators are the characters that end a word for double-click
// selection: xterm.js's default wordSeparator option, which Flint's terminal
// does not change.
const wordSeparators = " ()[]{}',\"`"

// SetSelection replaces the selection.
func (s *Screen) SetSelection(sel Selection) {
	s.mu.Lock()
	s.sel = sel
	s.mu.Unlock()
	s.gen.Add(1)
}

// Selection returns the selection.
func (s *Screen) Selection() Selection {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sel
}

// ClearSelection removes the selection.
func (s *Screen) ClearSelection() { s.SetSelection(Selection{}) }

// HasSelection reports whether some text is selected.
func (s *Screen) HasSelection() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sel.Active
}

// SelectionText returns the selected text: rows joined by "\n", trailing
// blanks of each row removed, each wide character once.
//
// TODO(soft-wrap): rows a long line was wrapped into are joined with "\n"
// too, because cvt keeps no soft-wrap flag (see Resize); xterm.js joins them.
func (s *Screen) SelectionText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sel.Active {
		return ""
	}
	from, to := s.sel.Bounds()
	var out, line strings.Builder
	for r := from.Row; r <= to.Row; r++ {
		n := s.rowLenLocked(r)
		c0, c1 := 0, n-1
		if r == from.Row {
			c0 = from.Col
		}
		if r == to.Row {
			c1 = min(to.Col, n-1)
		}
		if c0 > 0 && isContinuation(s.cellLocked(r, c0)) {
			c0-- // the selection starts on the right half of a wide character
		}
		line.Reset()
		for x := max(c0, 0); x <= c1; x++ {
			c := s.cellLocked(r, x)
			switch {
			case c == nil:
				line.WriteByte(' ')
			case isContinuation(c):
			case c.Content == "":
				line.WriteByte(' ')
			default:
				line.WriteString(c.Content)
			}
		}
		out.WriteString(strings.TrimRight(line.String(), " "))
		if r != to.Row {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// WordAt returns the ends of the word around p, as double-click selects it;
// both are p when p is on a separator or a blank.
func (s *Screen) WordAt(p Pos) (from, to Pos) {
	s.mu.Lock()
	defer s.mu.Unlock()
	isWord := func(x int) bool {
		c := s.cellLocked(p.Row, x)
		switch {
		case c == nil:
			return false
		case isContinuation(c):
			return true // the right half of a wide character
		case c.Content == "" || c.Content == " ":
			return false
		}
		return !(len(c.Content) == 1 && strings.IndexByte(wordSeparators, c.Content[0]) >= 0)
	}
	if !isWord(p.Col) {
		return p, p
	}
	a, b := p.Col, p.Col
	for a > 0 && isWord(a-1) {
		a--
	}
	for n := s.rowLenLocked(p.Row); b < n-1 && isWord(b+1); b++ {
	}
	if isContinuation(s.cellLocked(p.Row, a)) && a > 0 {
		a--
	}
	return Pos{p.Row, a}, Pos{p.Row, b}
}

// LineBounds returns the first and last cell of an absolute row, as
// triple-click selects it.
func (s *Screen) LineBounds(row int) (from, to Pos) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Pos{row, 0}, Pos{row, max(s.rowLenLocked(row), s.cols) - 1}
}
