package ext

import (
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"flint/spikes/gio/platform/fixtures"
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

func TestSortCyclesAndPutsEmptyLast(t *testing.T) {
	v := View{Columns: []Column{{ID: "p", Type: "number"}}, Rows: []Row{
		{ID: "a", Cells: map[string]any{"p": 3.0}}, {ID: "b", Cells: map[string]any{}}, {ID: "c", Cells: map[string]any{"p": 1.0}}}}
	m := &tableModel{v: v, cols: v.Columns, sortCol: 0}
	ids := func() string {
		var s []string
		for _, i := range m.order {
			s = append(s, v.Rows[i].ID)
		}
		return strings.Join(s, "")
	}
	m.resort()
	if got := ids(); got != "cab" {
		t.Errorf("ascending = %v", got)
	}
	m.desc = true
	m.resort()
	if got := ids(); got != "acb" {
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

func TestFormValidation(t *testing.T) {
	b, _ := fixtures.FS.ReadFile("form.json")
	v, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	f := NewForm(v, Host{})
	byID := map[string]*fieldState{}
	for _, s := range f.fields {
		byID[s.f.ID] = s
	}
	if _, ok := f.validate(); ok || byID["comment"].err != "Required" {
		t.Fatalf("empty required comment must fail: %q", byID["comment"].err)
	}
	byID["comment"].ed.SetText("hello")
	byID["points"].ed.SetText("22")
	byID["host"].ed.SetText("bad_host!")
	byID["labels"].ed.SetText("ok\nBad")
	vals, ok := f.validate()
	if ok {
		t.Fatalf("must fail, values %v", vals)
	}
	for _, id := range []string{"points", "host", "labels"} {
		if byID[id].err == "" {
			t.Errorf("%s: want an error", id)
		}
	}
	byID["points"].ed.SetText("5")
	byID["host"].ed.SetText("example.org")
	byID["labels"].ed.SetText("ok\n\ngood-one")
	vals, ok = f.validate()
	if !ok {
		t.Fatalf("must pass: %v %v", vals, byID["labels"].err)
	}
	if vals["points"] != int64(5) || vals["notify"] != true || vals["priority"] != "normal" {
		t.Errorf("values = %#v", vals)
	}
	if l, _ := vals["labels"].([]string); len(l) != 2 {
		t.Errorf("labels = %#v", vals["labels"])
	}
	if _, has := vals["token"]; !has {
		t.Log("empty optional secret is sent as empty string:", vals["token"])
	}
	if tok := byID["token"]; tok.ed.Mask == 0 {
		t.Error("secret field must be masked")
	}
	if c := byID["comment"]; c.ed.MaxLen != 4000 {
		t.Errorf("maxLength must be enforced while typing: %d", c.ed.MaxLen)
	}
}

func testTheme() *Theme {
	base := material.NewTheme()
	base.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	return NewTheme(base, Dark)
}

func testCtx(ops *op.Ops) layout.Context {
	return layout.Context{
		Ops:         ops,
		Now:         time.Now(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Source:      input.Source{},
		Constraints: layout.Exact(image.Pt(900, 600)),
	}
}

// Every fixture lays out without panicking in a window-less context (no GPU needed).
func TestLayoutAllFixtures(t *testing.T) {
	th := testTheme()
	for _, name := range []string{"tree-stats", "tree-docker", "list", "message", "table", "form", "chart-line", "chart-bar", "chart-area"} {
		b, _ := fixtures.FS.ReadFile(name + ".json")
		h := Host{Command: func(Command) {}, Action: func(string, string) {}}
		var w Widget
		if strings.HasPrefix(name, "tree") {
			var by map[string]View
			if err := json.Unmarshal(b, &by); err != nil {
				t.Fatal(err)
			}
			w = NewTree(by[""], h)
		} else {
			v, err := Decode(b)
			if err != nil {
				t.Fatal(err)
			}
			switch v.Kind {
			case "list":
				w = NewList(v, h)
			case "table":
				w = NewTable(v, h)
			case "form":
				w = NewForm(v, h)
			case "chart":
				w = NewChart(v, h)
			default:
				w = NewMessage(v, h)
			}
		}
		var ops op.Ops
		d := w.Layout(testCtx(&ops), th)
		if d.Size.X == 0 || d.Size.Y == 0 {
			t.Errorf("%s: empty layout %v", name, d.Size)
		}
	}
}

func TestTreeResolvesLazily(t *testing.T) {
	calls := make(chan string, 4)
	h := Host{Resolve: func(p string) View {
		calls <- p
		return View{Items: []Item{{ID: p + "/child", Label: "child"}}}
	}, Invalidate: func() {}}
	tr := NewTree(View{Items: []Item{{ID: "root", Label: "r", HasChildren: true}}}, h)
	tr.toggle("root")
	select {
	case p := <-calls:
		if p != "root" {
			t.Errorf("resolved %q", p)
		}
	case <-time.After(time.Second):
		t.Fatal("view/resolve not called")
	}
	time.Sleep(50 * time.Millisecond)
	tr.mu.Lock()
	rows := tr.flatten("", 0, nil)
	tr.mu.Unlock()
	if len(rows) != 2 || rows[1].depth != 1 {
		t.Errorf("rows = %+v", rows)
	}
	tr.toggle("root")
	tr.toggle("root") // re-open: cached, no second resolve
	select {
	case p := <-calls:
		t.Errorf("unexpected second resolve %q", p)
	case <-time.After(100 * time.Millisecond):
	}
}
