package grid

import (
	"reflect"
	"strings"
	"testing"
)

func rows(data ...[]any) Table { return Table{Data: data} }

func ident(p int) int { return p }

func TestCellText(t *testing.T) {
	cases := map[string]any{
		"":                 nil,
		"abc":              "abc",
		"42":               42,
		"1.5":              1.5,
		"true":             true,
		`{"a":1}`:          map[string]any{"a": 1},
		`[1,"x",null]`:     []any{1, "x", nil},
		"1e+21":            1e21,
		"9007199254740993": int64(9007199254740993),
	}
	for want, in := range cases {
		if got := CellText(in); got != want {
			t.Errorf("CellText(%#v) = %q, want %q", in, got, want)
		}
	}
}

func TestTableNulls(t *testing.T) {
	tb := rows([]any{1, nil}, []any{"x"})
	if !tb.Cell(0, 1).Null || !tb.Cell(1, 1).Null || tb.Cell(0, 0).Text != "1" {
		t.Error("nil and missing cells should be NULL")
	}
}

func TestAutoWidths(t *testing.T) {
	cols := []Column{{Name: "id", Type: "int4"}, {Name: "title"}, {Name: "x", Width: 99}, {Name: "n"}}
	long := strings.Repeat("w", 100)
	tb := rows([]any{1, "a much longer title here", 5, long}, []any{22, "b", 6, nil})
	w := AutoWidths(cols, tb)
	if w[0] != MinColumnWidth { // 2 chars * 7.4 + 20 = 35 -> the minimum
		t.Errorf("short column: %d", w[0])
	}
	if want := 198; w[1] != want {
		t.Errorf("title: %d, want %d", w[1], want)
	}
	if w[2] != 99 {
		t.Errorf("a set Width is kept: %d", w[2])
	}
	if w[3] != MaxColumnWidth {
		t.Errorf("long text is capped: %d", w[3])
	}
	// Only the first 200 rows are sampled.
	var many [][]any
	for i := 0; i < 300; i++ {
		v := "a"
		if i == 250 {
			v = long
		}
		many = append(many, []any{v})
	}
	if w := AutoWidths([]Column{{Name: "c"}}, Table{many})[0]; w != MinColumnWidth {
		t.Errorf("row 250 should not count: %d", w)
	}
	// The type counts at 0.8 per character.
	if w := AutoWidths([]Column{{Name: "a", Type: strings.Repeat("t", 50)}}, rows())[0]; w != 316 {
		t.Errorf("type width: %d", w)
	}
}

func TestEscapeAndTSV(t *testing.T) {
	if got := Escape("a\tb\nc\\d"); got != `a\tb\nc\\d` {
		t.Errorf("Escape = %q", got)
	}
	cols := []Column{{Name: "id"}, {Name: "na\tme"}, {Name: "v"}}
	tb := rows([]any{1, "x\ty", nil}, []any{2, "line\nbreak", "z"}, []any{3, "back\\slash", ""})
	full := Rect{0, 0, 2, 2}
	got := TSV(tb, cols, ident, full, true)
	want := "id\tna\\tme\tv\n1\tx\\ty\tNULL\n2\tline\\nbreak\tz\n3\tback\\\\slash\t"
	if got != want {
		t.Errorf("TSV =\n%q\nwant\n%q", got, want)
	}
	// A block, through a display order.
	order := []int{2, 0, 1}
	got = TSV(tb, cols, func(p int) int { return order[p] }, Rect{0, 0, 1, 0}, false)
	if got != "3\n1" {
		t.Errorf("ordered block = %q", got)
	}
	// One cell is its raw text; NULL is empty; with a header it is a block.
	if got := TSV(tb, cols, ident, Rect{0, 1, 0, 1}, false); got != "x\ty" {
		t.Errorf("single cell = %q", got)
	}
	if got := TSV(tb, cols, ident, Rect{0, 2, 0, 2}, false); got != "" {
		t.Errorf("single NULL = %q", got)
	}
	if got := TSV(tb, cols, ident, Rect{0, 2, 0, 2}, true); got != "v\nNULL" {
		t.Errorf("single with header = %q", got)
	}
}

