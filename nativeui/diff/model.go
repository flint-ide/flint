package diff

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"flint/internal/textdiff"
)

// CollapseOptions say which unchanged stretches are folded
// (frontend/src/lib/diffDecorations.ts CollapseOptions).
type CollapseOptions struct {
	// Margin is the number of unchanged lines kept visible around each change.
	Margin int
	// MinSize is the shortest unchanged stretch worth folding.
	MinSize int
}

// DefaultCollapse is the web diff view's setting (DiffView.tsx COLLAPSE).
var DefaultCollapse = CollapseOptions{Margin: 3, MinSize: 6}

// Fold is a folded unchanged stretch: its first 0-based line on each side
// and its length. Unchanged stretches have the same length on both sides, so
// folding keeps the sides aligned.
type Fold struct {
	A, B  int
	Lines int
}

// FoldsFor returns the unchanged stretches to fold. Port of foldsFor in
// frontend/src/lib/diffDecorations.ts: the stretch before the first hunk
// keeps no lines above it, the one after the last hunk none below it.
func FoldsFor(hunks []textdiff.Hunk, linesA int, opts CollapseOptions) []Fold {
	var folds []Fold
	a, b := 0, 0
	consider := func(endA int, first, last bool) {
		start, end := opts.Margin, opts.Margin
		if first {
			start = 0
		}
		if last {
			end = 0
		}
		if n := endA - a - start - end; n >= opts.MinSize {
			folds = append(folds, Fold{A: a + start, B: b + start, Lines: n})
		}
	}
	for i, h := range hunks {
		consider(h.FromA, i == 0, false)
		a, b = h.ToA, h.ToB
	}
	consider(linesA, len(hunks) == 0, true)
	return folds
}

// Mode is how a diff is laid out.
type Mode uint8

const (
	// SideBySide shows the old text left and the new text right, padded so
	// that unchanged lines sit level (the web UI's only layout).
	SideBySide Mode = iota
	// Unified shows one column: each hunk's old lines, then its new lines.
	Unified
)

// Side is one of the two texts.
type Side uint8

const (
	// SideA is the old text (the base, left).
	SideA Side = iota
	// SideB is the new text (right).
	SideB
)

// RowKind classifies a displayed row.
type RowKind uint8

const (
	// RowContext is an unchanged line, shown on both sides.
	RowContext RowKind = iota
	// RowChanged belongs to a hunk: a deleted line (A ≥ 0), an inserted
	// line (B ≥ 0), or in side-by-side mode both; -1 is a spacer.
	RowChanged
	// RowFold stands for a folded unchanged stretch (Fold).
	RowFold
)

// Row is one displayed row. A and B are 0-based line numbers, -1 where the
// side shows nothing (a spacer, or the other half of a unified change).
type Row struct {
	Kind RowKind
	A, B int
	// Hunk is the hunk index of a RowChanged row, else -1.
	Hunk int
	// Fold is the fold index of a RowFold row, else -1.
	Fold int
}

// ByteRange is a changed stretch of one line, in bytes [From, To).
type ByteRange struct {
	From, To int
}

// Model is a diff of two texts, ready to be laid out: the lines of each
// side, the hunks (from textdiff.Compare, which the backend's
// DiffAPI.Compare also returns), the folds and which are expanded, and the
// changed words of each line. It is pure: no drawing, no I/O.
type Model struct {
	A, B  []string
	Hunks []textdiff.Hunk
	Folds []Fold

	expanded []bool
	inline   [2]map[int][]ByteRange
	rows     [2][]Row
	starts   [2][]int
	valid    [2]bool
}

// NewModel builds a model from two texts (line breaks already "\n") and
// their hunks.
func NewModel(a, b string, hunks []textdiff.Hunk, opts CollapseOptions) *Model {
	m := &Model{A: textdiff.SplitLines(a), B: textdiff.SplitLines(b), Hunks: hunks}
	m.Folds = FoldsFor(hunks, len(m.A), opts)
	m.expanded = make([]bool, len(m.Folds))
	m.inline = [2]map[int][]ByteRange{{}, {}}
	for _, h := range hunks {
		for _, r := range h.Inline {
			m.addInline(SideA, m.A[h.FromA:h.ToA], h.FromA, r.FromA, r.ToA)
			m.addInline(SideB, m.B[h.FromB:h.ToB], h.FromB, r.FromB, r.ToB)
		}
	}
	return m
}

// Compare diffs two texts with textdiff.Compare (the function behind the
// backend's DiffAPI.Compare) and returns their model. Line breaks are
// normalized first, as the web view does.
func Compare(a, b string, opts CollapseOptions) *Model {
	a, b = Normalize(a), Normalize(b)
	return NewModel(a, b, textdiff.Compare(a, b), opts)
}

