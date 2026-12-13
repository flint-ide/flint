package extviews

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Chart scaling: a port of frontend/src/lib/chartScale.ts. It turns a chart
// view into what the widget draws: axis ticks, a polyline per line, a box per
// bar. The host typed and bounded the points (x: a float64, a time in
// milliseconds for a date axis, or a category's text; y: finite). Sizes are in
// dp.

// maxCategories is the most categories (or distinct bar positions) a chart
// draws (protocol.md: "at most 500 different x values are drawn").
const maxCategories = 500

// maxDots: a line with at most this many points shows a dot on each.
const maxDots = 60

type tick struct {
	At    float64 // position along its axis
	Label string
}

type vec struct{ X, Y float64 }

// mark is a bar (W > 0) or the dot of a line.
type mark struct{ X, Y, W, H float64 }

type seriesGeom struct {
	ID, Label string
	// Line is the polyline of a line or area chart (empty for bars).
	Line []vec
	// Area: the line is also filled down to Base.
	Area  bool
	Base  float64
	Marks []mark
}

type chartGeom struct {
	W, H                     float64
	Left, Top, Right, Bottom float64 // the plot area
	YTicks, XTicks           []tick
	Series                   []seriesGeom
	Empty                    bool // no point to draw
}

// niceStep is a step of 1, 2 or 5 times a power of ten that splits span into
// about target parts.
func niceStep(span float64, target int) float64 {
	if !(span > 0) || math.IsInf(span, 0) {
		return 1
	}
	raw := span / float64(max(1, target))
	pow := math.Pow(10, math.Floor(math.Log10(raw)))
	f := raw / pow
	switch {
	case f <= 1:
		return pow
	case f <= 2:
		return 2 * pow
	case f <= 5:
		return 5 * pow
	}
	return 10 * pow
}

// precision rounds v to n significant digits (Number(v.toPrecision(n))).
func precision(v float64, n int) float64 {
	r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', n, 64), 64)
	if err != nil {
		return v
	}
	return r
}

// niceTicks are round tick values covering [lo, hi], about target of them:
// the axis runs from the first to the last.
func niceTicks(lo, hi float64, target int) []float64 {
	if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return []float64{0, 1}
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo == hi {
		pad := 1.0
		if lo != 0 {
			pad = math.Abs(lo) * 0.1
		}
		lo -= pad
		hi += pad
	}
	step := niceStep(hi-lo, target)
	first := math.Floor(lo/step) * step
	last := math.Ceil(hi/step) * step
	// Near the float64 limits hi-lo or last overflows: fall back to the ends,
	// which the plot can still place (frac works in halves).
	if n := (last - first) / step; !(n >= 0 && n <= 1e4) {
		return []float64{lo, hi}
	}
	var out []float64
	// Multiples of the step, not a running sum: 0.1 + 0.2 never shows as 0.30000000000000004.
	for i := 0; i <= int(math.Round((last-first)/step)) && len(out) < 50; i++ {
		out = append(out, precision(first+float64(i)*step, 12))
	}
	return out
}

func plain(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// formatTick is a short axis label: 950, 1.2k, 3.4M, 0.25.
func formatTick(n float64) string {
	abs := math.Abs(n)
	for _, u := range []struct {
		limit  float64
		suffix string
	}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}, {1e3, "k"}} {
		if abs >= u.limit {
			return plain(precision(n/u.limit, 3)) + u.suffix
		}
	}
	return plain(precision(n, 4))
}

// formatDateTick labels a date axis at a time in ms: the day, or the hour and
// minute when the axis spans less than two days.
func formatDateTick(ms, span float64, loc *time.Location) string {
	t := time.UnixMilli(int64(ms)).In(loc)
	switch {
	case span < 2*86400e3:
		return t.Format("15:04")
	case span > 300*86400e3:
		return t.Format("2006-01-02")
	}
	return t.Format("01-02")
}

