package main

import (
	"image"
	"image/color"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/image/math/fixed"
)

// Theme colours (Flint dark-ish).
var (
	defFg  = color.NRGBA{0xd4, 0xd4, 0xd4, 0xff}
	defBg  = color.NRGBA{0x1e, 0x1e, 0x1e, 0xff}
	selBg  = color.NRGBA{0x26, 0x4f, 0x78, 0xff}
	curCol = color.NRGBA{0xae, 0xaf, 0xad, 0xff}
)

const fontFamily = "DejaVu Sans Mono, WenQuanYi Zen Hei Mono, Noto Color Emoji, Unifont"

// Renderer turns Frames into Gio ops. A row is laid out once per distinct content (hash) and then
// replayed as a recorded macro, so scrolling output re-lays out only the rows that are new.
type Renderer struct {
	sh         *text.Shaper
	ppem       fixed.Int26_6
	CellW      float32 // advance of one cell, fractional px
	CellH      int
	asc        int
	cache      map[uint64]*rowMacro
	tick       uint64
	LaidOut    int // rows laid out in the last frame (cache misses)
	Replayed   int
	TotalLaid  int
	TotalFrame int
}

type rowMacro struct {
	ops  *op.Ops
	call op.CallOp
	used uint64
}

func NewRenderer(sizePx float32) *Renderer {
	r := &Renderer{sh: text.NewShaper(), cache: map[uint64]*rowMacro{}}
	r.ppem = fixed.I(int(sizePx))
	r.measure()
	return r
}

func (r *Renderer) params(bold, italic bool) text.Parameters {
	f := font.Font{Typeface: fontFamily}
	if bold {
		f.Weight = font.Bold
	}
	if italic {
		f.Style = font.Italic
	}
	return text.Parameters{Font: f, PxPerEm: r.ppem, MaxWidth: 1 << 20, LineHeightScale: 1, DisableSpaceTrim: true}
}

func (r *Renderer) measure() {
	r.sh.LayoutString(r.params(false, false), "MMMMMMMMMM")
	var w fixed.Int26_6
	var asc, desc fixed.Int26_6
	n := 0
	for g, ok := r.sh.NextGlyph(); ok; g, ok = r.sh.NextGlyph() {
		w += g.Advance
		asc, desc = g.Ascent, g.Descent
		n++
	}
	r.CellW = float32(w) / 64 / float32(n)
	r.asc = asc.Ceil()
	r.CellH = (asc + desc).Ceil()
}

func nrgba(c uint32, def color.NRGBA) color.NRGBA {
	if c == 0 {
		return def
	}
	return color.NRGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 0xff}
}

func blend(a, b color.NRGBA, t float32) color.NRGBA {
	l := func(x, y uint8) uint8 { return uint8(float32(x)*(1-t) + float32(y)*t) }
	return color.NRGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), 0xff}
}

type cellStyle struct {
	fg, bg   color.NRGBA
	bgDef    bool
	bold, it bool
	ul       ansi.Underline
	ulc      color.NRGBA
	strike   bool
	hidden   bool
}

func styleOf(c *Cell, cursor bool, cursorFocus bool) cellStyle {
	var s cellStyle
	s.fg, s.bg = nrgba(c.Fg, defFg), nrgba(c.Bg, defBg)
	s.bgDef = c.Bg == 0
	attr := c.Attr
	if attr&uv.AttrReverse != 0 {
		s.fg, s.bg = s.bg, s.fg
		s.bgDef = false
	}
	s.bold = attr&uv.AttrBold != 0
	if attr&uv.AttrFaint != 0 {
		s.fg = blend(s.fg, s.bg, 0.5)
	}
	s.it = attr&uv.AttrItalic != 0
	s.strike = attr&uv.AttrStrikethrough != 0
	s.hidden = attr&uv.AttrConceal != 0
	s.ul = ansi.Underline(c.Ulin)
	s.ulc = s.fg
	if c.UL != 0 {
		s.ulc = nrgba(c.UL, s.fg)
	}
	if c.Sel {
		s.bg = selBg
		s.bgDef = false
	}
	if cursor && cursorFocus {
		s.bg, s.fg = curCol, defBg
		s.bgDef = false
	}
	return s
}

