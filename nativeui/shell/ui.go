package shell

import (
	"image"
	"image/color"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// Drawing helpers the shell and areas share. Colours come from the theme by
// variable name only (Shell.Color).

type (
	// C is Gio's layout context, shortened.
	C = layout.Context
	// D is Gio's layout dimensions, shortened.
	D = layout.Dimensions
)

// Fill paints r with c.
func Fill(gtx C, c color.NRGBA, r image.Rectangle) {
	paint.FillShape(gtx.Ops, c, clip.Rect(r).Op())
}

// FillMax paints the incoming maximum constraints with c.
func FillMax(gtx C, c color.NRGBA) {
	Fill(gtx, c, image.Rectangle{Max: gtx.Constraints.Max})
}

// Recorded is a widget drawn into a macro, to be drawn over a background
// sized to it.
type Recorded struct {
	Call op.CallOp
	Dims D
}

// Record lays w out into a macro.
func Record(gtx C, w layout.Widget) Recorded {
	m := op.Record(gtx.Ops)
	d := w(gtx)
	return Recorded{Call: m.Stop(), Dims: d}
}

// Card draws w on a filled, bordered, rounded rectangle sized to it.
func Card(gtx C, bg, border color.NRGBA, w layout.Widget) D {
	m := Record(gtx, w)
	rr := gtx.Dp(unit.Dp(6))
	rect := image.Rectangle{Max: m.Dims.Size}
	paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, rr).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
	m.Call.Add(gtx.Ops)
	return m.Dims
}

// BlockPointer makes the current clip area a pointer handler that takes
// presses, releases and scrolls, so nothing drawn under it gets them; it
// reports whether a press arrived (a click on a scrim).
func BlockPointer(gtx C, tag event.Tag) (pressed bool) {
	event.Op(gtx.Ops, tag)
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}})
		if !ok {
			return pressed
		}
		if e, ok := ev.(pointer.Event); ok && e.Kind == pointer.Press {
			pressed = true
		}
	}
}

// Scrim covers gtx's maximum constraints with the dimming colour of dialogs
// and palettes and takes the pointer events of what is under it; it reports
// whether it was clicked.
func Scrim(gtx C, tag event.Tag) bool {
	defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
	pressed := BlockPointer(gtx, tag)
	paint.ColorOp{Color: scrimColor}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return pressed
}

// scrimColor darkens the window behind a dialog or a palette.
var scrimColor = color.NRGBA{A: 0x80}

// Label is one line of UI text in a theme colour.
func (s *Shell) Label(gtx C, text, colorVar string) D {
	l := material.Body2(s.Mat, text)
	l.Color = s.Color(colorVar)
	l.MaxLines = 1
	return l.Layout(gtx)
}

// Caption is one line of small UI text in a theme colour.
func (s *Shell) Caption(gtx C, text, colorVar string) D {
	l := material.Caption(s.Mat, text)
	l.Color = s.Color(colorVar)
	l.MaxLines = 1
	return l.Layout(gtx)
}

// Color is a theme variable's colour ("--fg").
func (s *Shell) Color(name string) color.NRGBA { return s.Theme.Color(name) }

func dp(v float32) unit.Dp { return unit.Dp(v) }

// FillRRect paints a rounded rectangle.
func FillRRect(gtx C, c color.NRGBA, r image.Rectangle, radius int) {
	paint.FillShape(gtx.Ops, c, clip.UniformRRect(r, radius).Op(gtx.Ops))
}
