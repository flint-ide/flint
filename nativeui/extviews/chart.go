package extviews

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// chartView draws a chart view (ViewChart.tsx): lines, areas or bars as
// vector paths in the theme's colours (series take them in order), a legend
// and, behind a button, the same values as a table.
//
// TODO: no hover (the web UI shows a title on each mark); the REPORT's
// "Chart: no hover" still holds.
type chartView struct {
	chart     Chart
	truncated bool
	compact   bool // in a sidebar panel the chart is short
	loc       *time.Location

	list     widget.List
	toggle   widget.Clickable
	showData bool
	table    *chartTable

	geom    chartGeom
	geomKey image.Point
}

func newChart(v View, compact bool, loc *time.Location) *chartView {
	c := &chartView{compact: compact, loc: loc, truncated: v.Truncated}
	if loc == nil {
		c.loc = time.Local
	}
	if v.Chart != nil {
		c.chart = *v.Chart
	}
	c.list.Axis = layout.Vertical
	return c
}

// Layout draws the chart.
func (c *chartView) Layout(gtx C, l *Look) D {
	for c.toggle.Clicked(gtx) {
		c.showData = !c.showData
		if c.showData && c.table == nil {
			t := chartRows(c.chart, 500, c.loc)
			c.table = &t
		}
	}
	rows := 0
	if c.showData && c.table != nil {
		rows = 1 + len(c.table.Rows)
		if c.table.More > 0 {
			rows++
		}
	}
	return material.List(l.Mat, &c.list).Layout(gtx, 4+rows, func(gtx C, i int) D {
		return layout.Inset{Left: 12, Right: 12, Top: 6}.Layout(gtx, func(gtx C) D {
			switch i {
			case 0:
				var kids []layout.FlexChild
				if c.chart.Title != "" {
					lb := l.label(c.chart.Title, "--fg")
					lb.Font.Weight = 700
					kids = append(kids, layout.Rigid(lb.Layout))
				}
				if c.truncated {
					kids = append(kids, layout.Rigid(l.caption("Only the first 10 series of 2,000 points each are drawn.", "--fg-muted").Layout))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
			case 1:
				return c.legend(gtx, l)
			case 2:
				return c.plotBox(gtx, l)
			case 3:
				return layout.W.Layout(gtx, func(gtx C) D {
					s := "Values ▸"
					if c.showData {
						s = "Values ▾"
					}
					return l.button(&c.toggle, s).Layout(gtx)
				})
			}
			return c.valueRow(gtx, l, i-4)
		})
	})
}

func (c *chartView) legend(gtx C, l *Look) D {
	var kids []layout.FlexChild
	text := func(s, col string) {
		kids = append(kids, layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 14}.Layout(gtx, l.label(s, col).Layout)
		}))
	}
	if c.chart.Y.Label != "" {
		text(c.chart.Y.Label, "--fg-muted")
	}
	for i, s := range c.chart.Series {
		kids = append(kids, layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 14}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						sz := gtx.Dp(12)
						fillRR(gtx, l.SeriesColor(i), image.Rect(0, 0, sz, sz), gtx.Dp(2))
						return D{Size: image.Pt(sz+gtx.Dp(6), sz)}
					}),
					layout.Rigid(l.label(s.Label, "--fg").Layout))
			})
		}))
	}
	if c.chart.X.Label != "" {
		text(c.chart.X.Label, "--fg-muted")
	}
	// A wrapped legend would need a flow layout (Gio has none in core); a
	// long one is cut at the edge.
	return layout.Flex{}.Layout(gtx, kids...)
}

func (c *chartView) plotBox(gtx C, l *Look) D {
	ppd := gtx.Metric.PxPerDp
	w := float64(gtx.Constraints.Max.X) / float64(ppd)
	h := 180.0
	if !c.compact {
		h = math.Max(220, math.Min(420, math.Round(w*0.45)))
	}
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(dp(float32(h))))
	if key := image.Pt(int(w), int(h)); key != c.geomKey || c.geom.W == 0 {
		c.geom, c.geomKey = chartGeometry(c.chart, w, h, c.loc), key
	}
	gtx.Constraints = layout.Exact(size)
	c.plot(gtx, l, ppd)
	return D{Size: size}
}

