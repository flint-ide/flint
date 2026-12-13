package ext

import (
	"testing"
)

func TestNaturalLess(t *testing.T) {
	cases := []struct {
		a, b string
		less bool
	}{{"ABC-2", "ABC-10", true}, {"ABC-10", "ABC-2", false}, {"abc", "ABD", true}, {"a", "a", false}}
	for _, c := range cases {
		if got := naturalLess(c.a, c.b); got != c.less {
			t.Errorf("naturalLess(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestCheckFieldRules(t *testing.T) {
	min, max := 0.0, 21.0
	tests := []struct {
		f    Field
		v    any
		fail bool
	}{
		{Field{Type: "string", Required: true}, "  ", true},
		{Field{Type: "string", Required: true}, "x", false},
		{Field{Type: "string", Format: "hostname"}, "bad_host!", true},
		{Field{Type: "string", Format: "hostname"}, "example.org", false},
		{Field{Type: "string", Format: "hostname"}, "", false}, // empty is allowed
		{Field{Type: "string", Format: "uri"}, "ftp://x", true},
		{Field{Type: "string", Pattern: "[a-z]+"}, "abC", true},
		{Field{Type: "string", MaxLength: 3}, "abcd", true},
		{Field{Type: "string", Enum: []string{"low", "high"}}, "mid", true},
		{Field{Type: "integer", Minimum: &min, Maximum: &max}, 22.0, true},
		{Field{Type: "integer", Minimum: &min, Maximum: &max}, 2.5, true},
		{Field{Type: "integer", Minimum: &min, Maximum: &max}, nil, true},
		{Field{Type: "array", Pattern: "[a-z-]+"}, []string{"ok", "Bad"}, true},
	}
	for i, c := range tests {
		if got := check(c.f, c.v) != ""; got != c.fail {
			t.Errorf("case %d: check(%+v, %v) fail=%v, want %v", i, c.f, c.v, got, c.fail)
		}
	}
}

func TestSortCyclesAndPutsEmptyLast(t *testing.T) {
	v := View{Columns: []Column{{ID: "p", Type: "number"}}, Rows: []Row{
		{ID: "a", Cells: map[string]any{"p": 3.0}}, {ID: "b", Cells: map[string]any{}}, {ID: "c", Cells: map[string]any{"p": 1.0}}}}
	m := &tableModel{v: v, cols: v.Columns, sortCol: 0}
	m.resort()
	if got := []string{v.Rows[m.order[0]].ID, v.Rows[m.order[1]].ID, v.Rows[m.order[2]].ID}; got[0] != "c" || got[1] != "a" || got[2] != "b" {
		t.Errorf("ascending = %v", got)
	}
	m.desc = true
	m.resort()
	if got := []string{v.Rows[m.order[0]].ID, v.Rows[m.order[1]].ID, v.Rows[m.order[2]].ID}; got[0] != "a" || got[1] != "c" || got[2] != "b" {
		t.Errorf("descending = %v (empty cells stay last)", got)
	}
}

func TestChartPrepare(t *testing.T) {
	v := View{Type: "line", X: Axis{Type: "date"}, Series: []Series{{ID: "s", Points: [][]any{
		{"2026-10-08", 11.0}, {"2026-10-01", 14.0}, {"nonsense", 1.0}, {"2026-10-15", "x"}}}}}
	d := prepare(v)
	if len(d.series[0]) != 2 || d.series[0][0].y != 14 {
		t.Errorf("points = %+v: want the two valid ones in x order", d.series[0])
	}
	if got := d.xlabel(d.xs[0]); got != "2026-10-01" {
		t.Errorf("label = %q", got)
	}
}

func TestNiceTicks(t *testing.T) {
	got := niceTicks(0, 14, 5)
	if len(got) < 3 || got[0] != 0 || got[1] != 5 {
		t.Errorf("ticks = %v", got)
	}
}