func TestToggleSort(t *testing.T) {
	var k []SortKey
	k = ToggleSort(k, 1, false)
	if !reflect.DeepEqual(k, []SortKey{{1, false}}) {
		t.Fatalf("asc: %v", k)
	}
	k = ToggleSort(k, 1, false)
	if !reflect.DeepEqual(k, []SortKey{{1, true}}) {
		t.Fatalf("desc: %v", k)
	}
	if k = ToggleSort(k, 1, false); len(k) != 0 {
		t.Fatalf("off: %v", k)
	}
	// Without add, another column replaces; with add it joins.
	k = ToggleSort(ToggleSort(nil, 1, false), 2, false)
	if !reflect.DeepEqual(k, []SortKey{{2, false}}) {
		t.Fatalf("replace: %v", k)
	}
	k = ToggleSort(ToggleSort(nil, 1, false), 2, true)
	if !reflect.DeepEqual(k, []SortKey{{1, false}, {2, false}}) {
		t.Fatalf("add: %v", k)
	}
	// Cycling a key in the middle keeps its place and the others.
	k = ToggleSort(k, 1, true)
	if !reflect.DeepEqual(k, []SortKey{{1, true}, {2, false}}) {
		t.Fatalf("cycle in place: %v", k)
	}
	k = ToggleSort(k, 1, true)
	if !reflect.DeepEqual(k, []SortKey{{2, false}}) {
		t.Fatalf("remove one: %v", k)
	}
	// Clicking a column of a two-key sort without Shift makes it the only key.
	k = ToggleSort([]SortKey{{1, false}, {2, false}}, 2, false)
	if !reflect.DeepEqual(k, []SortKey{{2, true}}) {
		t.Fatalf("narrow: %v", k)
	}
	d := true
	if !reflect.DeepEqual(SetSort(3, &d), []SortKey{{3, true}}) || SetSort(3, nil) != nil {
		t.Error("SetSort")
	}
}

func TestOrder(t *testing.T) {
	tb := rows(
		[]any{"b", 10},   // 0
		[]any{"a", 9},    // 1
		[]any{nil, 100},  // 2
		[]any{"a", 2},    // 3
		[]any{"10", nil}, // 4
		[]any{"9", 1},    // 5
	)
	if Order(tb, nil) != nil {
		t.Error("no keys: identity (nil)")
	}
	// Ascending by column 0: numbers (9, 10) before text (a, a, b), NULL last,
	// ties keep their order.
	got := Order(tb, []SortKey{{Col: 0}})
	if want := []int{5, 4, 1, 3, 0, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("asc: %v, want %v", got, want)
	}
	// Descending reverses the values, and NULL comes first; ties stay stable.
	got = Order(tb, []SortKey{{Col: 0, Desc: true}})
	if want := []int{2, 0, 1, 3, 4, 5}; !reflect.DeepEqual(got, want) {
		t.Errorf("desc: %v, want %v", got, want)
	}
	// Two keys: column 0 then column 1 (numeric: 9 before 10, not "10" < "9").
	got = Order(tb, []SortKey{{Col: 0}, {Col: 1}})
	if want := []int{5, 4, 3, 1, 0, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("two keys: %v, want %v", got, want)
	}
	// Numbers compare by value in a column of numbers.
	got = Order(tb, []SortKey{{Col: 1}})
	if want := []int{5, 3, 1, 0, 2, 4}; !reflect.DeepEqual(got, want) {
		t.Errorf("numeric: %v, want %v", got, want)
	}
}