// xText is an x value in words, for the data table.
func xText(axis string, x any, loc *time.Location) string {
	switch v := x.(type) {
	case float64:
		if axis == "date" {
			t := time.UnixMilli(int64(v)).In(loc)
			if t.Hour() == 0 && t.Minute() == 0 {
				return t.Format("2006-01-02")
			}
			return t.Format("2006-01-02 15:04")
		}
		return formatNumber(v)
	case string:
		return v
	}
	return ""
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// bandAxis: the x axis is a band per value (bars, or categories) rather than
// a continuous scale.
func bandAxis(c Chart) bool {
	return c.Type == "bar" || (c.X.Type != "number" && c.X.Type != "date")
}

// bands are the bands of a band axis, in order: categories as they first
// appear, numbers and dates ascending; at most maxCategories.
func bands(c Chart) []any {
	seen := map[any]bool{}
	var all []any
	for _, s := range c.Series {
		for _, p := range s.Points {
			switch p.X.(type) {
			case string, float64:
				if !seen[p.X] {
					seen[p.X] = true
					all = append(all, p.X)
				}
			}
		}
	}
	if c.X.Type == "number" || c.X.Type == "date" {
		sort.SliceStable(all, func(i, j int) bool { return num(all[i]) < num(all[j]) })
	}
	if len(all) > maxCategories {
		all = all[:maxCategories]
	}
	return all
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

// yTickValues are the y axis' ticks: the data's range (from zero for bars and
// areas) widened to round numbers, unless the chart sets a bound.
func yTickValues(c Chart, target int) []float64 {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, s := range c.Series {
		for _, p := range s.Points {
			if !math.IsNaN(p.Y) && !math.IsInf(p.Y, 0) {
				lo, hi = math.Min(lo, p.Y), math.Max(hi, p.Y)
			}
		}
	}
	if math.IsInf(lo, 1) {
		lo, hi = 0, 1
	}
	if c.Type != "line" {
		lo, hi = math.Min(lo, 0), math.Max(hi, 0)
	}
	min, max := c.Y.Min, c.Y.Max
	if min != nil {
		lo = *min
	}
	if max != nil {
		hi = *max
	}
	if lo > hi {
		if min != nil {
			hi = lo + 1
		} else {
			lo = hi - 1
		}
	}
	ticks := niceTicks(lo, hi, target)
	// A bound the chart sets is the axis' end, not the next round number.
	if min != nil {
		for len(ticks) > 1 && ticks[0] < *min {
			ticks = ticks[1:]
		}
		if ticks[0] > *min {
			ticks = append([]float64{*min}, ticks...)
		}
	}
	if max != nil {
		for len(ticks) > 1 && ticks[len(ticks)-1] > *max {
			ticks = ticks[:len(ticks)-1]
		}
		if ticks[len(ticks)-1] < *max {
			ticks = append(ticks, *max)
		}
	}
	return ticks
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// chartGeometry places everything of a chart in a width × height drawing.
// Values outside the y axis (the chart's own min and max) are clamped to it.
func chartGeometry(c Chart, width, height float64, loc *time.Location) chartGeom {
	yValues := yTickValues(c, max(2, min(6, int(height/40))))
	yLabels := make([]string, len(yValues))
	longest := 0
	for i, v := range yValues {
		yLabels[i] = formatTick(v)
		longest = max(longest, len([]rune(yLabels[i])))
	}
	left := math.Min(72, 12+float64(longest)*6.5)
	g := chartGeom{W: width, H: height, Left: left, Top: 8, Right: math.Max(left+10, width-10), Bottom: math.Max(18, height-22), Empty: true}
	if len(yValues) < 2 {
		yValues = []float64{0, 1}
	}
	y0, y1 := yValues[0], yValues[len(yValues)-1]
	py := func(v float64) float64 {
		return g.Bottom - frac(math.Min(y1, math.Max(y0, v)), y0, y1)*(g.Bottom-g.Top)
	}
	for i, v := range yValues {
		g.YTicks = append(g.YTicks, tick{round1(py(v)), yLabels[i]})
	}
	base := py(0)
	plotWidth := g.Right - g.Left
	area := c.Type == "area"

	if bandAxis(c) {
		all := bands(c)
		index := make(map[any]int, len(all))
		labels := make([]string, len(all))
		longest := 1
		for i, b := range all {
			index[b] = i
			labels[i] = cut(xText(c.X.Type, b, loc), 14)
			longest = max(longest, len([]rune(labels[i])))
		}
		band := plotWidth / float64(max(1, len(all)))
		room := math.Min(96, float64(longest)*6.5+10)
		every := max(1, int(math.Ceil(room/math.Max(band, 0.001))))
		for i := 0; i < len(all); i += every {
			g.XTicks = append(g.XTicks, tick{round1(g.Left + (float64(i)+0.5)*band), labels[i]})
		}
		drawn := max(len(c.Series), 1)
		barWidth := 0.0
		if c.Type == "bar" {
			barWidth = math.Max(1, band*0.76/float64(drawn))
		}
		for si, s := range c.Series {
			sg := seriesGeom{ID: s.ID, Label: s.Label, Area: area, Base: base}
			var pts []vec
			for _, p := range s.Points {
				i, ok := index[p.X]
				if !ok || math.IsNaN(p.Y) || math.IsInf(p.Y, 0) {
					continue
				}
				cx, cy := g.Left+(float64(i)+0.5)*band, py(p.Y)
				if c.Type == "bar" {
					x := g.Left + float64(i)*band + band*0.12 + float64(si)*barWidth
					sg.Marks = append(sg.Marks, mark{round1(x), round1(math.Min(cy, base)), round1(barWidth), round1(math.Max(1, math.Abs(base-cy)))})
				} else {
					pts = append(pts, vec{cx, cy})
					if len(s.Points) <= maxDots {
						sg.Marks = append(sg.Marks, mark{X: round1(cx), Y: round1(cy)})
					}
				}
			}
			if c.Type != "bar" {
				sort.SliceStable(pts, func(a, b int) bool { return pts[a].X < pts[b].X })
				sg.Line = pts
			}
			if len(sg.Marks) > 0 || len(sg.Line) > 0 {
				g.Empty = false
			}
			g.Series = append(g.Series, sg)
		}
		return g
	}

	// A continuous x axis: numbers, or times.
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, s := range c.Series {
		for _, p := range s.Points {
			if x, ok := p.X.(float64); ok && !math.IsNaN(x) && !math.IsInf(x, 0) {
				lo, hi = math.Min(lo, x), math.Max(hi, x)
			}
		}
	}
	if math.IsInf(lo, 1) {
		lo, hi = 0, 1
	}
	span := hi - lo
	px := func(v float64) float64 {
		if span == 0 {
			return g.Left + plotWidth/2
		}
		return g.Left + frac(v, lo, hi)*plotWidth
	}
	count := max(2, min(8, int(plotWidth/80)))
	switch {
	case span == 0:
		label := formatTick(lo)
		if c.X.Type == "date" {
			label = formatDateTick(lo, 0, loc)
		}
		g.XTicks = append(g.XTicks, tick{round1(px(lo)), label})
	case c.X.Type == "date":
		for i := 0; i < count; i++ {
			t := float64(i) / float64(count-1)
			v := lo*(1-t) + hi*t // not lo+span*t: span can overflow
			g.XTicks = append(g.XTicks, tick{round1(px(v)), formatDateTick(v, span, loc)})
		}
	default:
		for _, v := range niceTicks(lo, hi, count) {
			if v >= lo && v <= hi {
				g.XTicks = append(g.XTicks, tick{round1(px(v)), formatTick(v)})
			}
		}
	}
	for _, s := range c.Series {
		sg := seriesGeom{ID: s.ID, Label: s.Label, Area: area, Base: base}
		var real []Point
		for _, p := range s.Points {
			if x, ok := p.X.(float64); ok && !math.IsNaN(x) && !math.IsInf(x, 0) && !math.IsNaN(p.Y) && !math.IsInf(p.Y, 0) {
				real = append(real, p)
			}
		}
		sort.SliceStable(real, func(a, b int) bool { return num(real[a].X) < num(real[b].X) })
		for _, p := range real {
			sg.Line = append(sg.Line, vec{px(num(p.X)), py(p.Y)})
		}
		if len(real) <= maxDots {
			for _, v := range sg.Line {
				sg.Marks = append(sg.Marks, mark{X: round1(v.X), Y: round1(v.Y)})
			}
		}
		if len(sg.Line) > 0 || len(sg.Marks) > 0 {
			g.Empty = false
		}
		g.Series = append(g.Series, sg)
	}
	return g
}

// chartSummary is one sentence about the chart (chartSummary in chartScale.ts).
func chartSummary(c Chart) string {
	points := 0
	names := make([]string, len(c.Series))
	for i, s := range c.Series {
		points += len(s.Points)
		names[i] = s.Label
	}
	kind := "Line chart"
	switch c.Type {
	case "bar":
		kind = "Bar chart"
	case "area":
		kind = "Area chart"
	}
	out := kind
	if c.Title != "" {
		out += ": " + c.Title
	}
	out += ". " + strconv.Itoa(len(c.Series)) + " series"
	if len(names) > 0 {
		out += " (" + cut(strings.Join(names, ", "), 200) + ")"
	}
	return out + ", " + strconv.Itoa(points) + " points."
}

// chartTable is the chart's values as rows for a plain table: x, then one
// value per series ("" where it has none). At most limit rows; more is how
// many were left out.
type chartTable struct {
	Header []string
	Rows   [][]string
	More   int
}

func chartRows(c Chart, limit int, loc *time.Location) chartTable {
	var xs []any
	at := map[any]int{}
	for _, s := range c.Series {
		for _, p := range s.Points {
			switch p.X.(type) {
			case string, float64:
				if _, ok := at[p.X]; !ok {
					at[p.X] = len(xs)
					xs = append(xs, p.X)
				}
			}
		}
	}
	if c.X.Type != "category" {
		sort.SliceStable(xs, func(i, j int) bool { return num(xs[i]) < num(xs[j]) })
		for i, x := range xs {
			at[x] = i
		}
	}
	shown := xs[:min(limit, len(xs))]
	rows := make([][]string, len(shown))
	for i, x := range shown {
		rows[i] = make([]string, 1+len(c.Series))
		rows[i][0] = xText(c.X.Type, x, loc)
	}
	for si, s := range c.Series {
		for _, p := range s.Points {
			if i, ok := at[p.X]; ok && i < len(shown) {
				rows[i][si+1] = formatNumber(p.Y)
			}
		}
	}
	xl := c.X.Label
	if xl == "" {
		xl = "x"
	}
	head := []string{xl}
	for _, s := range c.Series {
		head = append(head, s.Label)
	}
	return chartTable{Header: head, Rows: rows, More: max(0, len(xs)-limit)}
}

// frac is where v sits between lo and hi (0 at lo, 1 at hi; 0 when lo == hi).
// It works in halves so that hi-lo can't overflow near the float64 limits.
func frac(v, lo, hi float64) float64 {
	d := hi/2 - lo/2
	if d == 0 {
		return 0
	}
	return (v/2 - lo/2) / d
}
