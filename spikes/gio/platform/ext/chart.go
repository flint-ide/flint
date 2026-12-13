package ext

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Chart draws a chart view model with Gio's vector paths (clip.Path + clip.Stroke: anti-aliased,
// resolution independent), plus legend and the Values list.
type Chart struct {
	d    *chartData
	list widget.List
}

func NewChart(v View, _ Host) Widget {
	if v.Type != "line" && v.Type != "bar" && v.Type != "area" {
		return NewMessage(View{Text: fmt.Sprintf("This Flint doesn't draw %q charts.", v.Type)}, Host{})
	}
	c := &Chart{d: prepare(v)}
	c.list.Axis = layout.Vertical
	return c
}

func (c *Chart) Layout(gtx C, th *Theme) D {
	d := c.d
	return material.List(th.Theme, &c.list).Layout(gtx, 4, func(gtx C, i int) D {
		return layout.Inset{Left: dp(12), Right: dp(12), Top: dp(6)}.Layout(gtx, func(gtx C) D {
			switch i {
			case 0:
				t := material.Body1(th.Theme, d.v.Title)
				t.Color, t.Font.Weight = th.C("--fg"), 700
				kids := []layout.FlexChild{layout.Rigid(t.Layout)}
				if d.cut {
					kids = append(kids, layout.Rigid(lbl(th, "Showing the first values only: the answer had more series or points than a chart draws.", th.C("--warn")).Layout))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
			case 1:
				var kids []layout.FlexChild
				for si, s := range d.v.Series {
					si, s := si, s
					kids = append(kids, layout.Rigid(func(gtx C) D {
						return layout.Inset{Right: dp(14)}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									sz := gtx.Dp(12)
									fillRR(gtx, th.SeriesColor(si), image.Rect(0, 0, sz, sz), gtx.Dp(2))
									return D{Size: image.Pt(sz+gtx.Dp(6), sz)}
								}),
								layout.Rigid(func(gtx C) D {
									l := s.Label
									if l == "" {
										l = s.ID
									}
									return lbl(th, l, th.C("--fg")).Layout(gtx)
								}))
						})
					}))
				}
				return layout.Flex{}.Layout(gtx, kids...)
			case 2:
				h := gtx.Dp(300)
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, h)
				gtx.Constraints.Max.Y = h
				c.plot(gtx, th)
				return D{Size: gtx.Constraints.Min}
			default:
				return c.values(gtx, th)
			}
		})
	})
}