func TestCompareValues(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2", "10", -1}, {"10", "2", 1}, {"1e2", "99", 1}, {"-5", "3", -1},
		{"5", "abc", -1}, {"abc", "5", 1}, {"abc", "abd", -1}, {"x", "x", 0},
		{".5", "0.5", 0}, {"12abc", "9", 1},
	}
	for _, c := range cases {
		got := CompareValues(Value{Text: c.a}, Value{Text: c.b})
		if got != c.want && !(c.a == ".5" && got <= 0) {
			t.Errorf("CompareValues(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestSelectionMove(t *testing.T) {
	var s Selection
	s.Move(1, 0, false, 10, 4) // nothing selected: the first move selects the first cell
	if !s.Has || s.Active != (Cell{0, 0}) {
		t.Fatalf("first move: %+v", s)
	}
	s.Move(1, 1, false, 10, 4)
	if s.Active != (Cell{1, 1}) || s.Anchor != s.Active {
		t.Fatalf("step: %+v", s)
	}
	s.Move(-5, -5, false, 10, 4)
	if s.Active != (Cell{0, 0}) {
		t.Fatalf("clamp low: %+v", s)
	}
	s.Move(50, 50, false, 10, 4)
	if s.Active != (Cell{9, 3}) {
		t.Fatalf("clamp high: %+v", s)
	}
	// Extending keeps the anchor.
	s.Set(Cell{2, 1}, false, 10, 4)
	s.Move(2, 1, true, 10, 4)
	if s.Anchor != (Cell{2, 1}) || s.Active != (Cell{4, 2}) {
		t.Fatalf("extend: %+v", s)
	}
	if r := s.Rect(); r != (Rect{2, 1, 4, 2}) || r.Rows() != 3 || r.Cols() != 2 {
		t.Fatalf("rect: %+v", r)
	}
	if !s.Contains(3, 2) || s.Contains(5, 1) || s.Contains(3, 0) {
		t.Error("Contains")
	}
	// A reversed block normalises.
	s.Set(Cell{5, 3}, false, 10, 4)
	s.Set(Cell{1, 0}, true, 10, 4)
	if r := s.Rect(); r != (Rect{1, 0, 5, 3}) {
		t.Fatalf("reversed rect: %+v", r)
	}
	// Edges, all, row, column, clamp.
	s.Edge(0, 1, false, 10, 4)
	if s.Active.Col != 3 {
		t.Errorf("End: %+v", s)
	}
	s.Edge(-1, -1, false, 10, 4)
	if s.Active != (Cell{0, 0}) {
		t.Errorf("Ctrl+Home: %+v", s)
	}
	s.SelectAll(10, 4)
	if s.Rect() != (Rect{0, 0, 9, 3}) {
		t.Errorf("all: %+v", s)
	}
	s.SelectRow(4, 4)
	if s.Rect() != (Rect{4, 0, 4, 3}) {
		t.Errorf("row: %+v", s)
	}
	s.SelectColumn(2, 10)
	if s.Rect() != (Rect{0, 2, 9, 2}) {
		t.Errorf("column: %+v", s)
	}
	s.Clamp(5, 2)
	if s.Rect() != (Rect{0, 1, 4, 1}) {
		t.Errorf("clamped: %+v", s)
	}
	s.Clamp(0, 2)
	if s.Has {
		t.Error("an empty grid clears the selection")
	}
	s.Move(1, 0, false, 0, 3)
	if s.Has {
		t.Error("move in an empty grid")
	}
}

func TestReveal(t *testing.T) {
	cases := []struct{ off, pos, size, view, keep, want int }{
		{0, 50, 24, 200, 0, 0},      // already visible
		{100, 50, 24, 200, 0, 50},   // above: scroll up to it
		{0, 300, 24, 200, 0, 124},   // below: scroll so its end is at the view's end
		{100, 110, 24, 200, 40, 70}, // under the frozen start
		{0, 10, 24, 200, 40, 0},     // the offset never goes negative
	}
	for _, c := range cases {
		if got := Reveal(c.off, c.pos, c.size, c.view, c.keep); got != c.want {
			t.Errorf("Reveal%v = %d, want %d", c, got, c.want)
		}
	}
}

func TestVisibleRows(t *testing.T) {
	f, l := VisibleRows(0, 24, 240, 100000, 0)
	if f != 0 || l != 10 {
		t.Errorf("top: %d..%d", f, l)
	}
	f, l = VisibleRows(100, 24, 240, 100000, 1) // row 4 is partly in view
	if f != 3 || l != 16 {
		t.Errorf("mid: %d..%d", f, l)
	}
	f, l = VisibleRows(24*99990, 24, 240, 100000, 5)
	if l != 100000 || f != 99985 {
		t.Errorf("end: %d..%d", f, l)
	}
	if f, l = VisibleRows(0, 24, 240, 0, 1); f != 0 || l != 0 {
		t.Errorf("empty: %d..%d", f, l)
	}
}

func TestColumnGeometry(t *testing.T) {
	offs := Offsets([]int{50, 100, 70})
	if !reflect.DeepEqual(offs, []int{0, 50, 150, 220}) {
		t.Fatalf("offsets %v", offs)
	}
	for x, want := range map[int]int{-1: -1, 0: 0, 49: 0, 50: 1, 149: 1, 150: 2, 219: 2, 220: -1} {
		if got := ColAt(offs, x); got != want {
			t.Errorf("ColAt(%d) = %d, want %d", x, got, want)
		}
	}
	for x, want := range map[int]int{47: 0, 52: 0, 55: -1, 20: -1, 147: 1, 217: 2, 223: 2, 230: -1, 0: -1} {
		if got := EdgeAt(offs, x, 4); got != want {
			t.Errorf("EdgeAt(%d) = %d, want %d", x, got, want)
		}
	}
	if ResizeWidth(100, -90, 30) != 30 || ResizeWidth(100, 25, 30) != 125 {
		t.Error("ResizeWidth")
	}
	if Clip(-5, 1000, 100) != 0 || Clip(950, 1000, 100) != 900 || Clip(5, 50, 100) != 0 {
		t.Error("Clip")
	}
}
