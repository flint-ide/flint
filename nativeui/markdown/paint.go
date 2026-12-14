package markdown

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"

	"flint/nativeui/theme"
)

func fillRect(ops *op.Ops, c color.NRGBA, r image.Rectangle) {
	if r.Empty() {
		return
	}
	defer clip.Rect(r).Push(ops).Pop()
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
}

func fillRR(ops *op.Ops, c color.NRGBA, r image.Rectangle, nw, ne, se, sw int) {
	if r.Empty() {
		return
	}
	defer clip.RRect{Rect: r, NW: nw, NE: ne, SE: se, SW: sw}.Push(ops).Pop()
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = uint8(uint32(c.A) * uint32(a) / 255)
	return c
}

func rnd(f float32) int { return int(math.Floor(float64(f) + 0.5)) }

// layoutContent handles input and draws the scene in area (the view's
// content rectangle, origin at its top left).
func (v *View) layoutContent(gtx layout.Context, th *theme.Theme, sh *text.Shaper, area image.Rectangle) {
	ops := gtx.Ops
	v.handleEvents(gtx, area)
	v.clampScroll()

	defer clip.Rect(area).Push(ops).Pop()
	if !v.opt.Embedded {
		fillRect(ops, th.Color("--bg-editor"), area)
	}

	// Input area (text) and the cursor over it.
	a := clip.Rect(area).Push(ops)
	event.Op(ops, v)
	switch {
	case v.hoverOK && v.hover.link != "" && v.hover.text:
		pointer.CursorPointer.Add(ops)
	case v.hoverOK && v.hover.text:
		pointer.CursorText.Add(ops)
	}
	a.Pop()

	v.paintScene(gtx, th, sh, area)

	if y, h, ok := v.thumb(area); ok {
		sbw := rnd(v.sbWidth())
		r := image.Rect(area.Max.X-sbw, area.Min.Y, area.Max.X, area.Max.Y)
		st := clip.Rect(r).Push(ops)
		event.Op(ops, &v.sb.tag)
		pointer.CursorDefault.Add(ops)
		st.Pop()
		c := th.Color("--fg-faint")
		al := uint8(0x50)
		if v.sb.dragging || v.sb.hover {
			al = 0xa0
		}
		c = withAlpha(c, al)
		in := rnd(2 * v.dp)
		fillRR(ops, c, image.Rect(r.Min.X+in, rnd(y), r.Max.X-in, rnd(y+h)), rnd(2*v.dp), rnd(2*v.dp), rnd(2*v.dp), rnd(2*v.dp))
	}
}

