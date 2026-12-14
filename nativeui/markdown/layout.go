package markdown

import (
	"errors"
	"image/color"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"flint/nativeui/editor/syntax"
	"flint/nativeui/theme"
)

// layoutParams is everything the layout of one document depends on.
type layoutParams struct {
	th      *theme.Theme
	sc      *shaperCache
	width   float32 // content width, px
	padding [4]float32
	compact bool
	dp      float32 // px per dp
	base    float32 // body font size, px
	// img gives the image for src (starting its load when needed).
	img func(src string) *imageEntry
	// highlight returns a highlighter for a fence language, or nil.
	highlight func(lang string) syntax.Highlighter
}

type builder struct {
	p    *layoutParams
	sc   *scene
	y    float32
	pend float32 // margin waiting to be added before the next block
	fg   color.NRGBA

	headingIdx map[*Heading]int
	// firstBase is the baseline of the first text line laid out since it was
	// reset to NaN (where a list marker goes).
	firstBase float32
	// captures get the y of the next block placed (quote bars start there).
	captures []*float32
	taskLead TaskState
	sepNext  string
}

// em values of the web CSS (.markdown-preview, and .gh-md when compact).
func (b *builder) lineMul() float32 {
	if b.p.compact {
		return 1.55
	}
	return 1.65
}

func (b *builder) monoPx(base float32) float32 {
	if b.p.compact {
		return base * 12 / 13
	}
	return base * 12.5 / 14
}

func (b *builder) gap(m float32) {
	if m > b.pend {
		b.pend = m
	}
}

// at applies the pending margin and returns the y to place a block at.
func (b *builder) at() float32 {
	b.y += b.pend
	b.pend = 0
	for _, c := range b.captures {
		if isNaN(*c) {
			*c = b.y
		}
	}
	return b.y
}

func (b *builder) col(name string) color.NRGBA { return b.p.th.Color(name) }

func (b *builder) baseStyle() runStyle {
	return runStyle{px: b.p.base, col: b.fg}
}

func buildScene(doc *Doc, p *layoutParams) *scene {
	sc := &scene{anchors: map[string]float32{}, headingY: make([]float32, len(doc.Headings))}
	b := &builder{p: p, sc: sc, fg: p.th.Color("--fg"), headingIdx: map[*Heading]int{}, firstBase: nan}
	for i, h := range doc.Headings {
		b.headingIdx[h] = i
	}
	b.y = p.padding[1]
	b.blocks(doc.Blocks, p.padding[0], p.width, 0)
	sc.w = p.padding[0] + p.width + p.padding[2]
	sc.h = b.y + p.padding[3]
	return sc
}

var nan = float32(math.NaN())

func isNaN(f float32) bool { return f != f }

func (b *builder) blocks(bs []Block, x, w float32, depth int) {
	for _, bl := range bs {
		b.block(bl, x, w, depth)
	}
}

func (b *builder) block(bl Block, x, w float32, depth int) {
	em := b.p.base
	pm := em // paragraph-like margin
	if b.p.compact {
		pm = em * 0.4
	}
	switch bl := bl.(type) {
	case *Paragraph:
		if !bl.Tight {
			b.gap(pm)
		}
		atoms := b.atoms(bl.Inlines, b.baseStyle(), w)
		if b.taskLead != NoTask {
			atoms = append([]atom{b.boxAtom(b.taskLead == Checked)}, atoms...)
			b.taskLead = NoTask
		}
		b.paragraph(atoms, x, w, b.flowOpts(b.baseStyle(), b.lineMul(), AlignLeft))
		if !bl.Tight {
			b.gap(pm)
		}
	case *Heading:
		b.heading(bl, x, w)
	case *CodeBlock:
		b.gap(pm)
		b.codeBlock(bl, x, w)
		b.gap(pm)
	case *Quote:
		b.gap(pm)
		top := nan
		b.captures = append(b.captures, &top)
		saved := b.fg
		b.fg = b.col("--fg-muted")
		bar := float32(3) * b.p.dp
		b.blocks(bl.Blocks, x+bar+em, w-bar-em, depth)
		b.fg = saved
		b.captures = b.captures[:len(b.captures)-1]
		if !isNaN(top) && b.y > top {
			b.sc.fills = append(b.sc.fills, fill{r: rectF{x, top, x + bar, b.y}, col: b.col("--border")})
		}
		b.gap(pm)
	case *List:
		b.list(bl, x, w, depth, pm)
	case *Table:
		b.gap(pm)
		b.table(bl, x, w)
		b.gap(pm)
	case *Rule:
		b.gap(em * 0.5)
		y := b.at()
		b.sc.fills = append(b.sc.fills, fill{r: rectF{x, y, x + w, y + b.p.dp}, col: b.col("--border")})
		b.y = y + b.p.dp
		b.gap(em * 0.5)
	}
}

