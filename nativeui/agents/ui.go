package agents

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Drawing helpers the area's views share. Colours are theme variables only.

type (
	// C is Gio's layout context.
	C = layout.Context
	// D is Gio's layout dimensions.
	D = layout.Dimensions
)

// text draws one line (or wrapped text) in a theme colour.
func (a *Area) text(gtx C, s, colorVar string, st controls.TextStyle) D {
	if colorVar != "" {
		st.Color = a.kit.C(colorVar)
	}
	return a.kit.Text(gtx, s, st)
}

func (a *Area) muted(gtx C, s string) D {
	return a.text(gtx, s, "--fg-muted", controls.TextStyle{Size: 12})
}

func (a *Area) wrapped(gtx C, s, colorVar string, size unit.Sp) D {
	return a.text(gtx, s, colorVar, controls.TextStyle{Size: size, Wrap: true})
}

func (a *Area) bold(gtx C, s string) D {
	return a.text(gtx, s, "--fg", controls.TextStyle{Weight: font.SemiBold})
}

// column lays widgets out top to bottom with gap dp between them; nil
// widgets are skipped.
func column(gtx C, gap unit.Dp, ws ...layout.Widget) D {
	var children []layout.FlexChild
	for _, w := range ws {
		if w == nil {
			continue
		}
		if len(children) > 0 && gap > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Height: gap}.Layout))
		}
		children = append(children, layout.Rigid(w))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// row lays widgets out left to right, vertically centred, gap dp apart.
func row(gtx C, gap unit.Dp, ws ...layout.Widget) D {
	var children []layout.FlexChild
	for _, w := range ws {
		if w == nil {
			continue
		}
		if len(children) > 0 && gap > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: gap}.Layout))
		}
		children = append(children, layout.Rigid(w))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// spread puts left at the start and right at the end of the width.
func spread(gtx C, left, right layout.Widget) D {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, left),
		layout.Rigid(right))
}

// box draws w with padding on a rounded rectangle; bg or border may be
// zero.
func box(gtx C, bg, border color.NRGBA, pad unit.Dp, w layout.Widget) D {
	m := shell.Record(gtx, func(gtx C) D { return layout.UniformInset(pad).Layout(gtx, w) })
	r := image.Rectangle{Max: m.Dims.Size}
	rr := gtx.Dp(6)
	if bg.A > 0 {
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(r, rr).Op(gtx.Ops))
	}
	if border.A > 0 {
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.UniformRRect(r, rr).Path(gtx.Ops), Width: 1}.Op())
	}
	m.Call.Add(gtx.Ops)
	return m.Dims
}

// fullWidth makes w take the whole width it is given.
func fullWidth(gtx C, w layout.Widget) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return w(gtx)
}

// clickable makes w a click target with a hover background.
func (a *Area) clickable(gtx C, c *widget.Clickable, w layout.Widget) D {
	return c.Layout(gtx, func(gtx C) D {
		m := shell.Record(gtx, w)
		if c.Hovered() {
			shell.Fill(gtx, a.kit.C("--bg-hover"), image.Rectangle{Max: m.Dims.Size})
			pointer.CursorPointer.Add(gtx.Ops)
		}
		m.Call.Add(gtx.Ops)
		return m.Dims
	})
}

// badgeColor is the colour of a task or agent state, as the web UI's
// TaskStateBadge (components/tasks/badges.tsx). The kit has no indigo:
// "waiting" uses the accent (orange) here.
func badgeColor(state string) controls.BadgeColor {
	switch state {
	case "queued", "interrupted":
		return controls.BadgeYellow
	case "working":
		return controls.BadgeBlue
	case "waiting":
		return controls.BadgeOrange
	case "finished":
		return controls.BadgeGreen
	case "failed", "stale":
		return controls.BadgeRed
	}
	return controls.BadgeGrey
}

// stateBadge draws a state badge with a tooltip.
func (a *Area) stateBadge(gtx C, tip *controls.Tooltip, state, label, hint string) D {
	return tip.Layout(gtx, a.kit, controls.TooltipProps{Text: hint}, func(gtx C) D {
		var b controls.Badge
		return b.Layout(gtx, a.kit, controls.BadgeProps{Text: label, Color: badgeColor(state)})
	})
}

// header is a panel's title row with actions at its end (PanelHeader).
func (a *Area) header(gtx C, title string, actions layout.Widget) D {
	return layout.Inset{Left: 12, Right: 8, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		gtx.Constraints.Min.Y = gtx.Dp(24)
		if actions == nil {
			actions = func(C) D { return D{} }
		}
		return spread(gtx, func(gtx C) D {
			return a.text(gtx, title, "--fg-muted", controls.TextStyle{Size: 11, Weight: font.SemiBold})
		}, actions)
	})
}

// buttons is a pool of buttons kept between frames, one per key.
type buttons map[string]*controls.Button

func (b buttons) get(k string) *controls.Button {
	if x := b[k]; x != nil {
		return x
	}
	x := &controls.Button{}
	b[k] = x
	return x
}

type clicks map[string]*widget.Clickable

func (c clicks) get(k string) *widget.Clickable {
	if x := c[k]; x != nil {
		return x
	}
	x := &widget.Clickable{}
	c[k] = x
	return x
}

type tips map[string]*controls.Tooltip

func (t tips) get(k string) *controls.Tooltip {
	if x := t[k]; x != nil {
		return x
	}
	x := &controls.Tooltip{}
	t[k] = x
	return x
}

// btn draws a small ghost button and reports a click.
func (a *Area) btn(gtx C, b *controls.Button, label string, v controls.Variant, disabled bool) (D, bool) {
	d := b.Layout(gtx, a.kit, controls.ButtonProps{Label: label, Variant: v, Size: controls.SM, Disabled: disabled})
	clicked := b.Clicked() && !disabled
	if clicked {
		gtx.Execute(op.InvalidateCmd{})
	}
	return d, clicked
}

func opOffset(gtx C, p image.Point) op.TransformStack { return op.Offset(p).Push(gtx.Ops) }
