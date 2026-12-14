package controls

import (
	"image"
	"image/color"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// Tooltip shows a hint over a widget after the pointer rests on it, like the
// kit's Tooltip/TooltipContent: a dark rounded box (--neutral-dark-content, a
// fixed #25272A in both themes) with white 12 px medium text, 16 x 8 padding,
// at most 240 dp wide, 8 dp above the widget with a small arrow, and an
// optional shortcut key cap. Keep it between frames, one per anchor.
type Tooltip struct {
	// Delay is how long the pointer rests before the tip shows; 500 ms by default.
	Delay time.Duration

	hover   gesture.Hover
	since   time.Time
	inside  bool
	pressed bool
}

// TooltipProps are what a tooltip says.
type TooltipProps struct {
	Text string
	// Shortcut is a key cap shown after the text ("⌘K").
	Shortcut string
	// Below puts the tip under the widget; by default it is above (side="top").
	Below bool
	// Force shows the tip regardless of the pointer (for a screenshot or a test).
	Force bool
}

var tooltipBG = color.NRGBA{R: 0x25, G: 0x27, B: 0x2a, A: 0xff}

// Layout lays w out and, while the pointer rests on it, draws the tip.
func (t *Tooltip) Layout(gtx C, k *Kit, p TooltipProps, w layout.Widget) D {
	rec := op.Record(gtx.Ops)
	d := w(gtx)
	call := rec.Stop()
	box := image.Rectangle{Max: d.Size}

	was := t.inside
	t.inside = t.hover.Update(gtx.Source)
	if t.inside && !was {
		t.since = gtx.Now
	}
	for { // any press on the widget closes the tip until the pointer leaves
		e, ok := gtx.Event(pointer.Filter{Target: t, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := e.(pointer.Event); ok {
			t.pressed = true
		}
	}
	if !t.inside {
		t.pressed = false
	}

	call.Add(gtx.Ops)
	func() {
		// Watch the pointer without taking it from the widget.
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		defer clip.Rect(box).Push(gtx.Ops).Pop()
		t.hover.Add(gtx.Ops)
		pointerTag(gtx, t)
	}()

	if p.Text == "" {
		return d
	}
	delay := t.Delay
	if delay == 0 {
		delay = 500 * time.Millisecond
	}
	show := p.Force
	if t.inside && !t.pressed {
		if wait := t.since.Add(delay).Sub(gtx.Now); wait > 0 && !gtx.Now.IsZero() {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(wait)})
		} else {
			show = true
		}
	}
	if show {
		k.tooltipPopup(gtx, box, p)
	}
	return d
}

// pointerTag registers tag as a pointer target in the current clip.
func pointerTag(gtx C, tag any) { eventOp(gtx, tag) }

func (k *Kit) tooltipPopup(gtx C, anchor image.Rectangle, p TooltipProps) {
	ts := TextStyle{Size: 12, Weight: font.Medium, Color: white, Wrap: true}
	padX, padY := gtx.Dp(16), gtx.Dp(8)
	maxW := gtx.Dp(240)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(maxW-2*padX, 1<<20)}
	// Measure text and shortcut.
	rec := op.Record(gtx.Ops)
	td := k.Text(g, p.Text, ts)
	textCall := rec.Stop()
	kw, kh := 0, 0
	var keyCall op.CallOp
	if p.Shortcut != "" {
		rec := op.Record(gtx.Ops)
		kd := k.Kbd(gtx, p.Shortcut, KbdProps{OnDark: true})
		keyCall = rec.Stop()
		kw, kh = kd.Size.X, kd.Size.Y
	}
	gapK := 0
	if kw > 0 {
		gapK = gtx.Dp(8)
	}
	contentH := max(td.Size.Y, kh)
	size := image.Pt(padX+td.Size.X+gapK+kw+padX, padY+contentH+padY)
	if kh > 0 {
		size.Y = max(size.Y-gtx.Dp(1), contentH+2*gtx.Dp(7))
	}
	arrowH, arrowW, off := gtx.Dp(5), gtx.Dp(10), gtx.Dp(8)
	cx := anchor.Min.X + anchor.Dx()/2
	pos := image.Pt(cx-size.X/2, anchor.Min.Y-off-size.Y)
	if p.Below {
		pos.Y = anchor.Max.Y + off
	}
	overlay(gtx, image.Pt(0, 0), func(gtx C) D {
		// Soft shadow, then the box.
		r := image.Rectangle{Min: pos, Max: pos.Add(size)}
		rad := gtx.Dp(radiusMD)
		shadow(gtx, r, rad, 0.35)
		fillRR(gtx, tooltipBG, r, rad)
		// The arrow points at the widget.
		ax := min(max(cx, r.Min.X+rad+arrowW/2), r.Max.X-rad-arrowW/2)
		var path clip.Path
		path.Begin(gtx.Ops)
		if p.Below {
			path.MoveTo(f32.Pt(float32(ax-arrowW/2), float32(r.Min.Y)))
			path.LineTo(f32.Pt(float32(ax+arrowW/2), float32(r.Min.Y)))
			path.LineTo(f32.Pt(float32(ax), float32(r.Min.Y-arrowH)))
		} else {
			path.MoveTo(f32.Pt(float32(ax-arrowW/2), float32(r.Max.Y)))
			path.LineTo(f32.Pt(float32(ax+arrowW/2), float32(r.Max.Y)))
			path.LineTo(f32.Pt(float32(ax), float32(r.Max.Y+arrowH)))
		}
		path.Close()
		func() {
			defer clip.Outline{Path: path.End()}.Op().Push(gtx.Ops).Pop()
			paint.ColorOp{Color: tooltipBG}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
		}()
		st := op.Offset(image.Pt(r.Min.X+padX, r.Min.Y+(size.Y-td.Size.Y)/2)).Push(gtx.Ops)
		textCall.Add(gtx.Ops)
		st.Pop()
		if kw > 0 {
			st := op.Offset(image.Pt(r.Min.X+padX+td.Size.X+gapK, r.Min.Y+(size.Y-kh)/2)).Push(gtx.Ops)
			keyCall.Add(gtx.Ops)
			st.Pop()
		}
		return D{Size: size}
	})
}

// shadow draws a soft drop shadow under r: a few translucent rounded boxes.
func shadow(gtx C, r image.Rectangle, radius int, strength float32) {
	for _, s := range []struct {
		grow, dy int
		a        float32
	}{{6, 5, 0.10}, {4, 3, 0.14}, {2, 2, 0.2}} {
		grow, dy := gtx.Dp(unit.Dp(s.grow)), gtx.Dp(unit.Dp(s.dy))
		fillRR(gtx, color.NRGBA{A: uint8(255 * s.a * strength)}, r.Inset(-grow).Add(image.Pt(0, dy)), radius+grow)
	}
}
