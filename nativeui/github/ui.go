package github

import (
	"image"
	"image/color"
	"strconv"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/widgets/controls"
	"flint/nativeui/widgets/icons"
)

// Drawing helpers shared by the area's views. Colours are theme variables
// only; sizes follow style.css (.pr-*, .ci-*, .signin).

type (
	C = layout.Context
	D = layout.Dimensions
)

// txt is how a piece of text is drawn.
type txt struct {
	color  string // theme variable; "" is --fg
	size   unit.Sp
	bold   bool
	mono   bool
	wrap   bool
	italic bool
}

func (a *Area) text(gtx C, s string, t txt) D {
	st := controls.TextStyle{Size: t.size, Mono: t.mono, Wrap: t.wrap, Italic: t.italic}
	if t.color != "" {
		st.Color = a.s.Color(t.color)
	}
	if t.bold {
		st.Weight = font.SemiBold
	}
	return a.kit.Text(gtx, s, st)
}

func (a *Area) muted(gtx C, s string) D { return a.text(gtx, s, txt{color: "--fg-muted", size: 12}) }

// badge is PrBadge.tsx: the kit's light badge in the tone's colour.
func (a *Area) badge(gtx C, b Badge) D {
	var c controls.BadgeColor
	switch b.Tone {
	case ToneOK:
		c = controls.BadgeGreen
	case ToneBad:
		c = controls.BadgeRed
	case TonePending:
		c = controls.BadgeOrange // the kit's indigo is Flint's brand (accent) tint
	case ToneMerged:
		c = controls.BadgeBlue // the kit's purple isn't in Flint's palette
	default:
		c = controls.BadgeGrey
	}
	var w controls.Badge
	return w.Layout(gtx, a.kit, controls.BadgeProps{Text: b.Label, Color: c})
}

// hrow lays children out in a row, vertically centred, gap dp apart.
func hrow(gtx C, gap unit.Dp, children ...layout.FlexChild) D {
	if gap > 0 && len(children) > 1 {
		spaced := make([]layout.FlexChild, 0, 2*len(children)-1)
		for i, c := range children {
			if i > 0 {
				spaced = append(spaced, layout.Rigid(layout.Spacer{Width: gap}.Layout))
			}
			spaced = append(spaced, c)
		}
		children = spaced
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// vcol stacks children, gap dp apart.
func vcol(gtx C, gap unit.Dp, children ...layout.Widget) D {
	fc := make([]layout.FlexChild, 0, 2*len(children))
	for i, w := range children {
		if i > 0 && gap > 0 {
			fc = append(fc, layout.Rigid(layout.Spacer{Height: gap}.Layout))
		}
		fc = append(fc, layout.Rigid(w))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, fc...)
}

func rigid(w layout.Widget) layout.FlexChild { return layout.Rigid(w) }

// grow is a flexible spacer (.spacer).
func grow() layout.FlexChild {
	return layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} })
}

// fill paints r.
func fill(gtx C, c color.NRGBA, r image.Rectangle) {
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// withAlpha is c at alpha a (0..1).
func withAlpha(c color.NRGBA, a float32) color.NRGBA {
	c.A = uint8(float32(c.A) * a)
	return c
}

// boxed draws w inside a 1 dp border with a rounded background (.ci-banner,
// .pr-thread): bg may be transparent.
func boxed(gtx C, border, bg color.NRGBA, pad unit.Dp, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	d := layout.UniformInset(pad).Layout(gtx, w)
	call := m.Stop()
	r := gtx.Dp(6)
	rect := image.Rectangle{Max: d.Size}
	if bg.A > 0 {
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, r).Op(gtx.Ops))
	}
	bw := float32(max(gtx.Dp(1), 1))
	half := int(bw / 2)
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.UniformRRect(rect.Inset(half), r).Path(gtx.Ops), Width: bw}.Op())
	call.Add(gtx.Ops)
	return d
}

// clickRow is a clickable row with a hover background and a context menu.
type clickRow struct {
	click widget.Clickable
	menu  int // a tag for the secondary click
}

// layout draws w as a full-width row; it reports a primary click as
// clicked and a secondary click as menu.
func (r *clickRow) layout(gtx C, a *Area, active bool, w layout.Widget) (d D, clicked, menu bool) {
	clicked = r.click.Clicked(gtx)
	d = r.click.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		d := w(gtx)
		call := m.Stop()
		switch {
		case active:
			fill(gtx, a.s.Color("--bg-active"), image.Rectangle{Max: d.Size})
		case r.click.Hovered():
			fill(gtx, a.s.Color("--bg-hover"), image.Rectangle{Max: d.Size})
		}
		call.Add(gtx.Ops)
		return d
	})
	func() {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		defer clip.Rect(image.Rectangle{Max: d.Size}).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &r.menu)
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &r.menu, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			menu = true
		}
	}
	return d, clicked, menu
}

