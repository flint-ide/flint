package extviews

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNaturalCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"ABC-2", "ABC-10", -1}, {"ABC-10", "ABC-2", 1}, {"abc", "ABD", -1}, {"a", "a", 0}, {"A", "a", 0},
		{"file007", "file7", 0}, {"v1.9", "v1.10", -1}, {"a", "ab", -1}, {"", "a", -1},
		{"99999999999999999999999", "100000000000000000000000", -1}, // longer than uint64
	}
	for _, c := range cases {
		if got := naturalCompare(c.a, c.b); got != c.want {
			t.Errorf("naturalCompare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func ids(rows []Row, order []int) string {
	var s []string
	for _, i := range order {
		s = append(s, rows[i].ID)
	}
	return strings.Join(s, ",")
}

// Ported from the spike's TestSortCyclesAndPutsEmptyLast: empty cells are
// last in both directions (protocol.md, "Table views").
func TestSortRowsEmptyLastBothWays(t *testing.T) {
	cols := []Column{{ID: "p", Type: "number"}}
	rows := []Row{{ID: "a", Cells: []any{3.0}}, {ID: "b", Cells: []any{nil}}, {ID: "c", Cells: []any{1.0}}, {ID: "d", Cells: []any{"x"}}}
	if got := ids(rows, sortRows(cols, rows, &TableSort{Column: "p"})); got != "c,a,b,d" {
		t.Errorf("ascending = %s", got)
	}
	// "d" holds a string in a number column: sortKey makes it empty, like nil.
	if got := ids(rows, sortRows(cols, rows, &TableSort{Column: "p", Descending: true})); got != "a,c,b,d" {
		t.Errorf("descending = %s", got)
	}
}

func TestSortRowsByType(t *testing.T) {
	cols := []Column{{ID: "k", Type: "text"}, {ID: "d", Type: "date"}}
	rows := []Row{
		{ID: "1", Cells: []any{"ABC-10", "2026-11-01T09:30:00Z"}},
		{ID: "2", Cells: []any{"abc-2", "2026-11-01"}},
		{ID: "3", Cells: []any{"ABC-1", "2026-10-31T23:59:59"}},
		{ID: "4", Cells: []any{"", nil}},
	}
	if got := ids(rows, sortRows(cols, rows, &TableSort{Column: "k"})); got != "3,2,1,4" {
		t.Errorf("text, natural and without case = %s", got)
	}
	if got := ids(rows, sortRows(cols, rows, &TableSort{Column: "d"})); got != "3,2,1,4" {
		t.Errorf("dates by time (a zone-less time is UTC) = %s", got)
	}
	if got := ids(rows, sortRows(cols, rows, &TableSort{Column: "d", Descending: true})); got != "1,2,3,4" {
		t.Errorf("dates descending = %s", got)
	}
	if got := ids(rows, sortRows(cols, rows, nil)); got != "1,2,3,4" {
		t.Errorf("no sort = %s", got)
	}
	if got := ids(rows, sortRows(cols, rows, &TableSort{Column: "nope"})); got != "1,2,3,4" {
		t.Errorf("unknown column = %s", got)
	}
}

func TestSortRowsStableTies(t *testing.T) {
	cols := []Column{{ID: "n", Type: "number"}}
	rows := []Row{{ID: "a", Cells: []any{1.0}}, {ID: "b", Cells: []any{1.0}}, {ID: "c", Cells: []any{0.0}}}
	if got := ids(rows, sortRows(cols, rows, &TableSort{Column: "n", Descending: true})); got != "a,b,c" {
		t.Errorf("ties keep the extension's order: %s", got)
	}
}

func TestToggleSortCycles(t *testing.T) {
	var s *TableSort
	s = toggleSort(s, "a")
	if s == nil || s.Column != "a" || s.Descending {
		t.Fatalf("first click: %+v", s)
	}
	s = toggleSort(s, "a")
	if s == nil || !s.Descending {
		t.Fatalf("second click: %+v", s)
	}
	if s = toggleSort(s, "a"); s != nil {
		t.Fatalf("third click goes back to the extension's order: %+v", s)
	}
	s = toggleSort(&TableSort{Column: "a", Descending: true}, "b")
	if s == nil || s.Column != "b" || s.Descending {
		t.Errorf("another column starts ascending: %+v", s)
	}
}

func TestDocTableInitialSort(t *testing.T) {
	v := mustDecode(t, docTable)
	order := sortRows(v.Table.Columns, v.Table.Rows, v.Table.Sort)
	// sort: updated, descending: the dated row first, the empty cell last.
	if got := ids(v.Table.Rows, order); got != "ABC-1,ABC-10" {
		t.Errorf("order = %s", got)
	}
}

func TestCellText(t *testing.T) {
	berlin := time.FixedZone("CET", 3600)
	num, date, text, badge := Column{Type: "number"}, Column{Type: "date"}, Column{Type: "text"}, Column{Type: "badge"}
	cases := []struct {
		col  Column
		v    any
		want string
	}{
		{num, 1234567.25, "1,234,567.25"}, {num, 3.0, "3"}, {num, -1234.5, "-1,234.5"}, {num, 0.12345678, "0.1235"},
		{num, -0.00001, "0"}, {num, 1e15, "1.000e+15"}, {num, nil, ""}, {num, "7", ""},
		{date, "2026-11-01", "2026-11-01"}, {date, "2026-11-01T09:30:00Z", "2026-11-01 10:30"}, {date, "2026-11-01T09:30:00", "2026-11-01 10:30"},
		{date, "nonsense", ""}, {date, nil, ""}, {date, 5.0, ""},
		{text, "hello", "hello"}, {text, nil, ""}, {text, 12.5, "12.5"}, {badge, "Done", "Done"},
	}
	for _, c := range cases {
		if got := cellText(c.col, c.v, berlin); got != c.want {
			t.Errorf("cellText(%s, %#v) = %q, want %q", c.col.Type, c.v, got, c.want)
		}
	}
}

func TestBadgeSeverity(t *testing.T) {
	col := Column{Type: "badge", Badges: map[string]string{"Done": "ok", "Blocked": "error", "Odd": "purple"}}
	for v, want := range map[string]string{"Done": "ok", "Blocked": "error", "Odd": "", "Other": ""} {
		if got := badgeSeverity(col, v); got != want {
			t.Errorf("badgeSeverity(%q) = %q, want %q", v, got, want)
		}
	}
	if got := badgeSeverity(Column{Type: "text", Badges: col.Badges}, "Done"); got != "" {
		t.Errorf("only a badge column has severities: %q", got)
	}
}

func TestColumnWidths(t *testing.T) {
	cols := []Column{{ID: "a", Title: "A", Type: "text"}, {ID: "b", Title: "A very long column title indeed, longer than the cap allows", Type: "text"}}
	rows := []Row{{ID: "1", Cells: []any{"a fairly long cell value here", "x"}}}
	w := columnWidths(cols, rows, 200)
	if w[0] <= minColWidth || w[0] >= maxColWidth {
		t.Errorf("width from content = %v", w[0])
	}
	if w[1] != maxColWidth {
		t.Errorf("width is capped: %v", w[1])
	}
	if w := columnWidths([]Column{{ID: "x", Title: "x"}}, nil, 200); w[0] != minColWidth {
		t.Errorf("minimum = %v", w[0])
	}
}

func TestTableTSV(t *testing.T) {
	v := mustDecode(t, docTable)
	got := tableTSV(v.Table.Columns, v.Table.Rows, []int{0, 1}, time.UTC)
	want := "Key\tPoints\tUpdated\tStatus\nABC-1\t3\t2026-11-01 09:30\tDone\nABC-10\t\t\tBlocked"
	if got != want {
		t.Errorf("tsv = %q", got)
	}
	if !slices.Equal(sortRows(v.Table.Columns, v.Table.Rows, nil), []int{0, 1}) {
		t.Error("order")
	}
}
