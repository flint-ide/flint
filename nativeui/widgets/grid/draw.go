package grid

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

	"flint/nativeui/widgets/controls"
)

func fill(gtx C, c color.NRGBA, r image.Rectangle) {
	if c.A == 0 || r.Empty() {
		return
	}
	paint.FillShape(gtx.Ops, c, clip.Rect(r).Op())
}

func withAlpha(c color.NRGBA, f float32) color.NRGBA {
	c.A = uint8(float32(c.A)*f + 0.5)
	return c
}

// lineHeight is the height of one line of text in a style.
func lineHeight(gtx C, k *controls.Kit, st controls.TextStyle) int {
	rec := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	d := k.Text(g, "Ag", st)
	rec.Stop()
	return d.Size.Y
}

// draw paints the body rows, the row-number gutter, the header and the
// scrollbars (in that order, so the frozen parts sit over the scrolled ones).
func (g *Grid) draw(gtx C, k *controls.Kit, p Props, wpx []int, bodyW, bodyH, contentW, contentH int) {
	ncol := len(wpx)
	border := k.C("--border")
	bw := max(gtx.Dp(1), 1)
	pad := gtx.Dp(cellPad)
	cellSt := controls.TextStyle{Size: 12, Mono: true}
	lh := lineHeight(gtx, k, cellSt)
	ty := (g.rowH - lh) / 2

	// Columns in view.
	c0 := max(ColAt(g.offs, g.scrollX), 0)
	c1 := c0
	for c1 < ncol && g.offs[c1]-g.scrollX < bodyW {
		c1++
	}
	r0, r1 := VisibleRows(g.scrollY, g.rowH, bodyH, g.n, 1)

	selRect := Rect{R0: -1, R1: -2}
	if g.Sel.Has {
		selRect = g.Sel.Rect()
	}
	accentDim := k.C("--accent-dim")
	accent := k.C("--accent")
	info := k.C("--info")
	faint := k.C("--fg-faint")

	body := image.Rect(g.gutterW, g.headH, g.size.X, g.size.Y)
	func() {
		defer clip.Rect(body).Push(gtx.Ops).Pop()
		for r := r0; r < r1; r++ {
			sr := g.srcRow(r)
			var rf RowFlag
			if p.RowFlags != nil {
				rf = p.RowFlags(sr)
			}
			y := g.headH + r*g.rowH - g.scrollY
			for c := c0; c < c1; c++ {
				x := g.gutterW + g.offs[c] - g.scrollX
				cell := image.Rect(x, y, x+wpx[c], y+g.rowH)
				v := p.Source.Cell(sr, c)
				switch {
				case rf&RowDeleted != 0:
					fill(gtx, k.C("--diff-del-bg"), cell)
				case rf&RowInserted != 0:
					fill(gtx, k.C("--diff-ins-bg"), cell)
				}
				var cf CellFlag
				if p.CellFlags != nil {
					cf = p.CellFlags(sr, c)
				}
				if cf&CellEdited != 0 {
					fill(gtx, withAlpha(info, 0.18), cell)
					fill(gtx, info, image.Rect(x, y, x+gtx.Dp(2), y+g.rowH))
				}
				if selRect.Contains(r, c) {
					fill(gtx, accentDim, cell)
				}
				// Right and bottom borders.
				fill(gtx, border, image.Rect(cell.Max.X-bw, y, cell.Max.X, cell.Max.Y))
				fill(gtx, border, image.Rect(x, cell.Max.Y-bw, cell.Max.X, cell.Max.Y))
				g.drawCell(gtx, k, cell, pad, ty, v, p.Columns[c].Right, rf&RowDeleted != 0, cellSt, faint)
			}
		}
		// The selection's outline: around the block, and around the active
		// cell when the block is larger.
		if g.Sel.Has && selRect.R1 >= selRect.R0 {
			x0 := g.gutterW + g.offs[selRect.C0] - g.scrollX
			x1 := g.gutterW + g.offs[selRect.C1+1] - g.scrollX
			y0 := g.headH + selRect.R0*g.rowH - g.scrollY
			y1 := g.headH + (selRect.R1+1)*g.rowH - g.scrollY
			outline(gtx, accent, image.Rect(x0, y0, x1-bw, y1-bw), bw)
			if !g.Sel.Single() {
				a := g.Sel.Active
				ax := g.gutterW + g.offs[a.Col] - g.scrollX
				ay := g.headH + a.Row*g.rowH - g.scrollY
				outline(gtx, accent, image.Rect(ax, ay, ax+wpx[a.Col]-bw, ay+g.rowH-bw), bw)
			}
		}
		if g.n == 0 {
			msg := p.Empty
			if msg == "" {
				msg = "No rows"
			}
			st := controls.TextStyle{Size: 13, Color: k.C("--fg-muted")}
			defer op.Offset(image.Pt(g.gutterW+pad, g.headH+g.rowH)).Push(gtx.Ops).Pop()
			k.Text(gtx, msg, st)
		}
	}()

	// Gutter (frozen horizontally).
	if g.gutterW > 0 {
		func() {
			area := image.Rect(0, g.headH, g.gutterW, g.size.Y)
			defer clip.Rect(area).Push(gtx.Ops).Pop()
			fill(gtx, k.C("--bg-editor"), area)
			for r := r0; r < r1; r++ {
				sr := g.srcRow(r)
				var rf RowFlag
				if p.RowFlags != nil {
					rf = p.RowFlags(sr)
				}
				y := g.headH + r*g.rowH - g.scrollY
				cell := image.Rect(0, y, g.gutterW, y+g.rowH)
				switch {
				case rf&RowDeleted != 0:
					fill(gtx, k.C("--diff-del-bg"), cell)
				case rf&RowInserted != 0:
					fill(gtx, k.C("--diff-ins-bg"), cell)
				}
				col := faint
				if r >= selRect.R0 && r <= selRect.R1 && g.Sel.Has {
					fill(gtx, accentDim, cell)
					col = k.C("--fg")
				}
				label := itoa(sr + 1)
				if rf&RowInserted != 0 {
					label, col = "+", k.C("--ok")
				}
				fill(gtx, border, image.Rect(cell.Max.X-bw, y, cell.Max.X, cell.Max.Y))
				fill(gtx, border, image.Rect(0, cell.Max.Y-bw, cell.Max.X, cell.Max.Y))
				st := op.Offset(image.Pt(pad, y+ty)).Push(gtx.Ops)
				g2 := gtx
				g2.Constraints = layout.Exact(image.Pt(g.gutterW-2*pad, lh))
				k.Text(g2, label, controls.TextStyle{Size: 12, Mono: true, Color: col, Align: text.End})
				st.Pop()
			}
		}()
	}

	// Header (frozen vertically; the corner over the gutter's column).
	g.drawHeader(gtx, k, p, wpx, c0, c1, pad)

	// Scrollbars.
	bt := gtx.Dp(barThick)
	barC := withAlpha(k.C("--fg-faint"), 0.55)
	if s, l, ok := thumb(g.scrollY, contentH, bodyH, bodyH, gtx.Dp(24)); ok {
		hot := g.sbDrag == 1
		w := bt / 2
		if hot {
			w = bt - 2
		}
		r := image.Rect(g.size.X-w-1, g.headH+s, g.size.X-1, g.headH+s+l)
		paint.FillShape(gtx.Ops, barC, clip.UniformRRect(r, w/2).Op(gtx.Ops))
	}
	if s, l, ok := thumb(g.scrollX, contentW, bodyW, bodyW, gtx.Dp(24)); ok {
		w := bt / 2
		if g.sbDrag == 2 {
			w = bt - 2
		}
		r := image.Rect(g.gutterW+s, g.size.Y-w-1, g.gutterW+s+l, g.size.Y-1)
		paint.FillShape(gtx.Ops, barC, clip.UniformRRect(r, w/2).Op(gtx.Ops))
	}
}

