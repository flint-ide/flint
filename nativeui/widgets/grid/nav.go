package grid

// Cell addresses a cell by display position (row) and column.
type Cell struct{ Row, Col int }

// Selection is the active cell and the block of cells from the anchor to it.
// The zero value selects nothing.
type Selection struct {
	Has            bool
	Active, Anchor Cell
}

// Rect is the selected block, normalised.
func (s Selection) Rect() Rect {
	return Rect{
		R0: min(s.Active.Row, s.Anchor.Row), C0: min(s.Active.Col, s.Anchor.Col),
		R1: max(s.Active.Row, s.Anchor.Row), C1: max(s.Active.Col, s.Anchor.Col),
	}
}

// Contains reports whether the cell is selected.
func (s Selection) Contains(row, col int) bool { return s.Has && s.Rect().Contains(row, col) }

// Single reports whether exactly one cell is selected.
func (s Selection) Single() bool { return s.Has && s.Active == s.Anchor }

func clamp(n, lo, hi int) int { return max(lo, min(hi, n)) }

// Set selects c; with extend the anchor stays (a Shift-click or Shift-arrow).
func (s *Selection) Set(c Cell, extend bool, rows, cols int) {
	if rows <= 0 || cols <= 0 {
		*s = Selection{}
		return
	}
	c = Cell{clamp(c.Row, 0, rows-1), clamp(c.Col, 0, cols-1)}
	if !s.Has || !extend {
		s.Anchor = c
	}
	s.Active, s.Has = c, true
}

// Move moves the active cell by dRow and dCol, like ResultsGrid's move: with
// nothing selected the first move selects the first cell of the row it was
// asked for (row 0), then it steps. Rows and columns stop at the ends.
func (s *Selection) Move(dRow, dCol int, extend bool, rows, cols int) {
	if rows <= 0 || cols <= 0 {
		return
	}
	if !s.Has {
		s.Set(Cell{0, 0}, false, rows, cols)
		return
	}
	s.Set(Cell{s.Active.Row + dRow, s.Active.Col + dCol}, extend, rows, cols)
}

// Edge jumps to the first or last column (dCol -1/+1) and, when rowToo, the
// first or last row (Ctrl+Home, Ctrl+End).
func (s *Selection) Edge(dRow, dCol int, extend bool, rows, cols int) {
	if rows <= 0 || cols <= 0 {
		return
	}
	c := s.Active
	if !s.Has {
		c = Cell{}
	}
	if dCol != 0 {
		c.Col = 0
		if dCol > 0 {
			c.Col = cols - 1
		}
	}
	if dRow != 0 {
		c.Row = 0
		if dRow > 0 {
			c.Row = rows - 1
		}
	}
	s.Set(c, extend, rows, cols)
}

// SelectAll selects every cell.
func (s *Selection) SelectAll(rows, cols int) {
	if rows <= 0 || cols <= 0 {
		return
	}
	s.Has, s.Anchor, s.Active = true, Cell{0, 0}, Cell{rows - 1, cols - 1}
}

// SelectColumn selects a whole column (from the header's menu).
func (s *Selection) SelectColumn(col, rows int) {
	if rows <= 0 {
		return
	}
	s.Has, s.Anchor, s.Active = true, Cell{0, col}, Cell{rows - 1, col}
}

// SelectRow selects a whole row (a click on its number).
func (s *Selection) SelectRow(row, cols int) {
	if cols <= 0 {
		return
	}
	s.Has, s.Anchor, s.Active = true, Cell{row, 0}, Cell{row, cols - 1}
}

// Clamp keeps the selection inside a grid of the given size (after the rows
// or columns changed); an empty grid clears it.
func (s *Selection) Clamp(rows, cols int) {
	if !s.Has {
		return
	}
	if rows <= 0 || cols <= 0 {
		*s = Selection{}
		return
	}
	s.Active = Cell{clamp(s.Active.Row, 0, rows-1), clamp(s.Active.Col, 0, cols-1)}
	s.Anchor = Cell{clamp(s.Anchor.Row, 0, rows-1), clamp(s.Anchor.Col, 0, cols-1)}
}

// ---- scroll and geometry maths (pixels) ----

// Reveal returns the scroll offset that shows the span [pos, pos+size) in a
// view of length view, moving the offset as little as possible. keepStart is
// the length at the view's start that is covered by frozen content (the
// header, the row-number gutter): the span is kept clear of it.
func Reveal(off, pos, size, view, keepStart int) int {
	if pos < off+keepStart {
		return max(pos-keepStart, 0)
	}
	if pos+size > off+view {
		return pos + size - view
	}
	return off
}

// VisibleRows returns the rows [first, last) that show in a body of height
// viewH scrolled by off, plus extra rows either side; n is the row count.
func VisibleRows(off, rowH, viewH, n, extra int) (first, last int) {
	if rowH <= 0 || n <= 0 {
		return 0, 0
	}
	first = max(off/rowH-extra, 0)
	last = min((off+viewH+rowH-1)/rowH+extra, n)
	return first, max(last, first)
}

// Offsets returns the left edge of every column and, last, the total width.
func Offsets(widths []int) []int {
	out := make([]int, len(widths)+1)
	for i, w := range widths {
		out[i+1] = out[i] + w
	}
	return out
}

// ColAt returns the column that holds x (in content coordinates, 0 at the
// first column) or -1.
func ColAt(offsets []int, x int) int {
	n := len(offsets) - 1
	if n <= 0 || x < 0 || x >= offsets[n] {
		return -1
	}
	lo, hi := 0, n-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if offsets[mid] <= x {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// EdgeAt returns the column whose right edge is within slop of x, or -1: the
// grip a header drag resizes by. Content coordinates, as ColAt.
func EdgeAt(offsets []int, x, slop int) int {
	n := len(offsets) - 1
	if n <= 0 {
		return -1
	}
	c := ColAt(offsets, x)
	if c < 0 {
		// Past the last edge by up to slop.
		if x >= offsets[n] && x <= offsets[n]+slop {
			return n - 1
		}
		return -1
	}
	if offsets[c+1]-x <= slop {
		return c
	}
	if c > 0 && x-offsets[c] < slop {
		return c - 1
	}
	return -1
}

// ResizeWidth is a column's width after dragging by delta from start, at
// least min.
func ResizeWidth(start, delta, min int) int { return max(start+delta, min) }

// Clip limits a scroll offset to [0, max(content-view, 0)].
func Clip(off, content, view int) int { return clamp(off, 0, max(content-view, 0)) }