// Layout draws the frame at the origin of gtx ops. focused controls the cursor look.
func (r *Renderer) Layout(ops *op.Ops, f *Frame, focused bool) {
	r.tick++
	r.LaidOut, r.Replayed = 0, 0
	for y := 0; y < f.Rows; y++ {
		key := f.Hash[y]
		if f.CurY == y && !focused {
			key ^= 0x9e3779b97f4a7c15
		}
		m := r.cache[key]
		if m == nil {
			m = r.recordRow(f, y, focused)
			r.cache[key] = m
			r.LaidOut++
		} else {
			r.Replayed++
		}
		m.used = r.tick
		st := op.Offset(image.Pt(0, y*r.CellH)).Push(ops)
		m.call.Add(ops)
		st.Pop()
	}
	r.TotalLaid += r.LaidOut
	r.TotalFrame++
	if len(r.cache) > 4000 {
		for k, m := range r.cache {
			if m.used+2 < r.tick {
				delete(r.cache, k)
			}
		}
	}
}

func (r *Renderer) x(col int) int { return int(float32(col)*r.CellW + 0.5) }

func (r *Renderer) recordRow(f *Frame, y int, focused bool) *rowMacro {
	ops := new(op.Ops)
	rec := op.Record(ops)
	row := f.Cells[y*f.Cols : (y+1)*f.Cols]
	styles := make([]cellStyle, len(row))
	for x := range row {
		cur := f.CurY == y && x == f.CurX && f.CurStyle <= 1 // block
		styles[x] = styleOf(&row[x], cur, true)
	}
	// 1. backgrounds, merged per run of equal colour
	for x := 0; x < len(row); {
		if row[x].W == 0 || styles[x].bgDef {
			x++
			continue
		}
		e := x + 1
		for e < len(row) && !styles[e].bgDef && styles[e].bg == styles[x].bg {
			e++
		}
		r.rect(ops, r.x(x), 0, r.x(e), r.CellH, styles[x].bg)
		x = e
	}
	// 2. text: runs of plain ASCII with the same style are shaped as one string; everything else
	// is placed cell by cell so a fallback font with a different advance can't shift the grid.
	for x := 0; x < len(row); {
		c := &row[x]
		if c.W == 0 || c.Text == " " || styles[x].hidden {
			x++
			continue
		}
		st := styles[x]
		if isASCII(c.Text) && !isBoxOrBlock(c.Text) {
			e := x + 1
			for e < len(row) && row[e].W == 1 && isASCII(row[e].Text) && !isBoxOrBlock(row[e].Text) && sameFont(styles[e], st) && styles[e].fg == st.fg {
				e++
			}
			buf := make([]byte, 0, e-x)
			for i := x; i < e; i++ {
				buf = append(buf, row[i].Text[0])
			}
			r.glyphs(ops, string(buf), r.x(x), st)
			x = e
			continue
		}
		if isBoxOrBlock(c.Text) && r.drawBox(ops, c.Text, x, st) {
			x++
			continue
		}
		r.glyphs(ops, c.Text, r.x(x), st)
		x += int(max8(c.W, 1))
	}
	// 3. decorations
	for x := 0; x < len(row); {
		if row[x].W == 0 {
			x++
			continue
		}
		st := styles[x]
		w := int(max8(row[x].W, 1))
		if st.ul != ansi.UnderlineNone {
			e := x + w
			for e < len(row) && styles[e].ul == st.ul && styles[e].ulc == st.ulc {
				e += int(max8(row[e].W, 1))
			}
			r.underline(ops, r.x(x), r.x(e), st)
			x = e
			continue
		}
		if st.strike {
			r.rect(ops, r.x(x), r.CellH/2, r.x(x+w), r.CellH/2+1, st.fg)
		}
		x += w
	}
	// 4. non-block cursors
	if f.CurY == y && f.CurX >= 0 {
		x0 := r.x(f.CurX)
		x1 := r.x(f.CurX + 1)
		switch {
		case f.CurStyle <= 1: // block: drawn as inverted cell above (outline when unfocused is handled by the key)
			if !focused {
				r.rect(ops, x0, 0, x1, 1, curCol)
				r.rect(ops, x0, r.CellH-1, x1, r.CellH, curCol)
				r.rect(ops, x0, 0, x0+1, r.CellH, curCol)
				r.rect(ops, x1-1, 0, x1, r.CellH, curCol)
			}
		case f.CurStyle <= 3: // underline
			r.rect(ops, x0, r.CellH-2, x1, r.CellH, curCol)
		default: // bar
			r.rect(ops, x0, 0, x0+2, r.CellH, curCol)
		}
	}
	call := rec.Stop()
	return &rowMacro{ops: ops, call: call}
}

