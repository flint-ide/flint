package controls

import (
	"gioui.org/io/key"
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// Variant is a button's look (the kit's Button/IconButton `variant`). The
// zero value is Primary, the kit's default.
type Variant uint8

const (
	// Primary is the filled accent button (variant "primary").
	Primary Variant = iota
	// Plain is the raised, bordered button ("plain": --card, --border-control).
	Plain
	// Ghost has no surface until hovered ("ghost").
	Ghost
	// Danger is the destructive button ("destructive": --destructive, which
	// Flint's theme.css maps to --git-deleted).
	Danger
	// Link is text in the accent colour with an underline on hover ("link").
	Link
	// Tint is the accent tint ("tint": --brand-tint, the selected look of a segment).
	Tint
)

// Size is a control's height class. The zero value is MD, the kit's default.
// Heights are the kit's density tokens (compact): Button sm 32, md 36, lg 40;
// Input --field-sm 32, md 36, lg 40.
type Size uint8

const (
	// MD is 36 dp high.
	MD Size = iota
	// SM is 32 dp high; Flint uses it in toolbars and forms (size="sm").
	SM
	// LG is 40 dp high.
	LG
)

// Height of a control of this size in dp.
func (s Size) Height() unit.Dp {
	switch s {
	case SM:
		return 32
	case LG:
		return 40
	}
	return 36
}

// padX is the horizontal padding of a button (--control-px-sm/md/lg: 12, 14, 16).
func (s Size) padX() unit.Dp {
	switch s {
	case SM:
		return 12
	case LG:
		return 16
	}
	return 14
}

// iconSize is the icon size inside a button: 16 for sm and md, 20 for lg
// (`[&_svg:not([class*='size-'])]:size-4`, size-5 for lg).
func (s Size) iconSize() unit.Dp {
	if s == LG {
		return 20
	}
	return 16
}

// ButtonProps are what a Button shows.
type ButtonProps struct {
	Label string
	// Icon and IconEnd are icon names (widgets/icons) before and after the label.
	Icon, IconEnd string
	Variant       Variant
	Size          Size
	Disabled      bool
	// Pending shows a spinner instead of Icon and ignores clicks (the kit's
	// pending / phase="pending").
	Pending bool
	// Block makes the button as wide as the space it is given.
	Block bool
	// Tooltip, if set, shows over the button while the pointer rests on it
	// (the kit's Tooltip around a button).
	Tooltip TooltipProps
}

// Button is a push button. Keep it between frames; Clicked reports a click
// (pointer, Enter or Space).
type Button struct {
	press press
	tip   Tooltip
}

// Clicked reports whether the button was activated (pointer, Enter or Space)
// in a Layout since the last call; each activation is reported once.
func (b *Button) Clicked() bool { return b.press.clicked() }

// ClickedWith is Clicked with the modifiers held for the activation: a
// ⌥-click (key.ModAlt) is the web UI's e.altKey, which sends an agent
// request right away.
func (b *Button) ClickedWith() (key.Modifiers, bool) { return b.press.clickedWith() }

// Focus gives the button the keyboard focus.
func (b *Button) Focus(gtx C) { focus(gtx, b) }

// Hovered reports whether the pointer is over the button.
func (b *Button) Hovered() bool { return b.press.hovered() }

// Focused reports whether the button has the keyboard focus.
func (b *Button) Focused() bool { return b.press.focused }

// buttonColors are the resolved colours of one state of a variant.
type buttonColors struct{ bg, border, fg color.NRGBA }

// variantColors gives the colours of a variant: state 0 rest, 1 hovered, 2 pressed.
// From the compiled classes of the kit's buttonVariants (@wunderui/react):
// plain "bg-card border-border-control text-foreground hover:bg-bg-page
// active:bg-bg-subtle", primary "bg-primary hover:bg-(--brand-700)
// active:bg-(--brand-800)", ghost "bg-transparent hover:bg-bg-page
// active:bg-bg-subtle", destructive "bg-destructive hover:bg-(--red-800)".
// --bg-page is Flint's --bg, --bg-subtle is --bg-active, --card is
// --bg-raised, --border-control is --border (ui/css/theme.css); --brand-700
// and 800 (fixed amber steps) are the accent darkened by 12% and 22%.
func (k *Kit) variantColors(v Variant, state int) buttonColors {
	transparent := color.NRGBA{}
	pick := func(rest, hover, press color.NRGBA) color.NRGBA {
		return [3]color.NRGBA{rest, hover, press}[state]
	}
	switch v {
	case Plain:
		return buttonColors{
			bg:     pick(k.C("--bg-raised"), k.C("--bg"), k.C("--bg-active")),
			border: k.C("--border"), fg: k.C("--fg"),
		}
	case Ghost:
		return buttonColors{bg: pick(transparent, k.C("--bg"), k.C("--bg-active")), fg: k.C("--fg")}
	case Danger:
		d := k.C("--git-deleted")
		bg := pick(d, mix(d, black, 0.18), mix(d, black, 0.3))
		return buttonColors{bg: bg, border: bg, fg: white}
	case Link:
		a := k.C("--accent")
		return buttonColors{fg: pick(a, mix(a, k.C("--fg"), 0.2), mix(a, k.C("--fg"), 0.35))}
	case Tint:
		a := k.C("--accent")
		return buttonColors{bg: alpha(a, 0.16), fg: a}
	}
	a := k.C("--accent")
	bg := pick(a, mix(a, black, 0.12), mix(a, black, 0.22))
	return buttonColors{bg: bg, border: bg, fg: k.C("--accent-fg")}
}

// Layout draws the button at the current origin.
func (b *Button) Layout(gtx C, k *Kit, p ButtonProps) D {
	if p.Tooltip.Text == "" {
		return b.layout(gtx, k, p)
	}
	return b.tip.Layout(gtx, k, p.Tooltip, func(gtx C) D { return b.layout(gtx, k, p) })
}

func (b *Button) layout(gtx C, k *Kit, p ButtonProps) D {
	enabled := !p.Disabled
	b.press.update(gtx, b, enabled && !p.Pending)
	h := gtx.Dp(p.Size.Height())
	padX := gtx.Dp(p.Size.padX())
	if p.Variant == Link {
		padX = 0
	}
	state := 0
	switch {
	case !enabled:
	case b.press.pressed():
		state = 2
	case b.press.hovered():
		state = 1
	}
	col := k.variantColors(p.Variant, state)
	col.bg, col.border, col.fg = dimIf(col.bg, !enabled), dimIf(col.border, !enabled), dimIf(col.fg, !enabled)

	icon := unit.Dp(p.Size.iconSize())
	iconPx := gtx.Dp(icon)
	gap := gtx.Dp(8)
	ts := TextStyle{Size: 14, Weight: font.Medium, Color: col.fg}

	// Measure the content.
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, h)}
	labelW := 0
	if p.Label != "" {
		labelW = k.TextWidth(gtx, p.Label, ts)
	}
	lead := p.Icon != "" || p.Pending
	cw := labelW
	if lead {
		cw += iconPx
		if labelW > 0 {
			cw += gap
		}
	}
	if p.IconEnd != "" {
		cw += iconPx
		if labelW > 0 || lead {
			cw += gap
		}
	}
	w := cw + 2*padX
	if p.Block {
		w = gtx.Constraints.Max.X
	}
	w = max(min(w, gtx.Constraints.Max.X), gtx.Constraints.Min.X)
	box := image.Rect(0, 0, w, h)
	rad := gtx.Dp(radiusMD)

	if b.press.ringVisible() {
		k.focusHalo(gtx, box, rad, p.Variant == Danger)
	}
	if p.Variant != Link {
		border := col.border
		if b.press.ringVisible() {
			border = k.C("--accent")
		}
		surface(gtx, box, rad, col.bg, border)
	}

	// Content, centred.
	x := (w - cw) / 2
	if p.Block || cw > w-2*padX {
		x = max(padX, (w-cw)/2)
	}
	place := func(w layout.Widget, width int) {
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(max(width, 0), h)}
		center(g, image.Pt(width, h), w)
		st.Pop()
		x += width
	}
	if lead {
		if p.Pending {
			place(func(gtx C) D { return k.spinnerGlyph(gtx, icon, col.fg) }, iconPx)
		} else {
			place(func(gtx C) D { return k.Icon(gtx, p.Icon, icon, col.fg) }, iconPx)
		}
		if labelW > 0 {
			x += gap
		}
	}
	if p.Label != "" {
		avail := w - 2*padX - (cw - labelW)
		lw := min(labelW, max(avail, 0))
		place(func(gtx C) D { return k.Text(gtx, p.Label, ts) }, lw)
		if p.Variant == Link && state > 0 {
			ly := h/2 + gtx.Dp(8)
			fillRect(gtx, col.fg, image.Rect(x-lw, ly, x, ly+max(gtx.Dp(1), 1)))
		}
	}
	if p.IconEnd != "" {
		if labelW > 0 || lead {
			x += gap
		}
		place(func(gtx C) D { return k.Icon(gtx, p.IconEnd, icon, col.fg) }, iconPx)
	}
	b.press.add(gtx, b, box, enabled && !p.Pending)
	return D{Size: box.Size()}
}

