package controls

import (
	"gioui.org/text"
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
)

// EmptyVariant is the kit EmptyState's `variant`. The zero value is Dashed,
// the kit's default.
type EmptyVariant uint8

const (
	// EmptyDashed has a dashed border ("dashed").
	EmptyDashed EmptyVariant = iota
	// EmptyDefault has no frame ("default"; Flint's panels use it).
	EmptyDefault
	// EmptyOutline has a solid border ("outline").
	EmptyOutline
	// EmptyBackground is a filled box ("background").
	EmptyBackground
)

// EmptyProps are what an empty state shows.
type EmptyProps struct {
	// Icon is an icon name (a 48 dp round --bg-hover tile with a 24 dp icon).
	Icon string
	// Title (14 px semibold) and Description (14 px, secondary colour).
	Title, Description string
	// Action is drawn under the text, e.g. a Button.
	Action  layout.Widget
	Variant EmptyVariant
}

// Empty draws the kit's EmptyState: centred content with 40 dp padding and
// 12 dp between its parts, in the width it is given (it is as tall as its
// content).
func (k *Kit) Empty(gtx C, p EmptyProps) D {
	pad, gap := gtx.Dp(40), gtx.Dp(12)
	w := gtx.Constraints.Max.X
	inner := max(w-2*pad, 0)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(inner, 1<<20)}

	type item struct {
		call op.CallOp
		size image.Point
	}
	var items []item
	add := func(w layout.Widget) {
		rec := op.Record(gtx.Ops)
		d := w(g)
		items = append(items, item{rec.Stop(), d.Size})
	}
	if p.Icon != "" {
		add(func(gtx C) D {
			side := gtx.Dp(48)
			fillRR(gtx, k.C("--bg-hover"), image.Rect(0, 0, side, side), side/2)
			center(gtx, image.Pt(side, side), func(gtx C) D {
				return k.Icon(gtx, p.Icon, 24, mix(k.C("--fg"), k.C("--fg-muted"), 0.28))
			})
			return D{Size: image.Pt(side, side)}
		})
	}
	if p.Title != "" || p.Description != "" {
		add(func(gtx C) D {
			y, wd := 0, 0
			// Both texts are laid out in the width of the wider one, so
			// their centring lines up.
			tw := 0
			if p.Title != "" {
				tw = k.TextWidth(gtx, p.Title, TextStyle{Size: 14, Weight: font.SemiBold})
			}
			if p.Description != "" {
				tw = max(tw, k.TextWidth(gtx, p.Description, TextStyle{Size: 14}))
			}
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, tw+1)
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			var calls []op.CallOp
			var offs []int
			if p.Title != "" {
				rec := op.Record(gtx.Ops)
				d := k.Text(gtx, p.Title, TextStyle{Size: 14, Weight: font.SemiBold, Wrap: true, Align: text.Middle})
				calls, offs = append(calls, rec.Stop()), append(offs, y)
				y += d.Size.Y
				wd = max(wd, d.Size.X)
			}
			if p.Description != "" {
				if p.Title != "" {
					y += gtx.Dp(4)
				}
				rec := op.Record(gtx.Ops)
				d := k.Text(gtx, p.Description, TextStyle{Size: 14, Wrap: true, Align: text.Middle, Color: mix(k.C("--fg"), k.C("--fg-muted"), 0.28)})
				calls, offs = append(calls, rec.Stop()), append(offs, y)
				y += d.Size.Y
				wd = max(wd, d.Size.X)
			}
			for i, c := range calls {
				st := op.Offset(image.Pt(0, offs[i])).Push(gtx.Ops)
				c.Add(gtx.Ops)
				st.Pop()
			}
			wd = max(wd, gtx.Constraints.Max.X)
			return D{Size: image.Pt(wd, y)}
		})
	}
	if p.Action != nil {
		// A button is one line of a fixed height: wider than the padded
		// width, it runs into the padding, centred, instead of being cut.
		g.Constraints.Max.X = w
		add(p.Action)
	}
	h := 2 * pad
	for i, it := range items {
		if i > 0 {
			h += gap
		}
		h += it.size.Y
	}
	box := image.Rect(0, 0, w, h)
	rad := gtx.Dp(12)
	switch p.Variant {
	case EmptyOutline:
		surface(gtx, box, rad, k.C("--bg-raised"), k.C("--border"))
	case EmptyBackground:
		fillRR(gtx, alpha(k.C("--bg-hover"), 0.6), box, rad)
	case EmptyDashed:
		fillRR(gtx, k.C("--bg-raised"), box, rad)
		dashedRect(gtx, box, k.C("--border"))
	default:
		fillRR(gtx, k.C("--bg-raised"), box, rad)
	}
	y := pad
	for i, it := range items {
		if i > 0 {
			y += gap
		}
		st := op.Offset(image.Pt((w-it.size.X)/2, y)).Push(gtx.Ops)
		it.call.Add(gtx.Ops)
		st.Pop()
		y += it.size.Y
	}
	return D{Size: box.Size()}
}

// dashedRect draws a 1 px dashed border (4 on, 3 off) along the edges of r.
func dashedRect(gtx C, r image.Rectangle, c color.NRGBA) {
	t := max(gtx.Dp(1), 1)
	on, off := gtx.Dp(4), gtx.Dp(3)
	for x := r.Min.X; x < r.Max.X; x += on + off {
		e := min(x+on, r.Max.X)
		fillRect(gtx, c, image.Rect(x, r.Min.Y, e, r.Min.Y+t))
		fillRect(gtx, c, image.Rect(x, r.Max.Y-t, e, r.Max.Y))
	}
	for y := r.Min.Y; y < r.Max.Y; y += on + off {
		e := min(y+on, r.Max.Y)
		fillRect(gtx, c, image.Rect(r.Min.X, y, r.Min.X+t, e))
		fillRect(gtx, c, image.Rect(r.Max.X-t, y, r.Max.X, e))
	}
}
