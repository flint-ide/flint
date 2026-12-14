package markdown

import "unicode/utf8"

// Line breaking: atoms are placed left to right and wrapped at the width,
// the way a browser breaks inline content (greedy, at spaces and between
// CJK characters; a word wider than a line is cut where it overflows).

type flowOpts struct {
	base  runStyle // the block's own font: its line box is the minimum line
	mul   float32  // line height as a multiple of the font size
	align Align
	sep   string
}

// paragraph lays atoms out at the current y and appends the block.
func (b *builder) paragraph(atoms []atom, x, w float32, o flowOpts) {
	if !hasContent(atoms) {
		return
	}
	tb := b.flowAt(atoms, x, b.at(), w, o)
	if tb == nil {
		return
	}
	b.sc.texts = append(b.sc.texts, tb)
	b.y = tb.y + tb.h
	if isNaN(b.firstBase) {
		b.firstBase = tb.lines[0].base
	}
}

func hasContent(atoms []atom) bool {
	for _, a := range atoms {
		if a.kind != aSpace && a.kind != aBreak {
			return true
		}
	}
	return false
}

// flowAt lays atoms out in a column [x, x+w] from y0 down; nil when there is
// nothing to show.
func (b *builder) flowAt(atoms []atom, x, y0, w float32, o flowOpts) *textBlock {
	if !hasContent(atoms) {
		return nil
	}
	sc := b.p.sc
	W := w
	var lines []line
	var cur line
	var curX float32
	visible := false
	runeOff := 0
	var plain []rune

	add := func(f frag) {
		f.x = curX
		f.runeStart = runeOff
		f.runeLen = utf8.RuneCountInString(f.text)
		runeOff += f.runeLen
		plain = append(plain, []rune(f.text)...)
		curX += f.w
		cur.frags = append(cur.frags, f)
	}
	endLine := func() {
		for i := len(cur.frags) - 1; i >= 0 && cur.frags[i].kind == aSpace; i-- {
			cur.frags[i].hidden = true
			curX -= cur.frags[i].w
			cur.frags[i].w = 0
		}
		lines = append(lines, cur)
		cur = line{}
		curX = 0
		visible = false
	}
	mk := func(a atom, text string, sh *shaped, padL, padR float32) frag {
		f := frag{kind: a.kind, w: padL + padR, rs: a.rs, link: a.link, padL: padL, padR: padR, text: text, sh: sh,
			img: a.img, imgW: a.imgW, imgH: a.imgH, checked: a.checked}
		if sh != nil {
			f.w += sh.w
		} else {
			f.w = a.w
		}
		return f
	}
	placeLong := func(a atom) {
		r := []rune(a.text)
		start := 0
		for start < len(r) {
			rest := string(r[start:])
			avail := W - curX
			padL := float32(0)
			if start == 0 {
				padL = a.padL
			}
			sh := sc.shape(a.rs.fk, a.rs.px, rest)
			if sh.w+padL+a.padR <= avail+0.01 {
				add(mk(a, rest, sh, padL, a.padR))
				visible = true
				return
			}
			k := 0
			for k < len(r)-start-1 && sh.offs[k+1]+padL <= avail {
				k++
			}
			if k == 0 {
				if visible {
					endLine()
					continue
				}
				k = 1
			}
			chunk := string(r[start : start+k])
			add(mk(a, chunk, sc.shape(a.rs.fk, a.rs.px, chunk), padL, 0))
			visible = true
			start += k
			endLine()
		}
	}

	for _, a := range atoms {
		switch a.kind {
		case aBreak:
			for i := len(cur.frags) - 1; i >= 0 && cur.frags[i].kind == aSpace; i-- {
				cur.frags[i].hidden = true
				curX -= cur.frags[i].w
				cur.frags[i].w = 0
			}
			add(frag{kind: aBreak, text: "\n", hidden: true})
			endLine()
		case aSpace:
			f := mk(a, " ", sc.shape(a.rs.fk, a.rs.px, " "), 0, 0)
			if !visible {
				f.hidden, f.w = true, 0
			}
			add(f)
		case aWord:
			if visible && curX+a.w > W+0.01 {
				endLine()
			}
			if a.w > W+0.01 {
				placeLong(a)
			} else {
				add(mk(a, a.text, sc.shape(a.rs.fk, a.rs.px, a.text), a.padL, a.padR))
				visible = true
			}
		default: // image, checkbox
			if visible && curX+a.w > W+0.01 {
				endLine()
			}
			add(mk(a, a.text, nil, 0, 0))
			visible = true
		}
	}
	if len(cur.frags) > 0 {
		endLine()
	}
	if len(lines) == 0 {
		return nil
	}

	// Vertical metrics: the strut, grown by smaller or larger fonts and images.
	st := b.strut(o.base, o.mul)
	y := y0
	for i := range lines {
		l := &lines[i]
		above, below := st.above, st.below
		var lw float32
		for _, f := range l.frags {
			lw += f.w
			switch {
			case f.kind == aImage:
				above = max(above, f.imgH)
			case f.sh != nil:
				h := f.rs.px * o.mul
				lead := (h - (f.sh.asc + f.sh.dsc)) / 2
				fa := lead + f.sh.asc
				above = max(above, fa)
				below = max(below, h-fa)
			}
		}
		l.y, l.base, l.h = y, y+above, above+below
		y += l.h
		var shift float32
		switch o.align {
		case AlignCenter:
			shift = max(0, (W-lw)/2)
		case AlignRight:
			shift = max(0, W-lw)
		}
		for j := range l.frags {
			l.frags[j].x += x + shift
		}
	}
	return &textBlock{x: x, y: y0, w: w, h: y - y0, lines: lines, text: plain, sep: o.sep, color: o.base.col}
}