func max8(a, b uint8) uint8 {
	if a > b {
		return a
	}
	return b
}

func sameFont(a, b cellStyle) bool { return a.bold == b.bold && a.it == b.it }

func isASCII(s string) bool { return len(s) == 1 && s[0] < 0x7f && s[0] >= 0x20 }

func isBoxOrBlock(s string) bool {
	if len(s) != 3 {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return r >= 0x2500 && r <= 0x259f
}

func (r *Renderer) rect(ops *op.Ops, x0, y0, x1, y1 int, c color.NRGBA) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	paint.FillShape(ops, c, clip.Rect{Min: image.Pt(x0, y0), Max: image.Pt(x1, y1)}.Op())
}

// glyphs shapes str and paints it with its first glyph at (x, baseline).
func (r *Renderer) glyphs(ops *op.Ops, str string, x int, st cellStyle) {
	r.sh.LayoutString(r.params(st.bold, st.it), str)
	var line []text.Glyph
	for g, ok := r.sh.NextGlyph(); ok; g, ok = r.sh.NextGlyph() {
		line = append(line, g)
	}
	if len(line) == 0 {
		return
	}
	defer op.Offset(image.Pt(x, r.asc)).Push(ops).Pop()
	path := r.sh.Shape(line)
	cl := clip.Outline{Path: path}.Op().Push(ops)
	paint.ColorOp{Color: st.fg}.Add(ops)
	paint.PaintOp{}.Add(ops)
	cl.Pop()
	if call := r.sh.Bitmaps(line); call != (op.CallOp{}) {
		call.Add(ops)
	}
}

func (r *Renderer) underline(ops *op.Ops, x0, x1 int, st cellStyle) {
	y := r.CellH - 2
	t := 1 + int(r.ppem.Round())/16
	switch st.ul {
	case ansi.UnderlineDouble:
		r.rect(ops, x0, y-2, x1, y-2+t, st.ulc)
		r.rect(ops, x0, y+1, x1, y+1+t, st.ulc)
	case ansi.UnderlineCurly:
		for x := x0; x < x1; x += 2 {
			dy := 0
			if (x-x0)/2%2 == 1 {
				dy = 2
			}
			r.rect(ops, x, y-1+dy, min(x+2, x1), y-1+dy+t, st.ulc)
		}
	case ansi.UnderlineDotted:
		for x := x0; x < x1; x += 3 {
			r.rect(ops, x, y, min(x+1, x1), y+t, st.ulc)
		}
	case ansi.UnderlineDashed:
		for x := x0; x < x1; x += 6 {
			r.rect(ops, x, y, min(x+4, x1), y+t, st.ulc)
		}
	default:
		r.rect(ops, x0, y, x1, y+t, st.ulc)
	}
}