// IconButtonProps are what an IconButton shows.
type IconButtonProps struct {
	// Icon is the icon name (widgets/icons).
	Icon     string
	Variant  Variant
	Size     Size
	Disabled bool
	Pending  bool
	// Active draws the button as pressed in (the kit's data-expanded / an
	// open panel's button stays lit).
	Active bool
	// Round makes it a circle (shape="circle").
	Round bool
	// Tooltip, if set, shows over the button while the pointer rests on it.
	Tooltip TooltipProps
}

// IconButton is a square button with an icon only (kit IconButton: sm 32 with a
// 16 px icon, md 36 with 18, lg 40 with 20). Give it a Tooltip: it has no label.
type IconButton struct {
	press press
	tip   Tooltip
}

// Clicked reports whether the button was activated in a Layout since the last
// call; each activation is reported once.
func (b *IconButton) Clicked() bool { return b.press.clicked() }

// ClickedWith is Clicked with the modifiers held for the activation.
func (b *IconButton) ClickedWith() (key.Modifiers, bool) { return b.press.clickedWith() }

// Focus gives the button the keyboard focus.
func (b *IconButton) Focus(gtx C) { focus(gtx, b) }

// Hovered reports whether the pointer is over the button.
func (b *IconButton) Hovered() bool { return b.press.hovered() }

