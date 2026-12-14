package controls

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/op"
)

// BadgeColor is the kit Badge's `color`; the named colours are Flint's status
// palette (ui/css/theme.css: --tint-blue is --info, green --ok, red --danger,
// yellow --warn, orange the accent). The zero value is grey.
type BadgeColor uint8

const (
	BadgeGrey BadgeColor = iota
	BadgeBlue
	BadgeGreen
	BadgeRed
	BadgeYellow
	BadgeOrange
)

// BadgeStyle is the kit Badge's `badgeStyle`. The zero value is BadgeLight.
type BadgeStyle uint8

const (
	// BadgeLight is a 16% tint of the colour with the colour as text ("light").
	BadgeLight BadgeStyle = iota
	// BadgeLightBorder is the same with a border in the colour ("light_border").
	BadgeLightBorder
	// BadgeOutline is the neutral outlined badge ("border_grey").
	BadgeOutline
	// BadgePlain is the solid colour with --bg text ("plain").
	BadgePlain
)

// BadgeProps are what a Badge shows.
type BadgeProps struct {
	Text  string
	Color BadgeColor
	Style BadgeStyle
	// Large is the kit's size="md" (24 dp high, 14 px text); the default is
	// size="sm" (20 dp, 12 px), the one Flint uses.
	Large bool
	// Removable adds a close button inside (the kit's onRemove); Removed
	// reports a click on it.
	Removable bool
	// Pill makes the ends fully round (shape="pill"); the default is the
	// rounded shape with 8 px corners.
	Pill bool
}

// Badge is the kit's Badge / a pill: short text in a tinted rounded box. Keep
// it between frames only when Removable.
type Badge struct {
	remove  press
	removed bool
}

// Removed reports whether the close button was activated since the last call.
func (b *Badge) Removed() bool {
	r := b.removed
	b.removed = false
	return r
}

// badgeBase resolves a badge colour to the theme's colour; grey is --fg-muted.
func (k *Kit) badgeBase(c BadgeColor) color.NRGBA {
	switch c {
	case BadgeBlue:
		return k.C("--info")
	case BadgeGreen:
		return k.C("--ok")
	case BadgeRed:
		return k.C("--danger")
	case BadgeYellow:
		return k.C("--warn")
	case BadgeOrange:
		return k.C("--accent")
	}
	return k.C("--fg-muted")
}

// Layout draws the badge at the current origin.
func (b *Badge) Layout(gtx C, k *Kit, p BadgeProps) D {
	if p.Removable {
		b.remove.update(gtx, b, true)
		if b.remove.clicked() {
			b.removed = true
		}
	}
	h, padX, size := gtx.Dp(20), gtx.Dp(8), 12
	if p.Large {
		h, padX, size = gtx.Dp(24), gtx.Dp(10), 14
	}
	base := k.badgeBase(p.Color)
	var bg, border, fg color.NRGBA
	switch p.Style {
	case BadgeLightBorder:
		bg, fg = alpha(base, 0.16), base
		border = alpha(base, 0.45)
	case BadgeOutline:
		fg, border = k.C("--fg-muted"), k.C("--border")
	case BadgePlain:
		bg, fg = base, k.C("--bg")
		if p.Color == BadgeOrange {
			fg = k.C("--accent-fg")
		}
	default:
		bg, fg = alpha(base, 0.16), base
		if p.Color == BadgeGrey {
			bg = alpha(base, 0.14)
		}
	}
	ts := TextStyle{Size: unitSp(size), Weight: font.SemiBold, Color: fg}
	tw := k.TextWidth(gtx, p.Text, ts)
	closeW, tail := 0, padX
	if p.Removable {
		closeW, tail = h-gtx.Dp(4), gtx.Dp(2)
	}
	extra := 0
	if p.Removable {
		extra = gtx.Dp(2) + closeW
	}
	w := min(padX+tw+extra+tail, gtx.Constraints.Max.X)
	tw = max(w-padX-extra-tail, 0)
	box := image.Rect(0, 0, w, h)
	rad := min(gtx.Dp(radiusMD), h/2)
	if p.Pill {
		rad = h / 2
	}
	surface(gtx, box, rad, bg, border)
	// The text, centred in the space before the close button.
	textBox := image.Rect(padX, 0, padX+tw, h)
	st := op.Offset(textBox.Min).Push(gtx.Ops)
	center(gtx, textBox.Size(), func(gtx C) D { return k.Text(gtx, p.Text, ts) })
	st.Pop()
	if p.Removable {
		cb := image.Rect(w-closeW-gtx.Dp(2), gtx.Dp(2), w-gtx.Dp(2), h-gtx.Dp(2))
		c := fg
		if b.remove.hovered() {
			fillRR(gtx, alpha(fg, 0.2), cb, cb.Dx()/2)
		}
		if b.remove.ringVisible() {
			k.focusHalo(gtx, cb, cb.Dx()/2, false)
		}
		st := op.Offset(cb.Min).Push(gtx.Ops)
		center(gtx, cb.Size(), func(gtx C) D { return iconsLayout(gtx, "close", 10, c, 2.4) })
		st.Pop()
		b.remove.add(gtx, b, cb, true)
	}
	return D{Size: box.Size()}
}