// outline draws a w px frame just inside r (r's max is inclusive of the frame).
func outline(gtx C, c color.NRGBA, r image.Rectangle, w int) {
	r.Max = r.Max.Add(image.Pt(w, w))
	fill(gtx, c, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+w))
	fill(gtx, c, image.Rect(r.Min.X, r.Max.Y-w, r.Max.X, r.Max.Y))
	fill(gtx, c, image.Rect(r.Min.X, r.Min.Y, r.Min.X+w, r.Max.Y))
	fill(gtx, c, image.Rect(r.Max.X-w, r.Min.Y, r.Max.X, r.Max.Y))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// drawCell draws a value in its cell: NULL and DEFAULT in faint italics, a
// deleted row's text faint and struck through.
func (g *Grid) drawCell(gtx C, k *controls.Kit, cell image.Rectangle, pad, ty int, v Value, right, deleted bool, st controls.TextStyle, faint color.NRGBA) {
	label := v.Text
	switch {
	case v.Null:
		label, st.Color, st.Italic = "NULL", faint, true
	case v.Default:
		label, st.Color, st.Italic = "DEFAULT", faint, true
	case deleted:
		st.Color = faint
	}
	if label == "" {
		return
	}
	inner := cell.Dx() - 2*pad - gtx.Dp(1)
	if inner <= 0 {
		return
	}
	defer op.Offset(image.Pt(cell.Min.X+pad, cell.Min.Y+ty)).Push(gtx.Ops).Pop()
	g2 := gtx
	g2.Constraints = layout.Constraints{Max: image.Pt(inner, 1<<20)}
	if right {
		st.Align = text.End
		g2.Constraints.Min.X = inner
	}
	d := k.Text(g2, label, st)
	if deleted {
		y := d.Size.Y / 2
		x0 := 0
		if right {
			x0 = inner - d.Size.X
		}
		fill(gtx, st.Color, image.Rect(x0, y, x0+d.Size.X, y+max(gtx.Dp(1), 1)))
	}
}