func (b *builder) flowOpts(base runStyle, mul float32, align Align) flowOpts {
	return flowOpts{base: base, mul: mul, align: align, sep: b.takeSep()}
}

// takeSep is the separator copying puts before the next text block.
func (b *builder) takeSep() string {
	s := b.sepNext
	b.sepNext = "\n\n"
	return s
}

var headingScale = [7]float32{0, 2, 1.5, 1.17, 1, 0.83, 0.67}
var headingScaleCompact = [7]float32{0, 14.0 / 13, 14.0 / 13, 14.0 / 13, 1, 0.92, 0.85}

func (b *builder) heading(h *Heading, x, w float32) {
	level := min(max(h.Level, 1), 6)
	scale := headingScale[level]
	mul := float32(1.3)
	topM, botM := float32(1.4), float32(0.6)
	if b.p.compact {
		scale = headingScaleCompact[level]
		mul = 1.55
		topM, botM = 0.8, 0.4
	} else if level >= 5 {
		mul = 1.65
	}
	px := b.p.base * scale
	base := runStyle{px: px, col: b.col("--fg"), fk: fontKey{bold: true}}
	b.gap(px * topM)
	if i, ok := b.headingIdx[h]; ok {
		b.sc.headingY[i] = b.y + b.pend
	}
	if h.ID != "" {
		if _, dup := b.sc.anchors[h.ID]; !dup {
			b.sc.anchors[h.ID] = b.y + b.pend
		}
	}
	atoms := b.atoms(h.Inlines, base, w)
	b.paragraph(atoms, x, w, b.flowOpts(base, mul, AlignLeft))
	if !b.p.compact && level <= 2 {
		// padding-bottom .3em, border-bottom 1px
		b.y += px * 0.3
		b.sc.fills = append(b.sc.fills, fill{r: rectF{x, b.y, x + w, b.y + b.p.dp}, col: b.col("--border")})
		b.y += b.p.dp
	}
	b.gap(px * botM)
}

func (b *builder) list(l *List, x, w float32, depth int, pm float32) {
	em := b.p.base
	if depth == 0 || b.p.compact {
		b.gap(pm)
	}
	indent := em * 2.25
	num := l.Start
	outerFirst := b.firstBase
	for i := range l.Items {
		it := &l.Items[i]
		b.firstBase = nan
		top := b.y + b.pend
		b.taskLead = it.Task
		b.sepNext = "\n"
		if i == 0 {
			b.sepNext = "\n\n"
		}
		if depth > 0 && i == 0 {
			b.sepNext = "\n"
		}
		b.blocks(it.Blocks, x+indent, w-indent, depth+1)
		b.taskLead = NoTask
		base := b.firstBase
		if isNaN(base) {
			base = top + b.p.base*b.lineMul()*0.7
		}
		if i == 0 && isNaN(outerFirst) {
			outerFirst = base
		}
		if l.Ordered {
			sh := b.p.sc.shape(fontKey{}, em, strconv.Itoa(num)+".")
			b.sc.marks = append(b.sc.marks, mark{kind: markNumber, x: x + indent - em*0.4, y: base, sh: sh, col: b.fg})
			num++
		} else {
			k := markDisc
			switch {
			case depth == 1:
				k = markCircle
			case depth >= 2:
				k = markSquare
			}
			sz := em * 0.34
			b.sc.marks = append(b.sc.marks, mark{kind: k, x: x + indent - em*0.75, y: base - em*0.3, size: sz, col: b.fg})
		}
	}
	// The enclosing item's first baseline is its own text's, not a nested
	// list's.
	b.firstBase = outerFirst
	if depth == 0 || b.p.compact {
		b.gap(pm)
	}
}

