// Package draw holds the few drawing helpers the widgets share.
package draw

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
)

// Fill paints r with c.
func Fill(gtx layout.Context, c color.NRGBA, r image.Rectangle) {
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// Typeface joins font families (theme.Theme.UIFont) into a font.Typeface,
// whose syntax is a comma-separated list of families (see font.Typeface).
func Typeface(families []string) font.Typeface {
	return font.Typeface(strings.Join(families, ", "))
}

// Text draws one line of text in colour c at the origin, vertically centred in
// a band h pixels high (h <= 0: not centred), truncated with an ellipsis when
// it doesn't fit the constraints' width.
func Text(gtx layout.Context, sh *text.Shaper, tf font.Typeface, size unit.Sp, c color.NRGBA, s string, h int) layout.Dimensions {
	rec := op.Record(gtx.Ops)
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	mat := rec.Stop()
	rec = op.Record(gtx.Ops)
	dims := widget.Label{MaxLines: 1}.Layout(gtx, sh, font.Font{Typeface: tf}, size, s, mat)
	call := rec.Stop()
	if h > dims.Size.Y {
		defer op.Offset(image.Pt(0, (h-dims.Size.Y)/2)).Push(gtx.Ops).Pop()
	}
	call.Add(gtx.Ops)
	return dims
}

// Triangle fills a small right-pointing (open=false) or down-pointing
// (open=true) triangle, the disclosure marker of a tree row, centred in a
// square of side size pixels.
func Triangle(gtx layout.Context, c color.NRGBA, size int, open bool) {
	s := float32(size)
	var p clip.Path
	p.Begin(gtx.Ops)
	if open {
		p.MoveTo(pt(0.2*s, 0.32*s))
		p.LineTo(pt(0.8*s, 0.32*s))
		p.LineTo(pt(0.5*s, 0.72*s))
	} else {
		p.MoveTo(pt(0.32*s, 0.2*s))
		p.LineTo(pt(0.72*s, 0.5*s))
		p.LineTo(pt(0.32*s, 0.8*s))
	}
	p.Close()
	defer clip.Outline{Path: p.End()}.Op().Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func pt(x, y float32) f32.Point { return f32.Pt(x, y) }