func (v *View) paintScene(gtx layout.Context, th *theme.Theme, sh *text.Shaper, area image.Rectangle) {
	ops := gtx.Ops
	sc := v.sc
	y0 := v.scrollY - 40
	y1 := v.scrollY + float32(area.Dy()) + 40
	if v.opt.Embedded {
		y0, y1 = -40, float32(area.Dy())+40
	}
	defer op.Offset(image.Pt(0, -rnd(v.scrollY))).Push(ops).Pop()
	if v.opt.Embedded {
		v.scrollY = 0
	}

	// Backgrounds and rules.
	for _, f := range sc.fills {
		if f.r.y1 < y0 || f.r.y0 > y1 {
			continue
		}
		r := f.r.rect()
		if f.radii == [4]float32{} {
			fillRect(ops, f.col, r)
		} else {
			fillRR(ops, f.col, r, rnd(f.radii[0]), rnd(f.radii[1]), rnd(f.radii[2]), rnd(f.radii[3]))
		}
	}
	// Selection, inline code backgrounds, then text.
	selCol := th.Color("--selection")
	codeBG := th.Color("--bg-hover")
	for i, tb := range sc.texts {
		if tb.y+tb.h < y0 || tb.y > y1 {
			continue
		}
		hs := v.hscroll[tb.codeIdx]
		var cl clip.Stack
		if tb.code {
			cl = clip.Rect(image.Rect(rnd(tb.x), rnd(tb.y), rnd(tb.x+tb.w), rnd(tb.y+tb.h))).Push(ops)
		}
		off := op.Offset(image.Pt(-rnd(hs), 0)).Push(ops)
		from, to := v.sel.rangeIn(i, len(tb.text))
		for li := range tb.lines {
			l := &tb.lines[li]
			if l.y+l.h < y0 || l.y > y1 {
				continue
			}
			for fi := range l.frags {
				f := &l.frags[fi]
				if f.hidden {
					continue
				}
				if f.rs.code && f.sh != nil {
					r := image.Rect(rnd(f.x), rnd(l.base-f.sh.asc-0.1*f.rs.px), rnd(f.x+f.w), rnd(l.base+f.sh.dsc+0.1*f.rs.px))
					rad := rnd(4 * v.dp)
					nw, sw, ne, se := 0, 0, 0, 0
					if f.padL > 0 {
						nw, sw = rad, rad
					}
					if f.padR > 0 {
						ne, se = rad, rad
					}
					fillRR(ops, codeBG, r, nw, ne, se, sw)
				}
				if to > from {
					a, b := max(from, f.runeStart), min(to, f.runeStart+f.runeLen)
					if a < b || (from <= f.runeStart && to >= f.runeStart+f.runeLen) {
						x0, x1 := f.xAt(a-f.runeStart), f.xAt(b-f.runeStart)
						if a <= f.runeStart {
							x0 = f.x
						}
						if b >= f.runeStart+f.runeLen {
							x1 = f.x + f.w
						}
						fillRect(ops, selCol, image.Rect(rnd(x0), rnd(l.y), rnd(x1), rnd(l.y+l.h)))
					}
				}
			}
		}
		off.Pop()
		if tb.code {
			cl.Pop()
		}
	}
	// List markers.
	for _, m := range sc.marks {
		if m.y < y0 || m.y > y1 {
			continue
		}
		v.paintMark(ops, sh, m)
	}
	// Text, decorations, images, checkboxes.
	for _, tb := range sc.texts {
		if tb.y+tb.h < y0 || tb.y > y1 {
			continue
		}
		hs := v.hscroll[tb.codeIdx]
		var cl clip.Stack
		if tb.code {
			cl = clip.Rect(image.Rect(rnd(tb.x), rnd(tb.y), rnd(tb.x+tb.w), rnd(tb.y+tb.h))).Push(ops)
		}
		off := op.Offset(image.Pt(-rnd(hs), 0)).Push(ops)
		for li := range tb.lines {
			l := &tb.lines[li]
			if l.y+l.h < y0 || l.y > y1 {
				continue
			}
			for fi := range l.frags {
				f := &l.frags[fi]
				if f.hidden || f.w == 0 {
					continue
				}
				switch f.kind {
				case aImage:
					v.paintImage(ops, f, l.base)
				case aBox:
					v.paintBox(ops, th, f, l.base)
				default:
					if f.sh != nil {
						v.paintText(ops, sh, f, l.base)
					}
				}
			}
		}
		off.Pop()
		if tb.code {
			cl.Pop()
		}
	}
}

func (v *View) paintText(ops *op.Ops, sh *text.Shaper, f *frag, base float32) {
	x := rnd(f.textX())
	by := rnd(base)
	if len(f.sh.glyphs) > 0 {
		t := op.Affine(f32.AffineId().Offset(f32.Pt(float32(x), float32(by)))).Push(ops)
		st := clip.Outline{Path: sh.Shape(f.sh.glyphs)}.Op().Push(ops)
		paint.ColorOp{Color: f.rs.col}.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
		if call := sh.Bitmaps(f.sh.glyphs); call != (op.CallOp{}) {
			call.Add(ops)
		}
		t.Pop()
	}
	thick := max(1, rnd(f.rs.px/14*v.dp))
	if f.rs.underline {
		y := by + rnd(f.rs.px*0.12)
		fillRect(ops, f.rs.col, image.Rect(x, y, x+rnd(f.sh.w), y+thick))
	}
	if f.rs.strike {
		y := by - rnd(f.rs.px*0.3)
		fillRect(ops, f.rs.col, image.Rect(x, y, x+rnd(f.sh.w), y+thick))
	}
}

