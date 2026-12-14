package markdown

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"

	"flint/nativeui/theme"
)

const (
	bannerText   = "Remote images are blocked so the file can't track you."
	bannerButton = "Load remote images"
)

// layoutBanner draws the notice above the content when remote images are
// blocked (.preview-remote-bar in MarkdownPreview.tsx), with its button.
func (v *View) layoutBanner(gtx layout.Context, th *theme.Theme, sh *text.Shaper) {
	ops := gtx.Ops
	dp := v.dp
	h := v.bannerH
	w := v.size.X
	for {
		e, ok := v.banner.Update(gtx.Source)
		if !ok {
			break
		}
		if e.Kind == gesture.KindClick {
			v.LoadRemote()
		}
	}
	fillRect(ops, th.Color("--bg-raised"), image.Rect(0, 0, w, h))
	fillRect(ops, th.Color("--border"), image.Rect(0, h-max(1, int(dp)), w, h))
	px := v.sc.baseLine / lineMulOf(v.opt.Compact) * 0.93
	sc := v.shapes
	msg := sc.shape(fontKey{}, px, bannerText)
	base := float32(h)/2 + (msg.asc-msg.dsc)/2
	drawShaped(ops, sh, msg, float32(rnd(12*dp)), float32(rnd(base)), th.Color("--fg-muted"))

	btn := sc.shape(fontKey{}, px, bannerButton)
	bw := int(btn.w + 20*dp)
	bh := int(px + 10*dp)
	bx := rnd(12*dp+msg.w) + int(12*dp)
	by := (h - bh) / 2
	r := image.Rect(bx, by, bx+bw, by+bh)
	if v.banner.Hovered() {
		fillRR(ops, th.Color("--bg-hover"), r, rnd(4*dp), rnd(4*dp), rnd(4*dp), rnd(4*dp))
	}
	drawShaped(ops, sh, btn, float32(bx)+10*dp, float32(rnd(float32(by)+float32(bh)/2+(btn.asc-btn.dsc)/2)), th.Color("--fg"))
	st := clip.Rect(r).Push(ops)
	pointer.CursorPointer.Add(ops)
	v.banner.Add(ops)
	st.Pop()
}

func drawShaped(ops *op.Ops, sh *text.Shaper, s *shaped, x, base float32, c color.NRGBA) {
	if len(s.glyphs) == 0 {
		return
	}
	t := op.Affine(f32.AffineId().Offset(f32.Pt(x, base))).Push(ops)
	st := clip.Outline{Path: sh.Shape(s.glyphs)}.Op().Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	st.Pop()
	t.Pop()
}