// ---- inline content --------------------------------------------------------

func (b *builder) inlineStyle(base runStyle, in Inline) runStyle {
	rs := base
	if in.Bold {
		rs.fk.bold = true
	}
	if in.Italic {
		rs.fk.italic = true
	}
	if in.Strike {
		rs.strike = true
	}
	if in.Kind == Code {
		rs.fk.mono = true
		rs.px = b.monoPx(base.px)
		rs.code = true
	}
	if in.Link != "" {
		rs.col = b.col("--syn-function")
		rs.underline = true
	}
	return rs
}

// atoms turns inline runs into atoms; maxW is the width available to images.
func (b *builder) atoms(ins []Inline, base runStyle, maxW float32) []atom {
	var out []atom
	for _, in := range ins {
		rs := b.inlineStyle(base, in)
		switch in.Kind {
		case Break:
			out = append(out, atom{kind: aBreak, text: "\n", rs: rs})
		case Image:
			out = append(out, b.imageAtoms(in, rs, maxW)...)
		default:
			start := len(out)
			out = b.tokens(out, in.Text, rs, in.Link)
			if in.Kind == Code && len(out) > start {
				pad := rs.px * 0.35
				out[start].padL = pad
				out[start].w += pad
				out[len(out)-1].padR = pad
				out[len(out)-1].w += pad
			}
		}
	}
	return out
}

// tokens splits s into word and space atoms (runs of whitespace collapse to
// one space, as in HTML).
func (b *builder) tokens(out []atom, s string, rs runStyle, link string) []atom {
	word := func(w string) {
		if w == "" {
			return
		}
		sh := b.p.sc.shape(rs.fk, rs.px, w)
		out = append(out, atom{kind: aWord, text: w, rs: rs, link: link, w: sh.w})
	}
	space := func() {
		sh := b.p.sc.shape(rs.fk, rs.px, " ")
		out = append(out, atom{kind: aSpace, text: " ", rs: rs, link: link, w: sh.w})
	}
	start := -1
	inSpace := false
	for i, r := range s {
		switch {
		case isSpace(r):
			if start >= 0 {
				word(s[start:i])
				start = -1
			}
			if !inSpace {
				space()
				inSpace = true
			}
		case isWideBreak(r):
			if start >= 0 {
				word(s[start:i])
				start = -1
			}
			inSpace = false
			word(s[i : i+utf8.RuneLen(r)])
		default:
			inSpace = false
			if start < 0 {
				start = i
			}
		}
	}
	if start >= 0 {
		word(s[start:])
	}
	return out
}

func (b *builder) boxAtom(checked bool) atom {
	em := b.p.base
	t := "[ ] "
	if checked {
		t = "[x] "
	}
	return atom{kind: aBox, text: t, checked: checked, rs: b.baseStyle(), w: em*0.95 + 6*b.p.dp}
}

// imageAtoms makes the atom of an image: the picture when it's loaded, its
// alt text (and why it isn't there) otherwise.
func (b *builder) imageAtoms(in Inline, rs runStyle, maxW float32) []atom {
	e := b.p.img(in.Src)
	if e != nil && e.state == imgReady {
		w := float32(e.w) * b.p.dp
		h := float32(e.h) * b.p.dp
		if w > maxW && maxW > 0 {
			h *= maxW / w
			w = maxW
		}
		return []atom{{kind: aImage, text: in.Text, rs: rs, link: in.Link, w: w, img: e, imgW: w, imgH: h}}
	}
	alt := in.Text
	if alt == "" {
		alt = in.Src
	}
	if e != nil {
		switch e.state {
		case imgFailed:
			alt += " (not found)"
			if errors.Is(e.err, ErrUnsupported) {
				alt = in.Text + " (format not supported)"
			}
		case imgTooLarge:
			alt += " (too large to preview)"
		case imgBlocked:
			alt += " (remote image blocked)"
		}
	}
	rs.col = b.col("--fg-muted")
	rs.fk.italic = true
	return b.tokens(nil, alt, rs, in.Link)
}

// ---- code ------------------------------------------------------------------

const codeTabCols = 4

func expandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var sb strings.Builder
	col := 0
	for _, r := range s {
		if r == '\t' {
			n := codeTabCols - col%codeTabCols
			sb.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		sb.WriteRune(r)
		col++
	}
	return sb.String()
}

type codeLines []string

func (c codeLines) LineCount() int    { return len(c) }
func (c codeLines) Line(i int) string { return c[i] }

// maxHighlightBytes bounds highlighted code blocks.
const maxHighlightBytes = 256 << 10

func (b *builder) codeBlock(cb *CodeBlock, x, w float32) {
	p := b.p
	padX, padY, radius := float32(14)*p.dp, float32(12)*p.dp, float32(6)*p.dp
	if p.compact {
		padX, padY, radius = 10*p.dp, 8*p.dp, 5*p.dp
	}
	top := b.at()
	lines := strings.Split(cb.Text, "\n")
	for i := range lines {
		lines[i] = expandTabs(lines[i])
	}
	var hl syntax.Highlighter
	if cb.Lang != "" && p.highlight != nil && len(cb.Text) <= maxHighlightBytes {
		hl = p.highlight(cb.Lang)
	}
	if hl != nil {
		hl.Reset(codeLines(lines))
		hl.Update(len(lines) - 1)
	}
	px := b.monoPx(p.base)
	strut := b.strut(runStyle{px: p.base}, b.lineMul())
	tb := &textBlock{code: true, codeIdx: b.sc.codeBlocks, sep: b.takeSep(), color: b.col("--fg")}
	b.sc.codeBlocks++
	cx := x + padX + p.dp
	y := top + padY + p.dp
	runeOff := 0
	var all []rune
	maxW := float32(0)
	for li, ln := range lines {
		var spans []syntax.Span
		if hl != nil {
			spans = hl.Spans(li)
		}
		l := line{y: y, h: strut.above + strut.below, base: y + strut.above}
		fx := float32(0)
		add := func(s string, kind syntax.Kind) {
			if s == "" {
				return
			}
			rs := runStyle{fk: fontKey{mono: true}, px: px, col: b.col(kind.ThemeVar())}
			sh := p.sc.shape(rs.fk, rs.px, s)
			n := utf8.RuneCountInString(s)
			l.frags = append(l.frags, frag{kind: aWord, x: cx + fx, w: sh.w, rs: rs, text: s, runeStart: runeOff, runeLen: n, sh: sh})
			fx += sh.w
			runeOff += n
			all = append(all, []rune(s)...)
		}
		pos := 0
		for _, sp := range spans {
			s0, s1 := int(sp.Start), min(int(sp.End), len(ln))
			if s0 < pos || s0 >= len(ln) || s1 <= s0 {
				continue
			}
			add(ln[pos:s0], syntax.Plain)
			add(ln[s0:s1], sp.Kind)
			pos = s1
		}
		add(ln[pos:], syntax.Plain)
		if li < len(lines)-1 {
			all = append(all, '\n')
			runeOff++
		}
		maxW = max(maxW, fx)
		tb.lines = append(tb.lines, l)
		y += l.h
	}
	tb.text = all
	tb.x, tb.y = x+p.dp, top+p.dp
	tb.w = w - 2*p.dp
	tb.h = y - tb.y + padY
	tb.contentW = maxW
	bottom := y + padY + p.dp
	// Border and fill: the outer rect is the border colour, the inner the fill.
	b.sc.fills = append(b.sc.fills,
		fill{r: rectF{x, top, x + w, bottom}, col: b.col("--border"), radii: [4]float32{radius, radius, radius, radius}},
		fill{r: rectF{x + p.dp, top + p.dp, x + w - p.dp, bottom - p.dp}, col: b.col("--bg"), radii: [4]float32{radius - p.dp, radius - p.dp, radius - p.dp, radius - p.dp}})
	tb.x, tb.w = cx, w-2*(padX+p.dp)
	b.sc.texts = append(b.sc.texts, tb)
	b.y = bottom
	if isNaN(b.firstBase) {
		b.firstBase = tb.lines[0].base
	}
}

// ---- tables ----------------------------------------------------------------

