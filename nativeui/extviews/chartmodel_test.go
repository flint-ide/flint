package extviews

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func pt(x any, y float64) Point { return Point{X: x, Y: y} }

func f64(v float64) *float64 { return &v }

func TestNiceTicks(t *testing.T) {
	cases := []struct {
		lo, hi float64
		n      int
		want   []float64
	}{
		{0, 14, 5, []float64{0, 5, 10, 15}},
		{0, 1, 5, []float64{0, 0.2, 0.4, 0.6, 0.8, 1}},
		{0.1, 0.3, 2, []float64{0.1, 0.2, 0.3}},               // no 0.30000000000000004
		{5, 5, 5, []float64{4.4, 4.6, 4.8, 5, 5.2, 5.4, 5.6}}, // a single value gets a range of ±10%
		{0, 0, 5, []float64{-1, -0.5, 0, 0.5, 1}},
		{14, 0, 5, []float64{0, 5, 10, 15}}, // reversed
		{-3, 8, 4, []float64{-5, 0, 5, 10}},
	}
	for _, c := range cases {
		if got := niceTicks(c.lo, c.hi, c.n); !reflect.DeepEqual(got, c.want) {
			t.Errorf("niceTicks(%v, %v, %d) = %v, want %v", c.lo, c.hi, c.n, got, c.want)
		}
	}
	if got := niceTicks(math.NaN(), 1, 5); !reflect.DeepEqual(got, []float64{0, 1}) {
		t.Errorf("NaN: %v", got)
	}
}

func TestFormatTick(t *testing.T) {
	for n, want := range map[float64]string{950: "950", 1200: "1.2k", 3.4e6: "3.4M", 0.25: "0.25", -2500: "-2.5k", 1e9: "1B", 0: "0", 12345.678: "12.3k"} {
		if got := formatTick(n); got != want {
			t.Errorf("formatTick(%v) = %q, want %q", n, got, want)
		}
	}
}

func TestYTickValues(t *testing.T) {
	line := Chart{Type: "line", Series: []Series{{Points: []Point{pt("a", 14), pt("b", 11)}}}}
	if got := yTickValues(line, 5); got[0] != 11 || got[len(got)-1] != 14 {
		t.Errorf("a line's axis covers the values, not zero: %v", got)
	}
	bar := line
	bar.Type = "bar"
	if got := yTickValues(bar, 5); got[0] != 0 {
		t.Errorf("bars start at zero: %v", got)
	}
	// "min and max fix an end of the axis" (protocol.md, "Chart views").
	fixed := line
	fixed.Y = ChartYAxis{Min: f64(0), Max: f64(13)}
	got := yTickValues(fixed, 5)
	if got[0] != 0 || got[len(got)-1] != 13 {
		t.Errorf("bounds are the ends: %v", got)
	}
	empty := Chart{Type: "bar"}
	if got := yTickValues(empty, 5); len(got) < 2 {
		t.Errorf("no data: %v", got)
	}
}

func docChartModel(t *testing.T) Chart {
	t.Helper()
	return *mustDecode(t, docChart).Chart
}

func TestChartGeometryLine(t *testing.T) {
	c := docChartModel(t)
	g := chartGeometry(c, 400, 200, time.UTC)
	if g.Empty || len(g.Series) != 2 {
		t.Fatalf("geometry = %+v", g)
	}
	if g.Left <= 12 || g.Right != 390 || g.Bottom != 178 {
		t.Errorf("plot = %v %v %v %v", g.Left, g.Top, g.Right, g.Bottom)
	}
	open := g.Series[0].Line
	if len(open) != 2 {
		t.Fatalf("open line = %v", open)
	}
	// Two dates: the first at the left edge, the last at the right edge, in x order.
	if open[0].X != g.Left || open[1].X != g.Right {
		t.Errorf("x = %v %v, plot %v..%v", open[0].X, open[1].X, g.Left, g.Right)
	}
	// 14 is higher than 11, so smaller y in pixels; y.min 0 puts 0 at the bottom.
	if !(open[0].Y < open[1].Y) {
		t.Errorf("y = %v %v", open[0].Y, open[1].Y)
	}
	if last := g.YTicks[0]; last.Label != "0" || last.At != g.Bottom {
		t.Errorf("first y tick = %+v", last)
	}
	if len(g.Series[0].Marks) != 2 {
		t.Errorf("few points get a dot each: %d", len(g.Series[0].Marks))
	}
	if first := g.XTicks[0]; first.Label != "2026-10-01"[5:] && first.Label != "10-01" {
		t.Errorf("x tick = %+v", first)
	}
}

func TestChartLinesAreDrawnInXOrder(t *testing.T) {
	c := Chart{Type: "line", X: ChartXAxis{Type: "number"}, Series: []Series{{ID: "s", Label: "s", Points: []Point{pt(3.0, 1), pt(1.0, 2), pt(2.0, 3)}}}}
	g := chartGeometry(c, 300, 200, time.UTC)
	line := g.Series[0].Line
	if len(line) != 3 || !(line[0].X < line[1].X && line[1].X < line[2].X) {
		t.Errorf("line = %v", line)
	}
	// The point at x 1 has y 2, the one at x 3 has y 1: higher on the screen is a smaller Y.
	if line[0].Y >= line[2].Y {
		t.Errorf("y of x=1 (2) must be above y of x=3 (1): %v", line)
	}
}