func (v *View) paintImage(ops *op.Ops, f *frag, base float32) {
	e := f.img
	if e == nil || e.state != imgReady {
		return
	}
	io := e.imageOp()
	sx := f.imgW / float32(e.w)
	sy := f.imgH / float32(e.h)
	aff := f32.AffineId().Offset(f32.Pt(float32(rnd(f.x)), float32(rnd(base-f.imgH)))).Scale(f32.Pt(float32(rnd(f.x)), float32(rnd(base-f.imgH))), f32.Pt(sx, sy))
	t := op.Affine(aff).Push(ops)
	io.Add(ops)
	paint.PaintOp{}.Add(ops)
	t.Pop()
}

// paintBox draws a task list checkbox: the web UI's disabled <input
// type=checkbox>, on the baseline with 6 px after it.
func (v *View) paintBox(ops *op.Ops, th *theme.Theme, f *frag, base float32) {
	s := f.rs.px * 0.95
	x0, y0 := rnd(f.x), rnd(base-s)
	r := image.Rect(x0, y0, x0+rnd(s), y0+rnd(s))
	rad := rnd(2 * v.dp)
	if f.checked {
		fillRR(ops, th.Color("--accent"), r, rad, rad, rad, rad)
		var p clip.Path
		p.Begin(ops)
		p.MoveTo(f32.Pt(float32(r.Min.X)+s*0.24, float32(r.Min.Y)+s*0.54))
		p.LineTo(f32.Pt(float32(r.Min.X)+s*0.43, float32(r.Min.Y)+s*0.72))
		p.LineTo(f32.Pt(float32(r.Min.X)+s*0.76, float32(r.Min.Y)+s*0.30))
		st := clip.Stroke{Path: p.End(), Width: max(1.5*v.dp, s/9)}.Op().Push(ops)
		paint.ColorOp{Color: th.Color("--accent-fg")}.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
		return
	}
	fillRR(ops, th.Color("--fg-muted"), r, rad, rad, rad, rad)
	in := max(1, rnd(v.dp))
	fillRR(ops, th.Color("--bg-editor"), image.Rect(r.Min.X+in, r.Min.Y+in, r.Max.X-in, r.Max.Y-in), max(0, rad-in), max(0, rad-in), max(0, rad-in), max(0, rad-in))
}

func (v *View) paintMark(ops *op.Ops, sh *text.Shaper, m mark) {
	switch m.kind {
	case markDisc, markCircle:
		r := image.Rect(rnd(m.x-m.size/2), rnd(m.y-m.size/2), rnd(m.x+m.size/2), rnd(m.y+m.size/2))
		if m.kind == markDisc {
			defer clip.Ellipse(r).Push(ops).Pop()
			paint.ColorOp{Color: m.col}.Add(ops)
			paint.PaintOp{}.Add(ops)
			return
		}
		w := max(1, v.dp)
		st := clip.Stroke{Path: clip.Ellipse(r).Path(ops), Width: w}.Op().Push(ops)
		paint.ColorOp{Color: m.col}.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
	case markSquare:
		fillRect(ops, m.col, image.Rect(rnd(m.x-m.size/2), rnd(m.y-m.size/2), rnd(m.x+m.size/2), rnd(m.y+m.size/2)))
	case markNumber:
		t := op.Affine(f32.AffineId().Offset(f32.Pt(float32(rnd(m.x-m.sh.w)), float32(rnd(m.y))))).Push(ops)
		st := clip.Outline{Path: sh.Shape(m.sh.glyphs)}.Op().Push(ops)
		paint.ColorOp{Color: m.col}.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
		t.Pop()
	}
}
