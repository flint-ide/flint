// Package controls is the control kit of Flint's native UI: the buttons,
// fields, selects, menus and other small widgets the settings, database, HTTP
// client, agents and git screens are made of.
//
// It is the Gio counterpart of the web UI kit. That kit is @flint-ide/ui (ui/),
// which is WunderUI (@wunderui/react, Base UI + Tailwind, MIT) put on Flint's
// palette by ui/css/theme.css, plus the few components of
// frontend/src/components/ui (Select, Dropdown, ContextMenu, AppMenu). Sizes,
// radii, colours and key handling here are read from those sources, from the
// compiled classes in node_modules/@wunderui/react/dist/index.js and from
// frontend/src/style.css (.dd-*, .flint-select*), and named next to the
// code that uses them. Colours are only ever theme variables.
//
// Every widget is a state struct that is kept between frames; Layout draws it
// and takes the per-frame properties as a struct. Logic that doesn't need a
// window (menu filtering and cursor, segment keys, number stepping) is in
// plain functions with their own tests. Icons are widgets/icons.
//
// The widgets that open something (Menu, Select, ContextMenu, Tooltip) draw it
// on top of the rest of the frame with op.Defer, anchored at the position they
// are laid out at.
package controls

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/icons"
	"flint/nativeui/widgets/internal/draw"
)

type (
	// C is Gio's layout context, shortened.
	C = layout.Context
	// D is Gio's layout dimensions, shortened.
	D = layout.Dimensions
)

// Kit is what the widgets draw with: Flint's theme and the window's text
// shaper (Gio wants one text.Shaper per window; it must have the fonts the
// theme's families name loaded).
type Kit struct {
	Theme  *theme.Theme
	Shaper *text.Shaper
}

// NewKit returns a Kit.
func NewKit(th *theme.Theme, shaper *text.Shaper) *Kit { return &Kit{Theme: th, Shaper: shaper} }

// C returns the colour of a theme variable ("--fg").
func (k *Kit) C(name string) color.NRGBA { return k.Theme.Color(name) }

// BodySize is the UI text size: the theme's, 13 by default (style.css body).
func (k *Kit) BodySize() unit.Sp {
	if k.Theme.UISize > 0 {
		return unit.Sp(k.Theme.UISize)
	}
	return 13
}

// TextStyle says how Kit.Text draws.
type TextStyle struct {
	// Size is the text size; zero is BodySize.
	Size unit.Sp
	// Weight is the font weight; zero is regular.
	Weight font.Weight
	// Color is the text colour; the zero value is --fg.
	Color color.NRGBA
	// Mono selects the theme's monospace families.
	Mono   bool
	Italic bool
	// Align aligns lines in the width they are given.
	Align text.Alignment
	// Wrap lets the text use several lines; by default it is one line cut
	// with an ellipsis.
	Wrap bool
}

// Text draws s and returns its size. One line unless Wrap is set; text wider
// than the maximum width is cut with "…".
func (k *Kit) Text(gtx C, s string, st TextStyle) D {
	if st.Size == 0 {
		st.Size = k.BodySize()
	}
	if st.Color == (color.NRGBA{}) {
		st.Color = k.C("--fg")
	}
	families := k.Theme.UIFont
	if st.Mono {
		families = k.Theme.MonoFont
	}
	f := font.Font{Typeface: draw.Typeface(families), Weight: st.Weight}
	if st.Italic {
		f.Style = font.Italic
	}
	rec := op.Record(gtx.Ops)
	paint.ColorOp{Color: st.Color}.Add(gtx.Ops)
	mat := rec.Stop()
	lb := widget.Label{Alignment: st.Align}
	if !st.Wrap {
		lb.MaxLines, lb.Truncator = 1, "…"
	}
	return lb.Layout(gtx, k.Shaper, f, st.Size, s, mat)
}

// TextWidth is the width in pixels s takes as one line in style st.
func (k *Kit) TextWidth(gtx C, s string, st TextStyle) int {
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	st.Wrap = false
	d := k.Text(g, s, st)
	m.Stop()
	return d.Size.X
}

// Icon draws a named icon (widgets/icons) of size dp in colour c.
func (k *Kit) Icon(gtx C, name string, size unit.Dp, c color.NRGBA) D {
	return icons.Or(name).Layout(gtx, icons.Style{Size: size, Color: c})
}

// ---- colour helpers ----