// Layout draws the button at the current origin.
func (b *IconButton) Layout(gtx C, k *Kit, p IconButtonProps) D {
	if p.Tooltip.Text == "" {
		return b.layout(gtx, k, p)
	}
	return b.tip.Layout(gtx, k, p.Tooltip, func(gtx C) D { return b.layout(gtx, k, p) })
}

func (b *IconButton) layout(gtx C, k *Kit, p IconButtonProps) D {
	enabled := !p.Disabled
	b.press.update(gtx, b, enabled && !p.Pending)
	side := gtx.Dp(p.Size.Height())
	icon := unit.Dp(16)
	switch p.Size {
	case MD:
		icon = 18
	case LG:
		icon = 20
	}
	state := 0
	switch {
	case !enabled:
	case b.press.pressed():
		state = 2
	case b.press.hovered() || p.Active:
		state = 1
	}
	if p.Active && !b.press.pressed() {
		state = 2
	}
	col := k.variantColors(p.Variant, state)
	col.bg, col.border, col.fg = dimIf(col.bg, !enabled), dimIf(col.border, !enabled), dimIf(col.fg, !enabled)
	box := image.Rect(0, 0, side, side)
	rad := gtx.Dp(radiusMD)
	if p.Round {
		rad = side / 2
	}
	if b.press.ringVisible() {
		k.focusHalo(gtx, box, rad, p.Variant == Danger)
		col.border = k.C("--accent")
	}
	surface(gtx, box, rad, col.bg, col.border)
	center(gtx, box.Size(), func(gtx C) D {
		if p.Pending {
			return k.spinnerGlyph(gtx, icon, col.fg)
		}
		return k.Icon(gtx, p.Icon, icon, col.fg)
	})
	b.press.add(gtx, b, box, enabled && !p.Pending)
	return D{Size: box.Size()}
}
