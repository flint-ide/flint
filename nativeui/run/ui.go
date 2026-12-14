package run

import (
	"gioui.org/io/key"
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

type (
	// C and D shorten Gio's layout types.
	C = layout.Context
	D = layout.Dimensions
)

// Text sizes of the views (style.css: the run views use 12 px, headings 11).
const (
	textSize    unit.Sp = 12
	smallSize   unit.Sp = 11
	toolbarH    unit.Dp = 36
	rowH        unit.Dp = 22
	indentStep  unit.Dp = 14
	indentStart unit.Dp = 6
)

// label draws one line of text in a theme colour.
func (a *Area) label(gtx C, s, colorVar string, size unit.Sp) D {
	gtx.Constraints.Min = image.Point{} // its own height, so a Flex can centre it
	return a.kit.Text(gtx, s, controls.TextStyle{Size: size, Color: a.s.Color(colorVar)})
}

func (a *Area) mono(gtx C, s, colorVar string, size unit.Sp) D {
	gtx.Constraints.Min = image.Point{} // its own height, so a Flex can centre it
	return a.kit.Text(gtx, s, controls.TextStyle{Size: size, Color: a.s.Color(colorVar), Mono: true})
}

func (a *Area) bold(gtx C, s, colorVar string, size unit.Sp) D {
	gtx.Constraints.Min = image.Point{} // its own height, so a Flex can centre it
	return a.kit.Text(gtx, s, controls.TextStyle{Size: size, Color: a.s.Color(colorVar), Weight: font.SemiBold})
}

func (a *Area) icon(gtx C, name string, size unit.Dp, colorVar string) D {
	gtx.Constraints.Min = image.Point{}
	return a.kit.Icon(gtx, name, size, a.s.Color(colorVar))
}

// toolbar is a view's tool bar (ViewToolbar): --bg-sidebar, a bottom
// border, the children in a row centred vertically.
func (a *Area) toolbar(gtx C, children ...layout.FlexChild) D {
	h := gtx.Dp(toolbarH)
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	shell.Fill(gtx, a.s.Color("--bg-sidebar"), image.Rect(0, 0, w, h))
	shell.Fill(gtx, a.s.Color("--border"), image.Rect(0, h-1, w, h))
	layout.Inset{Left: 6, Right: 8}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
		return layout.Flex{Alignment: layout.Middle, Spacing: layout.SpaceEnd}.Layout(gtx, children...)
	})
	return D{Size: image.Pt(w, h)}
}

// gap is horizontal space in a row.
func gap(w unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Width: w}.Layout) }

// grow takes the rest of a row.
func grow() layout.FlexChild {
	return layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} })
}

// iconButton draws a ghost icon button with a tooltip and reports a click.
func (a *Area) iconButton(gtx C, b *controls.IconButton, icon, tip string, disabled bool) (bool, D) {
	d := b.Layout(gtx, a.kit, controls.IconButtonProps{Icon: icon, Variant: controls.Ghost, Size: controls.SM, Disabled: disabled})
	if b.Hovered() && tip != "" {
		a.s.Tooltip(tip)
	}
	return b.Clicked() && !disabled, d
}

// button draws a small button and reports a click.
func (a *Area) button(gtx C, b *controls.Button, label string, v controls.Variant, disabled bool, tip string) (bool, D) {
	_, ok, d := a.buttonWith(gtx, b, label, v, disabled, tip)
	return ok, d
}

// buttonWith is button with the modifiers held for the click (⌥).
func (a *Area) buttonWith(gtx C, b *controls.Button, label string, v controls.Variant, disabled bool, tip string) (key.Modifiers, bool, D) {
	d := b.Layout(gtx, a.kit, controls.ButtonProps{Label: label, Variant: v, Size: controls.SM, Disabled: disabled})
	if b.Hovered() && tip != "" {
		a.s.Tooltip(tip)
	}
	m, ok := b.ClickedWith()
	return m, ok && !disabled, d
}

// clipRect clips to a rectangle of size sz at the origin.
func clipRect(gtx C, sz image.Point) clip.Stack {
	return clip.Rect(image.Rectangle{Max: sz}).Push(gtx.Ops)
}

// clicks keeps a gesture.Click per key (rows of a list).
type clicks map[string]*gesture.Click

func (c clicks) get(k string) *gesture.Click {
	g := c[k]
	if g == nil {
		g = new(gesture.Click)
		c[k] = g
	}
	return g
}

// row lays out a clickable row of a list, h dp high, filled when selected
// or hovered; it reports the clicks (1 or 2 for a double click) and
// whether the secondary button was pressed.
func (a *Area) row(gtx C, g *gesture.Click, selected bool, w layout.Widget) (n int, d D) {
	for {
		e, ok := g.Update(gtx.Source)
		if !ok {
			break
		}
		if e.Kind == gesture.KindClick {
			n = e.NumClicks
		}
	}
	h := gtx.Dp(rowH)
	width := gtx.Constraints.Max.X
	sz := image.Pt(width, h)
	switch {
	case selected:
		shell.Fill(gtx, a.s.Color("--bg-active"), image.Rectangle{Max: sz})
	case g.Hovered():
		shell.Fill(gtx, a.s.Color("--bg-hover"), image.Rectangle{Max: sz})
	}
	// The row's area goes first, so the buttons in it are on top and take
	// their own clicks (the web UI's stopPropagation).
	area := clip.Rect(image.Rectangle{Max: sz}).Push(gtx.Ops)
	g.Add(gtx.Ops)
	pointer.CursorPointer.Add(gtx.Ops)
	area.Pop()
	gtx.Constraints = layout.Exact(sz)
	layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, w))
	return n, D{Size: sz}
}

// chevron draws a ▸ (open: ▾) triangle size dp wide.
func (a *Area) chevron(gtx C, open bool, size unit.Dp, colorVar string) D {
	px := float32(gtx.Dp(size))
	var p clip.Path
	p.Begin(gtx.Ops)
	s := px * 0.35
	cx, cy := px/2, px/2
	if open {
		p.MoveTo(f32.Pt(cx-s, cy-s*0.6))
		p.LineTo(f32.Pt(cx+s, cy-s*0.6))
		p.LineTo(f32.Pt(cx, cy+s*0.7))
	} else {
		p.MoveTo(f32.Pt(cx-s*0.6, cy-s))
		p.LineTo(f32.Pt(cx+s*0.7, cy))
		p.LineTo(f32.Pt(cx-s*0.6, cy+s))
	}
	p.Close()
	paint.FillShape(gtx.Ops, a.s.Color(colorVar), clip.Outline{Path: p.End()}.Op())
	return D{Size: image.Pt(int(px), int(px))}
}

// fillAlpha fills r with c at alpha (0..1).
func fillAlpha(gtx C, c color.NRGBA, alpha float32, r image.Rectangle) {
	c.A = uint8(float32(c.A) * alpha)
	shell.Fill(gtx, c, r)
}

// heading is a section heading of the debug side (.debug-heading).
func (a *Area) heading(gtx C, s string) D {
	return layout.Inset{Left: 8, Top: 6, Bottom: 4}.Layout(gtx, func(gtx C) D {
		return a.bold(gtx, s, "--fg-muted", smallSize)
	})
}

// placeholder is muted text in a view (.placeholder).
func (a *Area) placeholder(gtx C, s string) D {
	return layout.UniformInset(10).Layout(gtx, func(gtx C) D { return a.label(gtx, s, "--fg-muted", textSize) })
}

// offset runs w moved by (x, y) px.
func offset(gtx C, x, y int, w layout.Widget) D {
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	return w(gtx)
}