// Normalize turns "\r\n" and lone "\r" into "\n" (DiffView.tsx normalize).
func Normalize(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// addInline records a changed range given in UTF-16 code units from the
// start of a hunk's lines joined with "\n" (textdiff.Range) as byte ranges
// of the lines it covers.
func (m *Model) addInline(side Side, lines []string, first, from, to int) {
	if to <= from || len(lines) == 0 {
		return
	}
	l0, c0 := utf16Pos(lines, from)
	l1, c1 := utf16Pos(lines, to)
	for l := l0; l <= l1; l++ {
		s, e := 0, len(lines[l])
		if l == l0 {
			s = c0
		}
		if l == l1 {
			e = c1
		}
		if e > s {
			m.inline[side][first+l] = append(m.inline[side][first+l], ByteRange{s, e})
		}
	}
}

// utf16Pos converts an offset in UTF-16 code units into lines joined with
// "\n" to a line index and a byte offset in that line. Offsets past the end
// give the end.
func utf16Pos(lines []string, off int) (line, col int) {
	for i, l := range lines {
		col = 0
		for off > 0 && col < len(l) {
			r, n := utf8.DecodeRuneInString(l[col:])
			u := utf16.RuneLen(r)
			if u < 0 {
				u = 1
			}
			if off < u {
				break
			}
			off -= u
			col += n
		}
		if off == 0 || i == len(lines)-1 {
			return i, col
		}
		off-- // the "\n"
	}
	return 0, 0
}

// Inline returns the changed words of a line of side, as byte ranges.
func (m *Model) Inline(side Side, line int) []ByteRange { return m.inline[side][line] }

// Expanded reports whether fold i is shown in full.
func (m *Model) Expanded(i int) bool { return i >= 0 && i < len(m.expanded) && m.expanded[i] }

// Expand shows fold i in full (on both sides at once, so they stay level).
func (m *Model) Expand(i int) {
	if i >= 0 && i < len(m.expanded) && !m.expanded[i] {
		m.expanded[i] = true
		m.valid = [2]bool{}
	}
}

// ExpandAll shows every fold in full.
func (m *Model) ExpandAll() {
	for i := range m.expanded {
		m.Expand(i)
	}
}

// Rows returns the displayed rows in mode. The slice is the model's own and
// stays valid until a fold is expanded.
func (m *Model) Rows(mode Mode) []Row {
	if !m.valid[mode] {
		m.rows[mode], m.starts[mode] = m.build(mode)
		m.valid[mode] = true
	}
	return m.rows[mode]
}

// HunkStarts returns each hunk's first row in mode.
func (m *Model) HunkStarts(mode Mode) []int {
	m.Rows(mode)
	return m.starts[mode]
}

func (m *Model) build(mode Mode) ([]Row, []int) {
	foldAt := make(map[int]int, len(m.Folds))
	for i, f := range m.Folds {
		if !m.expanded[i] {
			foldAt[f.A] = i
		}
	}
	rows := make([]Row, 0, max(len(m.A), len(m.B))+len(m.Hunks))
	starts := make([]int, len(m.Hunks))
	a, b := 0, 0
	context := func(endA int) {
		for a < endA {
			if fi, ok := foldAt[a]; ok {
				rows = append(rows, Row{Kind: RowFold, A: a, B: b, Hunk: -1, Fold: fi})
				n := m.Folds[fi].Lines
				a, b = a+n, b+n
				continue
			}
			rows = append(rows, Row{Kind: RowContext, A: a, B: b, Hunk: -1, Fold: -1})
			a, b = a+1, b+1
		}
	}
	for hi, h := range m.Hunks {
		context(h.FromA)
		a, b = h.FromA, h.FromB
		starts[hi] = len(rows)
		na, nb := h.ToA-h.FromA, h.ToB-h.FromB
		if mode == SideBySide {
			for k := range max(na, nb) {
				r := Row{Kind: RowChanged, A: -1, B: -1, Hunk: hi, Fold: -1}
				if k < na {
					r.A = h.FromA + k
				}
				if k < nb {
					r.B = h.FromB + k
				}
				rows = append(rows, r)
			}
		} else {
			for l := h.FromA; l < h.ToA; l++ {
				rows = append(rows, Row{Kind: RowChanged, A: l, B: -1, Hunk: hi, Fold: -1})
			}
			for l := h.FromB; l < h.ToB; l++ {
				rows = append(rows, Row{Kind: RowChanged, A: -1, B: l, Hunk: hi, Fold: -1})
			}
		}
		a, b = h.ToA, h.ToB
	}
	context(len(m.A))
	return rows, starts
}

// RowOfLine returns the row showing line of side in mode (the fold row
// when it is folded away, the nearest row before it for a line of the
// other half of a unified change), or 0.
func (m *Model) RowOfLine(mode Mode, side Side, line int) int {
	best := 0
	for i, r := range m.Rows(mode) {
		l := r.A
		if side == SideB {
			l = r.B
		}
		if r.Kind == RowFold {
			f := m.Folds[r.Fold]
			first := f.A
			if side == SideB {
				first = f.B
			}
			if line >= first && line < first+f.Lines {
				return i
			}
			continue
		}
		if l < 0 {
			continue
		}
		if l == line {
			return i
		}
		if l > line {
			return best
		}
		best = i
	}
	return best
}

// NextHunk returns the hunk to go to from row in direction dir (1 next, -1
// previous), wrapping around, given each hunk's first row (HunkStarts); -1
// when there are none. Same rule as the merge editor's nextConflict
// (frontend/src/lib/mergeConflicts.ts): the next one starts after row, the
// previous one before it.
func NextHunk(starts []int, row, dir int) int {
	if len(starts) == 0 {
		return -1
	}
	if dir >= 0 {
		for i, s := range starts {
			if s > row {
				return i
			}
		}
		return 0
	}
	for i := len(starts) - 1; i >= 0; i-- {
		if starts[i] < row {
			return i
		}
	}
	return len(starts) - 1
}

// HunkAt returns the hunk shown at row, or -1.
func HunkAt(rows []Row, row int) int {
	if row < 0 || row >= len(rows) {
		return -1
	}
	return rows[row].Hunk
}

// Stat counts the added and deleted lines (textdiff.Count).
func (m *Model) Stat() textdiff.Stat { return textdiff.Count(m.Hunks) }
