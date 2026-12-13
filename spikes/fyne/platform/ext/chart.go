package ext

import (
	"fmt"
	"image/color"
	"math"
	"sort"
	"strconv"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

type pt struct {
	x float64 // number, unix seconds, or category index
	y float64
}

type chartData struct {
	v      View
	series [][]pt
	cats   []string  // category labels (x.type category)
	xs     []float64 // distinct x values in order
	xlabel func(float64) string
	cut    bool
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	}
	return 0, false
}

func prepare(v View) *chartData {
	d := &chartData{v: v}
	if len(v.Series) > 10 {
		v.Series = v.Series[:10]
		d.v.Series = v.Series
		d.cut = true
	}
	catIdx := map[string]int{}
	xt := v.X.Type
	if xt == "" {
		xt = "category"
	}
	seen := map[float64]bool{}
	for _, s := range v.Series {
		var pts []pt
		for i, p := range s.Points {
			if i >= 2000 {
				d.cut = true
				break
			}
			if len(p) != 2 {
				continue
			}
			y, ok := toFloat(p[1])
			if !ok {
				continue
			}
			var x float64
			switch xt {
			case "number":
				if x, ok = toFloat(p[0]); !ok {
					continue
				}
			case "date":
				t, okd := parseDate(p[0])
				if !okd {
					continue
				}
				x = float64(t.Unix())
			default:
				k, isStr := p[0].(string)
				if !isStr {
					continue
				}
				idx, have := catIdx[k]
				if !have {
					idx = len(d.cats)
					catIdx[k] = idx
					d.cats = append(d.cats, k)
				}
				x = float64(idx)
			}
			pts = append(pts, pt{x, y})
			if !seen[x] {
				seen[x] = true
				d.xs = append(d.xs, x)
			}
		}
		if xt != "category" { // lines and areas are drawn in the order of x
			sort.SliceStable(pts, func(i, j int) bool { return pts[i].x < pts[j].x })
		}
		d.series = append(d.series, pts)
	}
	if xt != "category" {
		sort.Float64s(d.xs)
	}
	if v.Type == "bar" && len(d.xs) > 500 {
		d.xs = d.xs[:500]
		d.cut = true
	}
	d.xlabel = func(x float64) string {
		switch xt {
		case "date":
			return time.Unix(int64(x), 0).UTC().Format("2006-01-02")
		case "number":
			return strconv.FormatFloat(x, 'g', 5, 64)
		}
		if int(x) < len(d.cats) {
			return d.cats[int(x)]
		}
		return ""
	}
	return d
}