// drawBox paints U+2500..U+259F that are simple enough to draw exactly (lines, blocks, shades).
// It returns false for the rest, which fall back to the font.
func (r *Renderer) drawBox(ops *op.Ops, s string, col int, st cellStyle) bool {
	ch, _ := utf8.DecodeRuneInString(s)
	x0, x1 := r.x(col), r.x(col+1)
	w, h := x1-x0, r.CellH
	switch {
	case ch >= 0x2580 && ch <= 0x259f:
		switch ch {
		case 0x2580:
			r.rect(ops, x0, 0, x1, h/2, st.fg)
		case 0x2588:
			r.rect(ops, x0, 0, x1, h, st.fg)
		case 0x258c:
			r.rect(ops, x0, 0, x0+w/2, h, st.fg)
		case 0x2590:
			r.rect(ops, x0+w/2, 0, x1, h, st.fg)
		case 0x2591, 0x2592, 0x2593:
			a := map[rune]float32{0x2591: .25, 0x2592: .5, 0x2593: .75}[ch]
			r.rect(ops, x0, 0, x1, h, blend(st.bg, st.fg, a))
		default:
			if ch >= 0x2581 && ch <= 0x2587 {
				k := int(ch - 0x2580)
				r.rect(ops, x0, h-h*k/8, x1, h, st.fg)
			} else if ch >= 0x2589 && ch <= 0x258f {
				k := 8 - int(ch-0x2588)
				r.rect(ops, x0, 0, x0+w*k/8, h, st.fg)
			} else {
				return false
			}
		}
		return true
	case ch >= 0x2500 && ch <= 0x257f:
		a, ok := boxArms[ch]
		if !ok {
			return false
		}
		cx, cy := x0+w/2, h/2
		lt, hv := 1, 2+h/16 // light and heavy thickness
		th := func(k uint8) int {
			if k == 2 {
				return hv
			}
			return lt
		}
		// arms: left,right,up,down: 0 none, 1 light, 2 heavy
		l, rr, u, d := a[0], a[1], a[2], a[3]
		mx := th(max8(u, d))
		my := th(max8(l, rr))
		if l > 0 {
			r.rect(ops, x0, cy-th(l)/2, cx+mx/2+(mx&1), cy-th(l)/2+th(l), st.fg)
		}
		if rr > 0 {
			r.rect(ops, cx-mx/2, cy-th(rr)/2, x1, cy-th(rr)/2+th(rr), st.fg)
		}
		if u > 0 {
			r.rect(ops, cx-th(u)/2, 0, cx-th(u)/2+th(u), cy+my/2+(my&1), st.fg)
		}
		if d > 0 {
			r.rect(ops, cx-th(d)/2, cy-my/2, cx-th(d)/2+th(d), h, st.fg)
		}
		return true
	}
	return false
}