func (g *Grid) drawHeader(gtx C, k *controls.Kit, p Props, wpx []int, c0, c1, pad int) {
	area := image.Rect(0, 0, g.size.X, g.headH)
	defer clip.Rect(area).Push(gtx.Ops).Pop()
	raised := k.C("--bg-raised")
	border := k.C("--border")
	bw := max(gtx.Dp(1), 1)
	fill(gtx, raised, area)
	nameSt := controls.TextStyle{Size: 12, Weight: font.SemiBold}
	typeSt := controls.TextStyle{Size: 11, Mono: true, Color: k.C("--fg-faint")}
	lh := lineHeight(gtx, k, nameSt)
	for c := c0; c < c1; c++ {
		x := g.gutterW + g.offs[c] - g.scrollX
		cell := image.Rect(x, 0, x+wpx[c], g.headH)
		if c == g.hoverCol && g.resizing < 0 {
			fill(gtx, k.C("--bg-hover"), cell)
		}
		fill(gtx, border, image.Rect(cell.Max.X-bw, 0, cell.Max.X, g.headH))
		fill(gtx, border, image.Rect(x, g.headH-bw, cell.Max.X, g.headH))
		col := p.Columns[c]
		sortPos := -1
		for i, key := range g.keys {
			if key.Col == c {
				sortPos = i
			}
		}
		markW := 0
		if sortPos >= 0 {
			markW = gtx.Dp(14)
			if len(g.keys) > 1 {
				markW += gtx.Dp(7)
			}
		}
		avail := wpx[c] - 2*pad - markW
		st := nameSt
		switch {
		case sortPos >= 0:
			st.Color = k.C("--accent")
		case col.ReadOnly:
			st.Color = k.C("--fg-muted")
		}
		off := op.Offset(image.Pt(x+pad, (g.headH-lh)/2)).Push(gtx.Ops)
		used := 0
		if avail > 0 {
			g2 := gtx
			g2.Constraints = layout.Constraints{Max: image.Pt(avail, 1<<20)}
			if col.PrimaryKey {
				d := k.Text(g2, "PK", controls.TextStyle{Size: 9, Weight: font.Bold, Color: k.C("--accent")})
				sp := gtx.Dp(4)
				used += d.Size.X + sp
				o2 := op.Offset(image.Pt(d.Size.X+sp, 0)).Push(gtx.Ops)
				g2.Constraints.Max.X = max(avail-used, 0)
				d = k.Text(g2, col.Name, st)
				used += d.Size.X
				o2.Pop()
			} else {
				d := k.Text(g2, col.Name, st)
				used = d.Size.X
			}
			if col.Type != "" {
				if rest := avail - used - gtx.Dp(6); rest > gtx.Dp(12) {
					o2 := op.Offset(image.Pt(used+gtx.Dp(6), 0)).Push(gtx.Ops)
					g2.Constraints.Max.X = rest
					k.Text(g2, col.Type, typeSt)
					o2.Pop()
				}
			}
		}
		off.Pop()
		if sortPos >= 0 {
			g.drawSortMark(gtx, k, image.Pt(cell.Max.X-pad-markW+gtx.Dp(2), g.headH/2), g.keys[sortPos].Desc, len(g.keys) > 1, sortPos+1)
		}
	}
	// Corner: "#".
	if g.gutterW > 0 {
		corner := image.Rect(0, 0, g.gutterW, g.headH)
		fill(gtx, raised, corner)
		fill(gtx, border, image.Rect(corner.Max.X-bw, 0, corner.Max.X, g.headH))
		fill(gtx, border, image.Rect(0, g.headH-bw, corner.Max.X, g.headH))
		defer op.Offset(image.Pt(pad, (g.headH-lh)/2)).Push(gtx.Ops).Pop()
		g2 := gtx
		g2.Constraints = layout.Exact(image.Pt(g.gutterW-2*pad, lh))
		k.Text(g2, "#", controls.TextStyle{Size: 12, Weight: font.SemiBold, Color: k.C("--fg-faint"), Align: text.End})
	}
}