func niceTicks(lo, hi float64, n int) []float64 {
	if hi <= lo {
		hi = lo + 1
	}
	raw := (hi - lo) / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := mag
	for _, m := range []float64{1, 2, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	var out []float64
	for t := math.Ceil(lo/step) * step; t <= hi+step*1e-9; t += step {
		out = append(out, t)
	}
	return out
}

// plot draws the axes, grid and series with canvas primitives.
type plot struct {
	widget.BaseWidget
	d *chartData
}

func (p *plot) CreateRenderer() fyne.WidgetRenderer {
	r := &plotRenderer{p: p}
	r.build(p.Size())
	return r
}

type plotRenderer struct {
	p    *plot
	objs []fyne.CanvasObject
}

func (r *plotRenderer) MinSize() fyne.Size           { return fyne.NewSize(240, 160) }
func (r *plotRenderer) Layout(s fyne.Size)           { r.build(s) }
func (r *plotRenderer) Refresh()                     { r.build(r.p.Size()) }
func (r *plotRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *plotRenderer) Destroy()                     {}

func (r *plotRenderer) build(size fyne.Size) {
	d, t := r.p.d, current()
	fg := t.Color(theme.ColorNameForeground, theme.VariantDark)
	grid := t.Color(theme.ColorNameSeparator, theme.VariantDark)
	muted := t.Color(theme.ColorNamePlaceHolder, theme.VariantDark)
	var objs []fyne.CanvasObject
	text := func(s string, x, y float32, c color.Color, align fyne.TextAlign) {
		tx := canvas.NewText(s, c)
		tx.TextSize = 11
		tx.Alignment = align
		ms := tx.MinSize()
		switch align {
		case fyne.TextAlignTrailing:
			x -= ms.Width
		case fyne.TextAlignCenter:
			x -= ms.Width / 2
		}
		tx.Move(fyne.NewPos(x, y-ms.Height/2))
		tx.Resize(ms)
		objs = append(objs, tx)
	}
	line := func(x1, y1, x2, y2 float32, c color.Color, w float32) {
		l := canvas.NewLine(c)
		l.StrokeWidth = w
		l.Position1, l.Position2 = fyne.NewPos(x1, y1), fyne.NewPos(x2, y2)
		objs = append(objs, l)
	}
	left, right, top, bottom := float32(52), float32(34), float32(20), float32(34)
	if d.v.Y.Label != "" || d.v.X.Label != "" {
		bottom += 14
	}
	w, h := size.Width-left-right, size.Height-top-bottom
	if w < 10 || h < 10 {
		r.objs = nil
		return
	}
	// y range
	ymin, ymax := math.Inf(1), math.Inf(-1)
	for _, s := range d.series {
		for _, p := range s {
			ymin, ymax = math.Min(ymin, p.y), math.Max(ymax, p.y)
		}
	}
	if math.IsInf(ymin, 1) {
		ymin, ymax = 0, 1
	}
	if d.v.Type != "line" {
		ymin = math.Min(ymin, 0) // from zero for bars and areas
	}
	if d.v.Y.Min != nil {
		ymin = *d.v.Y.Min
	}
	if d.v.Y.Max != nil {
		ymax = *d.v.Y.Max
	}
	if ymax <= ymin {
		ymax = ymin + 1
	}
	clampY := func(y float64) float64 { return math.Max(ymin, math.Min(ymax, y)) } // beyond an end: drawn at the edge
	py := func(y float64) float32 { return top + h - float32((clampY(y)-ymin)/(ymax-ymin))*h }
	for _, tk := range niceTicks(ymin, ymax, 5) {
		y := py(tk)
		line(left, y, left+w, y, grid, 1)
		text(strconv.FormatFloat(tk, 'g', 4, 64), left-6, y, muted, fyne.TextAlignTrailing)
	}
	// x range and positions
	bar := d.v.Type == "bar"
	categorical := d.v.X.Type == "category" || d.v.X.Type == ""
	var px func(float64) float32
	if categorical || bar {
		n := len(d.xs)
		if n == 0 {
			n = 1
		}
		slot := w / float32(n)
		idx := map[float64]int{}
		for i, x := range d.xs {
			idx[x] = i
		}
		px = func(x float64) float32 { return left + slot*(float32(idx[x])+0.5) }
	} else {
		lo, hi := d.xs[0], d.xs[len(d.xs)-1]
		if hi == lo {
			hi = lo + 1
		}
		px = func(x float64) float32 { return left + float32((x-lo)/(hi-lo))*w }
	}
	step := 1
	for len(d.xs)/step > int(w/70)+1 {
		step++
	}
	for i := 0; i < len(d.xs); i += step {
		text(d.xlabel(d.xs[i]), px(d.xs[i]), top+h+12, muted, fyne.TextAlignCenter)
	}
	line(left, top+h, left+w, top+h, fg, 1)
	line(left, top, left, top+h, fg, 1)
	if d.v.X.Label != "" {
		text(d.v.X.Label, left+w/2, top+h+28, fg, fyne.TextAlignCenter)
	}
	if d.v.Y.Label != "" {
		text(d.v.Y.Label, left, top-10, fg, fyne.TextAlignLeading) // Fyne cannot rotate text: label sits above the axis
	}
	ns := len(d.series)
	for si, s := range d.series {
		col := t.SeriesColor(si)
		switch d.v.Type {
		case "bar":
			slot := w / float32(max(len(d.xs), 1))
			bw := slot * 0.8 / float32(max(ns, 1))
			for _, p := range s {
				x0 := px(p.x) - slot*0.4 + bw*float32(si)
				y0, y1 := py(p.y), py(math.Max(0, ymin))
				rc := canvas.NewRectangle(col)
				rc.Move(fyne.NewPos(x0, minf(y0, y1)))
				rc.Resize(fyne.NewSize(bw-1, absf(y1-y0)))
				objs = append(objs, rc)
			}
		default:
			if d.v.Type == "area" {
				base := py(math.Max(0, ymin))
				n := color.NRGBAModel.Convert(col).(color.NRGBA)
				fill := color.NRGBA{n.R, n.G, n.B, 70}
				for i := 1; i < len(s); i++ { // ArbitraryPolygon holds 16 vertices: one quad per segment
					a, b := fyne.NewPos(px(s[i-1].x), py(s[i-1].y)), fyne.NewPos(px(s[i].x), py(s[i].y))
					minX, minY := a.X, float32(math.Min(float64(a.Y), math.Min(float64(b.Y), float64(base))))
					poly := &canvas.ArbitraryPolygon{
						Points:    []fyne.Position{a.Subtract(fyne.NewPos(minX, minY)), b.Subtract(fyne.NewPos(minX, minY)), fyne.NewPos(b.X-minX, base-minY), fyne.NewPos(0, base-minY)},
						FillColor: fill,
					}
					poly.Move(fyne.NewPos(minX, minY))
					poly.Resize(fyne.NewSize(b.X-a.X+0.5, base-minY))
					objs = append(objs, poly)
				}
			}
			for i := 1; i < len(s); i++ {
				line(px(s[i-1].x), py(s[i-1].y), px(s[i].x), py(s[i].y), col, 2)
			}
			for _, p := range s {
				if len(s) <= 60 {
					c := canvas.NewCircle(col)
					c.Move(fyne.NewPos(px(p.x)-3, py(p.y)-3))
					c.Resize(fyne.NewSize(6, 6))
					objs = append(objs, c)
				}
			}
		}
	}
	r.objs = objs
}

func absf(f float32) float32 { return float32(math.Abs(float64(f))) }

// NewChart draws a chart view model: title, plot, legend and the Values table.
func NewChart(v View, _ Host) fyne.CanvasObject {
	d := prepare(v)
	if v.Type != "line" && v.Type != "bar" && v.Type != "area" {
		return NewMessage(View{Text: fmt.Sprintf("This Flint doesn't draw %q charts.", v.Type)}, Host{})
	}
	t := current()
	title := widget.NewLabelWithStyle(v.Title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	legend := container.NewHBox()
	for i, s := range v.Series {
		sw := canvas.NewRectangle(t.SeriesColor(i))
		sw.SetMinSize(fyne.NewSize(12, 12))
		lb := s.Label
		if lb == "" {
			lb = s.ID
		}
		legend.Add(container.NewCenter(sw))
		legend.Add(widget.NewLabel(lb))
	}
	p := &plot{d: d}
	p.ExtendBaseWidget(p)
	// Values: one row per x, one column per series
	vals := widget.NewTableWithHeaders(
		func() (int, int) { return len(d.xs), len(d.series) },
		func() fyne.CanvasObject { return widget.NewLabel("0000-00-00") },
		func(id widget.TableCellID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.SetText("")
			for _, pnt := range d.series[id.Col] {
				if pnt.x == d.xs[id.Row] {
					l.SetText(strconv.FormatFloat(pnt.y, 'g', 6, 64))
				}
			}
		})
	vals.CreateHeader = func() fyne.CanvasObject {
		return widget.NewLabelWithStyle("0000-00-00", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	}
	vals.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		l := o.(*widget.Label)
		switch {
		case id.Row == -1 && id.Col >= 0:
			l.SetText(v.Series[id.Col].Label)
		case id.Col == -1 && id.Row >= 0:
			l.SetText(d.xlabel(d.xs[id.Row]))
		default:
			l.SetText("")
		}
	}
	vals.SetColumnWidth(0, 110)
	top := container.NewVBox(title, legend)
	note := widget.NewLabel("")
	if d.cut {
		note.SetText("Showing the first values only: the answer had more series or points than a chart draws.")
	}
	vs := container.NewBorder(widget.NewLabelWithStyle("Values", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), nil, nil, nil, vals)
	sp := container.NewVSplit(p, vs)
	sp.Offset = 0.68
	return container.NewBorder(container.NewVBox(top, note), nil, nil, nil, sp)
}

func minf(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}