func (c *Chart) values(gtx C, th *Theme) D {
	d := c.d
	rows := []layout.FlexChild{layout.Rigid(func(gtx C) D {
		l := lbl(th, "Values", th.C("--fg"))
		l.Font.Weight = 700
		return l.Layout(gtx)
	})}
	for i, x := range d.xs {
		if i >= 200 {
			break
		}
		i, x := i, x
		rows = append(rows, layout.Rigid(func(gtx C) D {
			s := d.xlabel(x) + ":"
			for si, ser := range d.series {
				for _, p := range ser {
					if p.x == x {
						l := d.v.Series[si].Label
						if l == "" {
							l = d.v.Series[si].ID
						}
						s += fmt.Sprintf("  %s %s", l, strconv.FormatFloat(p.y, 'g', 6, 64))
					}
				}
			}
			_ = i
			return lbl(th, s, th.C("--fg-muted")).Layout(gtx)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// text draws s with its anchor at (x, y) in px; align -1 start, 0 center, 1 end; rot rotates by -90 degrees.
func chartText(gtx C, th *Theme, s string, x, y float32, col color.NRGBA, align int, rot bool) {
	macro := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(1000, 100)}
	l := material.Caption(th.Theme, s)
	l.Color = col
	dims := l.Layout(g)
	call := macro.Stop()
	w, h := float32(dims.Size.X), float32(dims.Size.Y)
	var tr f32.Affine2D
	if rot {
		tr = tr.Offset(f32.Pt(x-h/2, y+w/2)).Rotate(f32.Pt(x-h/2, y+w/2), -math.Pi/2)
	} else {
		ox := x
		switch align {
		case 0:
			ox -= w / 2
		case 1:
			ox -= w
		}
		tr = tr.Offset(f32.Pt(ox, y-h/2))
	}
	defer op.Affine(tr).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

func strokeLine(gtx C, col color.NRGBA, a, b f32.Point, w float32) {
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(a)
	p.LineTo(b)
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: w}.Op())
}

func (c *Chart) plot(gtx C, th *Theme) {
	d := c.d
	size := gtx.Constraints.Max
	dpx := float32(gtx.Dp(1))
	fg, grid, muted := th.C("--fg"), th.C("--border"), th.C("--fg-muted")
	left, right, top, bottom := 56*dpx, 20*dpx, 12*dpx, 34*dpx
	if d.v.X.Label != "" {
		bottom += 14 * dpx
	}
	w, h := float32(size.X)-left-right, float32(size.Y)-top-bottom
	if w < 10 || h < 10 {
		return
	}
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
	py := func(y float64) float32 {
		y = math.Max(ymin, math.Min(ymax, y)) // beyond an end: drawn at the edge
		return top + h - float32((y-ymin)/(ymax-ymin))*h
	}
	for _, tk := range niceTicks(ymin, ymax, 5) {
		y := py(tk)
		strokeLine(gtx, grid, f32.Pt(left, y), f32.Pt(left+w, y), dpx)
		chartText(gtx, th, strconv.FormatFloat(tk, 'g', 4, 64), left-6*dpx, y, muted, 1, false)
	}
	bar := d.v.Type == "bar"
	categorical := d.v.X.Type == "category" || d.v.X.Type == ""
	var px func(float64) float32
	if categorical || bar {
		n := max(len(d.xs), 1)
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
	for len(d.xs)/step > int(w/(80*dpx))+1 {
		step++
	}
	for i := 0; i < len(d.xs); i += step {
		chartText(gtx, th, d.xlabel(d.xs[i]), px(d.xs[i]), top+h+12*dpx, muted, 0, false)
	}
	strokeLine(gtx, fg, f32.Pt(left, top+h), f32.Pt(left+w, top+h), dpx)
	strokeLine(gtx, fg, f32.Pt(left, top), f32.Pt(left, top+h), dpx)
	if d.v.X.Label != "" {
		chartText(gtx, th, d.v.X.Label, left+w/2, top+h+30*dpx, fg, 0, false)
	}
	if d.v.Y.Label != "" {
		chartText(gtx, th, d.v.Y.Label, 10*dpx, top+h/2, fg, 0, true) // rotated: an op.Affine on the text
	}
	ns := len(d.series)
	for si, s := range d.series {
		col := th.SeriesColor(si)
		switch d.v.Type {
		case "bar":
			slot := w / float32(max(len(d.xs), 1))
			bw := slot * 0.8 / float32(max(ns, 1))
			for _, p := range s {
				x0 := px(p.x) - slot*0.4 + bw*float32(si)
				y0, y1 := py(p.y), py(math.Max(0, ymin))
				r := image.Rect(int(x0), int(min(y0, y1)), int(x0+bw-dpx), int(max(y0, y1)))
				paint.FillShape(gtx.Ops, col, clip.Rect(r).Op())
			}
		default:
			if len(s) == 0 {
				continue
			}
			if d.v.Type == "area" {
				base := py(math.Max(0, ymin))
				var p clip.Path
				p.Begin(gtx.Ops)
				p.MoveTo(f32.Pt(px(s[0].x), base))
				for _, q := range s { // one closed path: no seams, unlike Fyne's 16-vertex polygons
					p.LineTo(f32.Pt(px(q.x), py(q.y)))
				}
				p.LineTo(f32.Pt(px(s[len(s)-1].x), base))
				p.Close()
				paint.FillShape(gtx.Ops, withAlpha(col, 70), clip.Outline{Path: p.End()}.Op())
			}
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(px(s[0].x), py(s[0].y)))
			for _, q := range s[1:] {
				p.LineTo(f32.Pt(px(q.x), py(q.y)))
			}
			paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 2 * dpx}.Op())
			if len(s) <= 60 {
				for _, q := range s {
					cx, cy, r := px(q.x), py(q.y), 3*dpx
					paint.FillShape(gtx.Ops, col, clip.Ellipse{Min: image.Pt(int(cx-r), int(cy-r)), Max: image.Pt(int(cx+r), int(cy+r))}.Op(gtx.Ops))
				}
			}
		}
	}
}
