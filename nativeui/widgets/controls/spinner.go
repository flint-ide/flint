package controls

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/unit"
)

// spinPeriod is the time of one turn (Tailwind's animate-spin: 1 s).
const spinPeriod = time.Second

// SpinAngle is the rotation in radians of a spinner at time t.
func SpinAngle(t time.Time) float32 {
	ns := t.UnixNano() % int64(spinPeriod)
	return float32(ns) / float32(spinPeriod) * 2 * math.Pi
}

// spinnerGlyph draws the kit's spinner icon (Lucide loader-circle) turning,
// and asks for the next frame.
func (k *Kit) spinnerGlyph(gtx C, size unit.Dp, c color.NRGBA) D {
	px := gtx.Dp(size)
	half := float32(px) / 2
	tr := op.Affine(f32.Affine2D{}.Rotate(f32.Pt(half, half), SpinAngle(gtx.Now))).Push(gtx.Ops)
	k.Icon(gtx, "spinner", size, c)
	tr.Pop()
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
	return D{Size: image.Pt(px, px)}
}

// Spinner is the kit's Spinner: the loader icon in --fg-muted turning once a
// second ("size-4 animate-spin text-muted-foreground").
type Spinner struct{}

// Layout draws a spinner of size dp (16 by default) and keeps the frames coming.
func (Spinner) Layout(gtx C, k *Kit, size unit.Dp) D {
	if size == 0 {
		size = 16
	}
	return k.spinnerGlyph(gtx, size, k.C("--fg-muted"))
}
