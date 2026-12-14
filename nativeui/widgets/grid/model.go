// Package grid is a virtualized data grid for database results and other big
// tables: a frozen header and row-number gutter, column resize, sorting,
// cell and range selection with copy as TSV, keyboard navigation and a hook
// for editing cells. 100,000 rows scroll smoothly because only the rows in
// view are laid out.
//
// It is the Gio counterpart of the web results grid (frontend/src/features/
// database/results/ResultsGrid.tsx and GridHeader.tsx, lib/gridView.ts,
// lib/format.ts): same 24 dp rows, the 56 dp row-number column, the NULL and
// DEFAULT looks, the sort cycle (asc, desc, off; Shift adds a key), the value
// ordering (numbers before text, NULLs last), the column widths estimated from
// a sample of rows and the TSV escaping. What the web grid doesn't have and
// this one does: resizing columns, selecting a range of cells.
//
// The logic is in plain types (Selection, SortKeys, Order, TSV, the scroll
// maths) with their own tests; Grid only draws them and feeds them input.
package grid

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Column describes one column of the data.
type Column struct {
	Name string
	// Type is shown dimmed after the name ("int4", "text").
	Type string
	// Width is the starting width in dp; zero estimates it from the content
	// (AutoWidths).
	Width int
	// ReadOnly draws the name muted (a result column that can't be edited).
	ReadOnly bool
	// PrimaryKey marks the name with "PK".
	PrimaryKey bool
	// Right aligns the cells' text (numbers).
	Right bool
}

// Value is what a cell shows.
type Value struct {
	// Text is the cell's text; for a NULL it is empty.
	Text string
	// Null draws the italic faint "NULL"; Default the italic faint "DEFAULT"
	// (a new row's cell left to the column default).
	Null, Default bool
}

// Source is the data. Rows and Cell are called for the rows in view and, for a
// sort or a copy, for all of them, so Cell should be cheap.
type Source interface {
	Rows() int
	Cell(row, col int) Value
}

// Table is a Source over rows of Go values: nil is NULL, strings and numbers
// show as they are, maps and slices as JSON (cellText in lib/format.ts).
type Table struct {
	Data [][]any
}

// Rows is the number of rows.
func (t Table) Rows() int { return len(t.Data) }

// Cell is the value at row, col; a short row has NULLs past its end.
func (t Table) Cell(row, col int) Value {
	r := t.Data[row]
	if col >= len(r) || r[col] == nil {
		return Value{Null: true}
	}
	return Value{Text: CellText(r[col])}
}

// CellText renders a value as single-line text, as cellText in lib/format.ts:
// nil is empty, objects are JSON, anything else is its default formatting.
func CellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(x)
	case float32, float64:
		return fmt.Sprint(x)
	case map[string]any, []any:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(b)
	}
	return fmt.Sprint(v)
}

// Constants of lib/format.ts's columnWidths, in dp.
const (
	MinColumnWidth = 60
	MaxColumnWidth = 420
	charPx         = 7.4
	sampleRows     = 200
)

// AutoWidths estimates the width of each column in dp from its name and type
// and the first 200 rows, like columnWidths in lib/format.ts: the longest text
// times 7.4 plus 20, between 60 and 420. Columns with a Width keep it.
func AutoWidths(cols []Column, src Source) []int {
	n := 0
	if src != nil {
		n = min(src.Rows(), sampleRows)
	}
	out := make([]int, len(cols))
	for ci, c := range cols {
		if c.Width > 0 {
			out[ci] = c.Width
			continue
		}
		chars := max(float64(runeLen(c.Name)), float64(runeLen(c.Type))*0.8)
		for r := 0; r < n; r++ {
			v := src.Cell(r, ci)
			l := runeLen(v.Text)
			if v.Null {
				l = 4
			} else if v.Default {
				l = 7
			}
			chars = max(chars, float64(l))
		}
		w := int(chars*charPx + 20 + 0.5)
		out[ci] = min(MaxColumnWidth, max(MinColumnWidth, w))
	}
	return out
}

func runeLen(s string) int { return len([]rune(s)) }

// Escape escapes a value for TSV as toTSV does: backslash, tab and newline
// become \\, \t and \n.
func Escape(s string) string {
	if !strings.ContainsAny(s, "\\\t\n") {
		return s
	}
	return strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`).Replace(s)
}

func tsvValue(v Value) string {
	if v.Null {
		return "NULL"
	}
	return Escape(v.Text)
}

// Rect is a block of cells: rows and columns, both ends included. Rows are
// display positions.
type Rect struct{ R0, C0, R1, C1 int }

// Rows and Cols count the rows and columns of r.
func (r Rect) Rows() int { return r.R1 - r.R0 + 1 }

// Cols counts the columns of r.
func (r Rect) Cols() int { return r.C1 - r.C0 + 1 }

// Contains reports whether the cell is inside r.
func (r Rect) Contains(row, col int) bool {
	return row >= r.R0 && row <= r.R1 && col >= r.C0 && col <= r.C1
}

// TSV renders the cells of r as tab-separated text, rows by newlines. row maps
// a display position to the source's row. NULL is written as NULL; tabs,
// newlines and backslashes inside values are escaped (toTSV in lib/format.ts).
// With header the first line holds the column names. A block of one cell is
// its text alone, unescaped and empty for a NULL (what Ctrl+C copies in the web
// grid).
func TSV(src Source, cols []Column, row func(pos int) int, r Rect, header bool) string {
	if r.Rows() == 1 && r.Cols() == 1 && !header {
		return src.Cell(row(r.R0), r.C0).Text
	}
	var b strings.Builder
	if header {
		for c := r.C0; c <= r.C1; c++ {
			if c > r.C0 {
				b.WriteByte('\t')
			}
			b.WriteString(Escape(cols[c].Name))
		}
		b.WriteByte('\n')
	}
	for p := r.R0; p <= r.R1; p++ {
		if p > r.R0 {
			b.WriteByte('\n')
		}
		sr := row(p)
		for c := r.C0; c <= r.C1; c++ {
			if c > r.C0 {
				b.WriteByte('\t')
			}
			b.WriteString(tsvValue(src.Cell(sr, c)))
		}
	}
	return b.String()
}