// button is a kit button kept between frames.
type button struct{ controls.Button }

// layout draws the button and reports a click since the last frame.
func (b *button) layout(gtx C, a *Area, label string, v controls.Variant, disabled bool) (D, bool) {
	clicked := b.Clicked()
	d := b.Layout(gtx, a.kit, controls.ButtonProps{Label: label, Variant: v, Size: controls.SM, Disabled: disabled})
	return d, clicked && !disabled
}

// layoutEnd draws the button with an icon after the label.
func (b *button) layoutEnd(gtx C, a *Area, label, icon string, v controls.Variant) (D, bool) {
	clicked := b.Clicked()
	d := b.Layout(gtx, a.kit, controls.ButtonProps{Label: label, IconEnd: icon, Variant: v, Size: controls.SM})
	return d, clicked
}

// iconButton is a kit icon button kept between frames, with a tooltip.
type iconButton struct{ controls.IconButton }

func (b *iconButton) layout(gtx C, a *Area, icon, tip string, disabled bool) (D, bool) {
	clicked := b.Clicked()
	d := b.Layout(gtx, a.kit, controls.IconButtonProps{Icon: icon, Variant: controls.Ghost, Size: controls.SM, Disabled: disabled})
	if b.Hovered() && tip != "" {
		a.s.Tooltip(tip)
	}
	return d, clicked && !disabled
}

// mark draws a glyph (✓ ✗ ● –) as its icon, size dp, in a theme colour.
func (a *Area) mark(gtx C, glyph, colorVar string, size unit.Dp) D {
	return a.icon(gtx, GlyphIcon(glyph), colorVar, size)
}

// icon draws a widgets/icons icon, size dp, in a theme colour.
func (a *Area) icon(gtx C, name, colorVar string, size unit.Dp) D {
	ic, ok := icons.Get(name)
	if !ok {
		return D{}
	}
	return ic.Layout(gtx, icons.Style{Size: size, Color: a.s.Color(colorVar), Stroke: 2.2})
}

// twisty is the ▸/▾ of a collapsible section.
func (a *Area) twisty(gtx C, open bool) D {
	name := "chevronRight"
	if open {
		name = "chevronDown"
	}
	return a.icon(gtx, name, "--fg-muted", 14)
}

// diffStat is the kit's DiffStat: +added −removed in the git colours.
func (a *Area) diffStat(gtx C, added, removed int) D {
	return hrow(gtx, 4,
		rigid(func(gtx C) D { return a.text(gtx, "+"+itoa(added), txt{color: "--git-added", size: 12, mono: true}) }),
		rigid(func(gtx C) D {
			return a.text(gtx, "−"+itoa(removed), txt{color: "--git-deleted", size: 12, mono: true})
		}),
	)
}

// countBadge is the grey count next to a section title.
func (a *Area) countBadge(gtx C, n int) D {
	return a.badge(gtx, Badge{Label: itoa(n), Tone: ToneMuted})
}

// placeholder is the muted (or error) text of an empty view, wrapped.
func (a *Area) placeholder(gtx C, s string, colorVar string) D {
	if colorVar == "" {
		colorVar = "--fg-muted"
	}
	return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
		return a.text(gtx, s, txt{color: colorVar, wrap: true})
	})
}

// sectionTitle is .pr-section-title: an optional twisty, bold title, extras.
func (a *Area) sectionTitle(gtx C, open *bool, title string, extras ...layout.FlexChild) D {
	kids := []layout.FlexChild{}
	if open != nil {
		kids = append(kids, rigid(func(gtx C) D { return a.twisty(gtx, *open) }))
	}
	if title != "" {
		kids = append(kids, rigid(func(gtx C) D { return a.text(gtx, title, txt{bold: true}) }))
	}
	kids = append(kids, extras...)
	return hrow(gtx, 6, kids...)
}

// separator is a 1 dp line across.
func (a *Area) separator(gtx C) D {
	h := max(gtx.Dp(1), 1)
	fill(gtx, a.s.Color("--border"), image.Rect(0, 0, gtx.Constraints.Max.X, h))
	return D{Size: image.Pt(gtx.Constraints.Max.X, h)}
}

// itoa is strconv.Itoa.
func itoa(n int) string { return strconv.Itoa(n) }

// rectWH is the rectangle w × h at the origin.
func rectWH(w, h int) image.Rectangle { return image.Rect(0, 0, w, h) }

// unitDp converts an int to dp.
func unitDp(v int) unit.Dp { return unit.Dp(v) }