func TestChartClampsToAxisBounds(t *testing.T) {
	c := Chart{Type: "line", X: ChartXAxis{Type: "number"}, Y: ChartYAxis{Min: f64(0), Max: f64(10)},
		Series: []Series{{ID: "s", Label: "s", Points: []Point{pt(1.0, 100), pt(2.0, -50)}}}}
	g := chartGeometry(c, 300, 200, time.UTC)
	line := g.Series[0].Line
	if line[0].Y != g.Top || line[1].Y != g.Bottom {
		t.Errorf("values beyond the axis are drawn at the edge: %v (plot %v..%v)", line, g.Top, g.Bottom)
	}
}

func TestChartBars(t *testing.T) {
	c := Chart{Type: "bar", X: ChartXAxis{Type: "category"}, Series: []Series{
		{ID: "a", Label: "a", Points: []Point{pt("x", 10.0), pt("y", 5.0)}},
		{ID: "b", Label: "b", Points: []Point{pt("y", 20.0)}},
	}}
	g := chartGeometry(c, 400, 200, time.UTC)
	if len(g.Series[0].Marks) != 2 || len(g.Series[1].Marks) != 1 || len(g.Series[0].Line) != 0 {
		t.Fatalf("marks = %+v", g.Series)
	}
	a0, a1, b0 := g.Series[0].Marks[0], g.Series[0].Marks[1], g.Series[1].Marks[0]
	if !(a0.H > a1.H) || !(b0.H > a0.H) {
		t.Errorf("bar heights follow values: %v %v %v", a0.H, a1.H, b0.H)
	}
	if a0.Y+a0.H > g.Bottom+0.2 || b0.Y < g.Top-0.2 {
		t.Errorf("bars stay inside the plot: %v %v", a0, b0)
	}
	// "Bars are grouped by x, one bar per series": at y, series a's bar is left of series b's.
	if !(a1.X < b0.X) || a1.W != b0.W {
		t.Errorf("grouping: %v %v", a1, b0)
	}
	if len(g.XTicks) != 2 || g.XTicks[0].Label != "x" {
		t.Errorf("category ticks = %+v", g.XTicks)
	}
}

func TestBandsKeepCategoryOrderAndCap(t *testing.T) {
	c := Chart{X: ChartXAxis{Type: "category"}, Series: []Series{{Points: []Point{pt("b", 1), pt("a", 1)}}, {Points: []Point{pt("a", 1), pt("c", 1)}}}}
	if got := bands(c); !reflect.DeepEqual(got, []any{"b", "a", "c"}) {
		t.Errorf("categories keep the order they first appear in: %v", got)
	}
	n := Chart{Type: "bar", X: ChartXAxis{Type: "number"}}
	var pts []Point
	for i := 700; i > 0; i-- {
		pts = append(pts, pt(float64(i), 1))
	}
	n.Series = []Series{{Points: pts}}
	got := bands(n)
	if len(got) != maxCategories || got[0] != 1.0 {
		t.Errorf("at most 500 different x values, ascending: %d, first %v", len(got), got[0])
	}
}

func TestChartEmpty(t *testing.T) {
	g := chartGeometry(Chart{Type: "line", X: ChartXAxis{Type: "date"}, Series: []Series{{ID: "s"}}}, 300, 200, time.UTC)
	if !g.Empty {
		t.Error("no points: empty")
	}
}

func TestChartRowsAndSummary(t *testing.T) {
	c := docChartModel(t)
	tb := chartRows(c, 500, time.UTC)
	if len(tb.Header) != 3 || tb.Header[0] != "Week" || tb.Header[1] != "Open" || len(tb.Rows) != 2 {
		t.Fatalf("table = %+v", tb)
	}
	if !reflect.DeepEqual(tb.Rows[0], []string{"2026-10-01", "14", "2"}) || !reflect.DeepEqual(tb.Rows[1], []string{"2026-10-08", "11", "3"}) {
		t.Errorf("rows = %v", tb.Rows)
	}
	if one := chartRows(c, 1, time.UTC); len(one.Rows) != 1 || one.More != 1 {
		t.Errorf("limit: %+v", one)
	}
	if got := chartSummary(c); got != "Line chart: Open issues. 2 series (Open, Blocked), 4 points." {
		t.Errorf("summary = %q", got)
	}
}

func TestXText(t *testing.T) {
	ms := float64(time.Date(2026, 11, 1, 9, 30, 0, 0, time.UTC).UnixMilli())
	if got := xText("date", ms, time.UTC); got != "2026-11-01 09:30" {
		t.Errorf("date time: %q", got)
	}
	if got := xText("date", ms-9.5*3600e3, time.UTC); got != "2026-11-01" {
		t.Errorf("midnight is a date: %q", got)
	}
	if xText("number", 1234.5, time.UTC) != "1,234.5" || xText("category", "x", time.UTC) != "x" || xText("category", nil, time.UTC) != "" {
		t.Error("number, category")
	}
}

func TestPillAndBannerBackgrounds(t *testing.T) {
	for sev, want := range map[string]string{"ok": "--ok-bg", "info": "--info-bg", "error": "--danger-bg", "warning": "--bg-active", "": "--bg-active"} {
		if got := PillBackground(sev); got != want {
			t.Errorf("PillBackground(%q) = %s, want %s", sev, got, want)
		}
	}
}