// drawSortMark draws the 9 px triangle of the sort mark (the web's ▲ ▼) with
// its centre at c, and the key's number when several keys sort.
func (g *Grid) drawSortMark(gtx C, k *controls.Kit, c image.Point, desc, multi bool, n int) {
	w, h := float32(gtx.Dp(7)), float32(gtx.Dp(5))
	var path clip.Path
	path.Begin(gtx.Ops)
	cx, cy := float32(c.X)+w/2, float32(c.Y)
	if desc {
		path.MoveTo(f32pt(cx-w/2, cy-h/2))
		path.LineTo(f32pt(cx+w/2, cy-h/2))
		path.LineTo(f32pt(cx, cy+h/2))
	} else {
		path.MoveTo(f32pt(cx-w/2, cy+h/2))
		path.LineTo(f32pt(cx+w/2, cy+h/2))
		path.LineTo(f32pt(cx, cy-h/2))
	}
	path.Close()
	paint.FillShape(gtx.Ops, k.C("--accent"), clip.Outline{Path: path.End()}.Op())
	if multi {
		defer op.Offset(image.Pt(c.X+int(w)+gtx.Dp(2), c.Y)).Push(gtx.Ops).Pop()
		defer op.Offset(image.Pt(0, -gtx.Dp(4))).Push(gtx.Ops).Pop()
		k.Text(gtx, itoa(n), controls.TextStyle{Size: unit.Sp(8), Color: k.C("--accent")})
	}
}