// boxArms: left, right, up, down arm weights for the light/heavy box drawing characters.
var boxArms = func() map[rune][4]uint8 {
	m := map[rune][4]uint8{
		0x2500: {1, 1, 0, 0}, 0x2501: {2, 2, 0, 0}, 0x2502: {0, 0, 1, 1}, 0x2503: {0, 0, 2, 2},
		0x250c: {0, 1, 0, 1}, 0x250d: {0, 2, 0, 1}, 0x250e: {0, 1, 0, 2}, 0x250f: {0, 2, 0, 2},
		0x2510: {1, 0, 0, 1}, 0x2511: {2, 0, 0, 1}, 0x2512: {1, 0, 0, 2}, 0x2513: {2, 0, 0, 2},
		0x2514: {0, 1, 1, 0}, 0x2515: {0, 2, 1, 0}, 0x2516: {0, 1, 2, 0}, 0x2517: {0, 2, 2, 0},
		0x2518: {1, 0, 1, 0}, 0x2519: {2, 0, 1, 0}, 0x251a: {1, 0, 2, 0}, 0x251b: {2, 0, 2, 0},
		0x251c: {0, 1, 1, 1}, 0x251d: {0, 2, 1, 1}, 0x251e: {0, 1, 2, 1}, 0x251f: {0, 1, 1, 2},
		0x2520: {0, 1, 2, 2}, 0x2521: {0, 2, 2, 1}, 0x2522: {0, 2, 1, 2}, 0x2523: {0, 2, 2, 2},
		0x2524: {1, 0, 1, 1}, 0x2525: {2, 0, 1, 1}, 0x2526: {1, 0, 2, 1}, 0x2527: {1, 0, 1, 2},
		0x2528: {1, 0, 2, 2}, 0x2529: {2, 0, 2, 1}, 0x252a: {2, 0, 1, 2}, 0x252b: {2, 0, 2, 2},
		0x252c: {1, 1, 0, 1}, 0x252d: {2, 1, 0, 1}, 0x252e: {1, 2, 0, 1}, 0x252f: {2, 2, 0, 1},
		0x2530: {1, 1, 0, 2}, 0x2531: {2, 1, 0, 2}, 0x2532: {1, 2, 0, 2}, 0x2533: {2, 2, 0, 2},
		0x2534: {1, 1, 1, 0}, 0x2535: {2, 1, 1, 0}, 0x2536: {1, 2, 1, 0}, 0x2537: {2, 2, 1, 0},
		0x2538: {1, 1, 2, 0}, 0x2539: {2, 1, 2, 0}, 0x253a: {1, 2, 2, 0}, 0x253b: {2, 2, 2, 0},
		0x253c: {1, 1, 1, 1}, 0x253d: {2, 1, 1, 1}, 0x253e: {1, 2, 1, 1}, 0x253f: {2, 2, 1, 1},
		0x2540: {1, 1, 2, 1}, 0x2541: {1, 1, 1, 2}, 0x2542: {1, 1, 2, 2}, 0x2543: {2, 1, 2, 1},
		0x2544: {1, 2, 2, 1}, 0x2545: {2, 1, 1, 2}, 0x2546: {1, 2, 1, 2}, 0x2547: {2, 2, 2, 1},
		0x2548: {2, 2, 1, 2}, 0x2549: {2, 1, 2, 2}, 0x254a: {1, 2, 2, 2}, 0x254b: {2, 2, 2, 2},
		// rounded corners drawn square, and half lines
		0x256d: {0, 1, 0, 1}, 0x256e: {1, 0, 0, 1}, 0x256f: {1, 0, 1, 0}, 0x2570: {0, 1, 1, 0},
		0x2574: {1, 0, 0, 0}, 0x2575: {0, 0, 1, 0}, 0x2576: {0, 1, 0, 0}, 0x2577: {0, 0, 0, 1},
		0x2578: {2, 0, 0, 0}, 0x2579: {0, 0, 2, 0}, 0x257a: {0, 2, 0, 0}, 0x257b: {0, 0, 0, 2},
		0x257c: {1, 2, 0, 0}, 0x257d: {0, 0, 1, 2}, 0x257e: {2, 1, 0, 0}, 0x257f: {0, 0, 2, 1},
		// dashed variants drawn as solid
		0x2504: {1, 1, 0, 0}, 0x2508: {1, 1, 0, 0}, 0x254c: {1, 1, 0, 0}, 0x2505: {2, 2, 0, 0}, 0x2509: {2, 2, 0, 0}, 0x254d: {2, 2, 0, 0},
		0x2506: {0, 0, 1, 1}, 0x250a: {0, 0, 1, 1}, 0x254e: {0, 0, 1, 1}, 0x2507: {0, 0, 2, 2}, 0x250b: {0, 0, 2, 2}, 0x254f: {0, 0, 2, 2},
	}
	return m
}()