// alpha scales c's opacity by f (0..1).
func alpha(c color.NRGBA, f float32) color.NRGBA {
	c.A = uint8(float32(c.A)*f + 0.5)
	return c
}

// mix blends a toward b by t (0 = a, 1 = b), ignoring alpha (a's is kept).
func mix(a, b color.NRGBA, t float32) color.NRGBA {
	l := func(x, y uint8) uint8 { return uint8(float32(x)*(1-t) + float32(y)*t + 0.5) }
	return color.NRGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), a.A}
}

var (
	black = color.NRGBA{A: 255}
	white = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
)

// disabledAlpha is the opacity of a disabled control (disabled:opacity-40).
const disabledAlpha = 0.4

func dimIf(c color.NRGBA, disabled bool) color.NRGBA {
	if disabled {
		return alpha(c, disabledAlpha)
	}
	return c
}

// ---- drawing helpers ----

func fillRect(gtx C, c color.NRGBA, r image.Rectangle) {
	if c.A == 0 {
		return
	}
	paint.FillShape(gtx.Ops, c, clip.Rect(r).Op())
}

func fillRR(gtx C, c color.NRGBA, r image.Rectangle, radius int) {
	if c.A == 0 || r.Empty() {
		return
	}
	paint.FillShape(gtx.Ops, c, clip.UniformRRect(r, radius).Op(gtx.Ops))
}

// surface draws a rounded box with a 1 px border: the border colour fills the
// box and the background the box minus a pixel (a CSS border-box).
func surface(gtx C, r image.Rectangle, radius int, bg, border color.NRGBA) {
	if border.A != 0 {
		fillRR(gtx, border, r, radius)
		bw := max(gtx.Dp(1), 1)
		fillRR(gtx, bg, r.Inset(bw), max(radius-bw, 0))
		return
	}
	fillRR(gtx, bg, r, radius)
}

// focusHalo draws the focus ring of a control of box r: a 2 dp halo of
// --accent-dim around it (the web kit's focus-ring is a 2 px --indigo-300 box
// shadow with the border in --primary, which Flint's theme.css makes the
// accent; style.css's own selects use "0 0 0 2px var(--accent-dim)"). The
// control draws its border in the accent itself.
func (k *Kit) focusHalo(gtx C, r image.Rectangle, radius int, danger bool) {
	w := gtx.Dp(2)
	c := k.C("--accent-dim")
	if danger {
		c = alpha(k.C("--danger"), 0.28)
	}
	fillRR(gtx, c, r.Inset(-w), radius+w)
}

// center places the widget w in a box of the given size, centred.
func center(gtx C, size image.Point, w layout.Widget) {
	g := gtx
	g.Constraints = layout.Constraints{Max: size}
	rec := op.Record(gtx.Ops)
	d := w(g)
	call := rec.Stop()
	defer op.Offset(image.Pt((size.X-d.Size.X)/2, (size.Y-d.Size.Y)/2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// overlay records w, laid out at the current origin plus off, and has it drawn
// on top of everything else in the frame (op.Defer). The clip of the caller
// doesn't apply to it. The returned size is what w took.
func overlay(gtx C, off image.Point, w func(gtx C) D) D {
	rec := op.Record(gtx.Ops)
	st := op.Offset(off).Push(gtx.Ops)
	d := w(gtx)
	st.Pop()
	op.Defer(gtx.Ops, rec.Stop())
	return d
}

// radius is rounded-md (--radius-md, 8 px).
const radiusMD = 8

// iconsLayout draws a named icon with an explicit stroke width.
func iconsLayout(gtx C, name string, size unit.Dp, c color.NRGBA, stroke float32) D {
	return icons.Or(name).Layout(gtx, icons.Style{Size: size, Color: c, Stroke: stroke})
}

func unitSp(n int) unit.Sp { return unit.Sp(n) }

// fontOf is the font of a TextStyle in the given families.
func fontOf(families []string, ts TextStyle) font.Font {
	f := font.Font{Typeface: draw.Typeface(families), Weight: ts.Weight}
	if ts.Italic {
		f.Style = font.Italic
	}
	return f
}

// gtxExact is a constraint of exactly w x h px.
func gtxExact(w, h int) layout.Constraints { return layout.Exact(image.Pt(w, h)) }

// layoutMax is a constraint of at most w x h px.
func layoutMax(w, h int) layout.Constraints { return layout.Constraints{Max: image.Pt(w, h)} }