// chartText draws s with its anchor at (x, y) in px: align -1 puts the text's
// start there, 0 its middle, 1 its end; the text is centred on y.
func chartText(gtx C, l *Look, s string, x, y float32, col string, align int) {
	macro := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(1000, 100)}
	dims := l.caption(s, col).Layout(g)
	call := macro.Stop()
	w, h := float32(dims.Size.X), float32(dims.Size.Y)
	ox := x
	switch align {
	case 0:
		ox -= w / 2
	case 1:
		ox -= w
	}
	defer op.Affine(f32.Affine2D{}.Offset(f32.Pt(ox, y-h/2))).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

func strokeLine(gtx C, col color.NRGBA, a, b f32.Point, w float32) {
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(a)
	p.LineTo(b)
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: w}.Op())
}

func (c *chartView) plot(gtx C, l *Look, ppd float32) {
	g := c.geom
	pt := func(v vec) f32.Point { return f32.Pt(float32(v.X)*ppd, float32(v.Y)*ppd) }
	x := func(v float64) float32 { return float32(v) * ppd }
	grid, axis := l.C("--border"), l.C("--fg-muted")
	for _, t := range g.YTicks {
		strokeLine(gtx, grid, f32.Pt(x(g.Left), x(t.At)), f32.Pt(x(g.Right), x(t.At)), ppd)
		chartText(gtx, l, t.Label, x(g.Left-6), x(t.At), "--fg-muted", 1)
	}
	strokeLine(gtx, axis, f32.Pt(x(g.Left), x(g.Bottom)), f32.Pt(x(g.Right), x(g.Bottom)), ppd)
	for _, t := range g.XTicks {
		// A label at an end of the axis stays inside the drawing.
		align := 0
		switch {
		case t.At <= g.Left+1:
			align = -1
		case t.At >= g.Right-1:
			align = 1
		}
		chartText(gtx, l, t.Label, x(t.At), x(g.Bottom+14), "--fg-muted", align)
	}
	for si, s := range g.Series {
		col := l.SeriesColor(si)
		if len(s.Line) > 0 {
			if s.Area {
				var p clip.Path
				p.Begin(gtx.Ops)
				p.MoveTo(f32.Pt(float32(s.Line[0].X)*ppd, float32(s.Base)*ppd))
				for _, v := range s.Line {
					p.LineTo(pt(v))
				}
				p.LineTo(f32.Pt(float32(s.Line[len(s.Line)-1].X)*ppd, float32(s.Base)*ppd))
				p.Close()
				paint.FillShape(gtx.Ops, withAlpha(col, 70), clip.Outline{Path: p.End()}.Op())
			}
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(pt(s.Line[0]))
			for _, v := range s.Line[1:] {
				p.LineTo(pt(v))
			}
			paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 2 * ppd}.Op())
		}
		for _, m := range s.Marks {
			if m.W > 0 {
				r := image.Rect(int(x(m.X)), int(x(m.Y)), int(x(m.X+m.W)), int(x(m.Y+m.H)))
				paint.FillShape(gtx.Ops, col, clip.Rect(r).Op())
				continue
			}
			r := 3 * ppd
			cx, cy := x(m.X), x(m.Y)
			paint.FillShape(gtx.Ops, col, clip.Ellipse{Min: image.Pt(int(cx-r), int(cy-r)), Max: image.Pt(int(cx+r), int(cy+r))}.Op(gtx.Ops))
		}
	}
	if g.Empty {
		chartText(gtx, l, "No data", x((g.Left+g.Right)/2), x((g.Top+g.Bottom)/2), "--fg-muted", 0)
	}
}

// valueRow is row i of the values table: the header, the rows, then a note
// when some were left out.
func (c *chartView) valueRow(gtx C, l *Look, i int) D {
	t := c.table
	if t == nil {
		return D{}
	}
	var cells []string
	col, bold := "--fg-muted", false
	switch {
	case i == 0:
		cells, col, bold = t.Header, "--fg", true
	case i <= len(t.Rows):
		cells = t.Rows[i-1]
	default:
		return l.label("… and "+formatNumber(float64(t.More))+" more", "--fg-muted").Layout(gtx)
	}
	kids := make([]layout.FlexChild, len(cells))
	for j, s := range cells {
		w := gtx.Dp(110)
		if j == 0 {
			w = gtx.Dp(150)
		}
		kids[j] = layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
			lb := l.label(s, col)
			lb.MaxLines = 1
			if bold {
				lb.Font.Weight = 700
			}
			return lb.Layout(gtx)
		})
	}
	return layout.Flex{}.Layout(gtx, kids...)
}