func (b *builder) table(t *Table, x, w float32) {
	p := b.p
	n := len(t.Head)
	if n == 0 {
		return
	}
	padX, padY, bw := float32(10)*p.dp, float32(5)*p.dp, p.dp
	type cellAtoms struct{ atoms []atom }
	rows := make([][]cellAtoms, 0, len(t.Rows)+1)
	mk := func(cells [][]Inline, header bool) []cellAtoms {
		base := b.baseStyle()
		if header {
			base.fk.bold = true
		}
		out := make([]cellAtoms, n)
		for i := 0; i < n && i < len(cells); i++ {
			out[i] = cellAtoms{b.atoms(cells[i], base, w)}
		}
		return out
	}
	rows = append(rows, mk(t.Head, true))
	for _, r := range t.Rows {
		rows = append(rows, mk(r, false))
	}
	nat := make([]float32, n)
	minw := make([]float32, n)
	for _, r := range rows {
		for i, c := range r {
			var sum, widest float32
			for _, a := range c.atoms {
				if a.kind == aBreak {
					nat[i] = max(nat[i], sum)
					sum = 0
					continue
				}
				sum += a.w
				if a.kind != aSpace {
					widest = max(widest, a.w)
				}
			}
			nat[i] = max(nat[i], sum)
			minw[i] = max(minw[i], widest)
		}
	}
	avail := w - bw*float32(n+1) - 2*padX*float32(n)
	colw := make([]float32, n)
	var sumNat, sumMin float32
	for i := range nat {
		sumNat += nat[i]
		sumMin += minw[i]
	}
	switch {
	case sumNat <= avail:
		copy(colw, nat)
	case sumMin >= avail:
		copy(colw, minw)
	default:
		extra := avail - sumMin
		var want float32
		for i := range nat {
			want += nat[i] - minw[i]
		}
		for i := range nat {
			colw[i] = minw[i] + extra*(nat[i]-minw[i])/want
		}
	}
	top := b.at()
	totalW := bw * float32(n+1)
	for _, cw := range colw {
		totalW += cw + 2*padX
	}
	y := top + bw
	var rowTops []float32
	rowTops = append(rowTops, top)
	for ri, r := range rows {
		cx := x + bw
		rowH := float32(0)
		var blocks []*textBlock
		for ci, c := range r {
			align := AlignDefault
			if ci < len(t.Align) {
				align = t.Align[ci]
			}
			if align == AlignDefault && ri == 0 {
				align = AlignCenter
			}
			base := b.baseStyle()
			if ri == 0 {
				base.fk.bold = true
			}
			o := flowOpts{base: base, mul: b.lineMul(), align: align, sep: "\t"}
			if ci == 0 {
				o.sep = "\n"
				if ri == 0 {
					o.sep = "\n\n"
				}
			}
			tb := b.flowAt(c.atoms, cx+padX, y+padY, colw[ci], o)
			if tb != nil {
				blocks = append(blocks, tb)
				rowH = max(rowH, tb.h)
			}
			cx += colw[ci] + 2*padX + bw
		}
		if rowH == 0 {
			rowH = b.p.base * b.lineMul()
		}
		for _, tb := range blocks {
			b.sc.texts = append(b.sc.texts, tb)
		}
		y += rowH + 2*padY + bw
		rowTops = append(rowTops, y-bw)
	}
	// Grid: horizontal rules, then vertical.
	border := b.col("--border")
	for _, ry := range rowTops {
		b.sc.fills = append(b.sc.fills, fill{r: rectF{x, ry, x + totalW, ry + bw}, col: border})
	}
	vx := x
	for i := 0; i <= n; i++ {
		b.sc.fills = append(b.sc.fills, fill{r: rectF{vx, top, vx + bw, y}, col: border})
		if i < n {
			vx += colw[i] + 2*padX + bw
		}
	}
	b.y = y
}

// ---- cheap helpers ---------------------------------------------------------

type strut struct{ above, below float32 }

// strut is the line box of the block's own font: half-leading around the
// font's ascent and descent.
func (b *builder) strut(rs runStyle, mul float32) strut {
	sh := b.p.sc.shape(rs.fk, rs.px, "x")
	h := rs.px * mul
	lead := (h - (sh.asc + sh.dsc)) / 2
	return strut{above: lead + sh.asc, below: h - lead - sh.asc}
}
