package terminal

import (
	"encoding/binary"
	"hash/maphash"
	"image"
	"image/color"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"

	"flint/nativeui/terminal/vt"
)

// renderer turns vt.Frames into Gio ops (the spike's render.go). A row is
// laid out once per distinct content and replayed as a recorded macro after
// that. In the spike this helped typing and static screens, not floods of
// output, where nearly every row is new.
type renderer struct {
	sh       *text.Shaper
	typeface font.Typeface
	ppem     fixed.Int26_6
	cellW    float32 // advance of one cell, fractional px
	cellH    int
	baseline int // from the top of a cell
	pal      palette
	seed     maphash.Seed
	cache    map[uint64]*rowMacro
	tick     uint64
}

type rowMacro struct {
	ops  *op.Ops
	call op.CallOp
	used uint64
}

// maxCachedRows bounds the row cache; rows unused in the last two frames are
// dropped past it (the spike's value).
const maxCachedRows = 4000

func newRenderer(sh *text.Shaper, typeface font.Typeface, sizePx, lineHeight float32, pal palette) *renderer {
	r := &renderer{sh: sh, typeface: typeface, ppem: fixed.Int26_6(sizePx*64 + 0.5), pal: pal,
		seed: maphash.MakeSeed(), cache: map[uint64]*rowMacro{}}
	r.measure(sizePx, lineHeight)
	return r
}

func (r *renderer) params(bold, italic bool) text.Parameters {
	f := font.Font{Typeface: r.typeface}
	if bold {
		f.Weight = font.Bold
	}
	if italic {
		f.Style = font.Italic
	}
	return text.Parameters{Font: f, PxPerEm: r.ppem, MaxWidth: 1 << 20, LineHeightScale: 1, DisableSpaceTrim: true}
}

// measure sets the cell size from the advance of "M" in the regular face.
// The cell is lineHeight times the font's height, the glyphs centred in it.
func (r *renderer) measure(sizePx, lineHeight float32) {
	r.sh.LayoutString(r.params(false, false), "MMMMMMMMMM")
	var w, asc, desc fixed.Int26_6
	n := 0
	for g, ok := r.sh.NextGlyph(); ok; g, ok = r.sh.NextGlyph() {
		w += g.Advance
		asc, desc = g.Ascent, g.Descent
		n++
	}
	if n == 0 || w <= 0 {
		// No font at all: a rough monospace grid, so the widget still works.
		r.cellW = sizePx * 0.6
		asc, desc = fixed.Int26_6(sizePx*0.8*64), fixed.Int26_6(sizePx*0.2*64)
	} else {
		r.cellW = float32(w) / 64 / float32(n)
	}
	fontH := (asc + desc).Ceil()
	r.cellH = max(int(float32(fontH)*lineHeight+0.5), 1)
	r.baseline = (r.cellH-fontH)/2 + asc.Ceil()
}

func (r *renderer) x(col int) int { return int(float32(col)*r.cellW + 0.5) }

// hoverRange is a link under the pointer while the link modifier is held:
// cells [start, end) of viewport row row are underlined.
type hoverRange struct {
	row, start, end int
}

// drawFrame paints the frame's rows at the current origin.
func (r *renderer) drawFrame(ops *op.Ops, f *vt.Frame, focused bool, hover *hoverRange) {
	r.tick++
	for y := 0; y < f.Rows; y++ {
		var hv *hoverRange
		if hover != nil && hover.row == y {
			hv = hover
		}
		key := r.rowHash(f, y, focused, hv)
		m := r.cache[key]
		if m == nil {
			m = r.recordRow(f, y, focused, hv)
			r.cache[key] = m
		}
		m.used = r.tick
		st := op.Offset(image.Pt(0, y*r.cellH)).Push(ops)
		m.call.Add(ops)
		st.Pop()
	}
	if len(r.cache) > maxCachedRows {
		for k, m := range r.cache {
			if m.used+2 < r.tick {
				delete(r.cache, k)
			}
		}
	}
}

// rowHash hashes everything recordRow draws for row y.
func (r *renderer) rowHash(f *vt.Frame, y int, focused bool, hv *hoverRange) uint64 {
	var h maphash.Hash
	h.SetSeed(r.seed)
	var b [32]byte
	for _, c := range f.Row(y) {
		binary.LittleEndian.PutUint32(b[0:], uint32(c.Fg))
		binary.LittleEndian.PutUint32(b[4:], uint32(c.Bg))
		binary.LittleEndian.PutUint32(b[8:], uint32(c.UnderlineColor))
		b[12], b[13], b[14] = byte(c.Attrs), byte(c.Underline), c.Width
		b[15] = 0
		if c.Selected {
			b[15] = 1
		}
		b[16] = byte(len(c.Text))
		_, _ = h.Write(b[:17])
		_, _ = h.WriteString(c.Text)
	}
	b = [32]byte{}
	if f.Cursor.Visible && f.Cursor.Row == y {
		b[0] = 1
		binary.LittleEndian.PutUint32(b[1:], uint32(f.Cursor.Col))
		b[5] = byte(f.Cursor.Shape)
		if focused {
			b[6] = 1
		}
	}
	if hv != nil {
		b[7] = 1
		binary.LittleEndian.PutUint32(b[8:], uint32(hv.start))
		binary.LittleEndian.PutUint32(b[12:], uint32(hv.end))
	}
	_, _ = h.Write(b[:16])
	return h.Sum64()
}

type cellStyle struct {
	fg, bg   color.NRGBA
	bgSet    bool // the background differs from the default
	bold, it bool
	ul       vt.Underline
	ulc      color.NRGBA
	strike   bool
	hidden   bool
}

func (r *renderer) styleOf(c *vt.Cell, blockCursor bool) cellStyle {
	p := &r.pal
	var s cellStyle
	s.fg, s.bg = p.resolve(c.Fg, p.fg), p.resolve(c.Bg, p.bg)
	s.bgSet = !c.Bg.IsDefault()
	if c.Attrs&vt.AttrReverse != 0 {
		s.fg, s.bg = s.bg, s.fg
		s.bgSet = true
	}
	s.bold = c.Attrs&vt.AttrBold != 0
	if c.Attrs&vt.AttrFaint != 0 {
		s.fg = blend(s.fg, s.bg, 0.5)
	}
	s.it = c.Attrs&vt.AttrItalic != 0
	s.strike = c.Attrs&vt.AttrStrikethrough != 0
	s.hidden = c.Attrs&vt.AttrConceal != 0
	s.ul = c.Underline
	s.ulc = s.fg
	if !c.UnderlineColor.IsDefault() {
		s.ulc = p.resolve(c.UnderlineColor, s.fg)
	}
	if blockCursor {
		s.bg, s.fg, s.bgSet = p.cursor, p.cursorText, true
	}
	return s
}

func blend(a, b color.NRGBA, t float32) color.NRGBA {
	l := func(x, y uint8) uint8 { return uint8(float32(x)*(1-t) + float32(y)*t) }
	return color.NRGBA{R: l(a.R, b.R), G: l(a.G, b.G), B: l(a.B, b.B), A: 0xff}
}

func cellWidth(c *vt.Cell) int { return max(int(c.Width), 1) }

func (r *renderer) recordRow(f *vt.Frame, y int, focused bool, hv *hoverRange) *rowMacro {
	ops := new(op.Ops)
	rec := op.Record(ops)
	row := f.Row(y)
	cur := f.Cursor
	styles := make([]cellStyle, len(row))
	for x := range row {
		block := cur.Visible && cur.Row == y && cur.Col == x && cur.Shape == vt.CursorBlock && focused
		styles[x] = r.styleOf(&row[x], block)
		if hv != nil && x >= hv.start && x < hv.end {
			styles[x].ul = vt.UnderlineSingle
		}
	}
	// 1. Backgrounds other than the default, merged per run of one colour.
	for x := 0; x < len(row); {
		if row[x].Width == 0 || !styles[x].bgSet {
			x++
			continue
		}
		e := x + cellWidth(&row[x])
		for e < len(row) && (row[e].Width == 0 || (styles[e].bgSet && styles[e].bg == styles[x].bg)) {
			e++
		}
		r.rect(ops, r.x(x), 0, r.x(e), r.cellH, styles[x].bg)
		x = e
	}
	// 2. The selection, over the backgrounds (its colour may be translucent).
	for x := 0; x < len(row); {
		if !row[x].Selected {
			x++
			continue
		}
		e := x + 1
		for e < len(row) && row[e].Selected {
			e++
		}
		r.rect(ops, r.x(x), 0, r.x(e), r.cellH, r.pal.selection)
		x = e
	}
	// 3. Text. A run of plain ASCII in one style is shaped as one string;
	// anything else is placed cell by cell, so a fallback font with another
	// advance can't shift the grid.
	for x := 0; x < len(row); {
		c := &row[x]
		if c.Width == 0 || c.Text == " " || styles[x].hidden {
			x++
			continue
		}
		st := styles[x]
		if isPlainASCII(c.Text) {
			e := x + 1
			for e < len(row) && row[e].Width == 1 && isPlainASCII(row[e].Text) && !styles[e].hidden &&
				styles[e].bold == st.bold && styles[e].it == st.it && styles[e].fg == st.fg {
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
		if !r.drawBox(ops, c.Text, x, st) {
			r.glyphs(ops, c.Text, r.x(x), st)
		}
		x += cellWidth(c)
	}
	// 4. Underlines and strike-through.
	for x := 0; x < len(row); {
		if row[x].Width == 0 {
			x++
			continue
		}
		st := styles[x]
		w := cellWidth(&row[x])
		if st.ul != vt.UnderlineNone {
			e := x + w
			for e < len(row) && styles[e].ul == st.ul && styles[e].ulc == st.ulc {
				e += cellWidth(&row[e])
			}
			r.underline(ops, r.x(x), r.x(e), st)
		}
		if st.strike {
			r.rect(ops, r.x(x), r.cellH/2, r.x(x+w), r.cellH/2+1, st.fg)
		}
		x += w
	}
	// 5. Cursors other than the focused block (drawn as the cell's colours).
	if cur.Visible && cur.Row == y && cur.Col < len(row) {
		x0, x1 := r.x(cur.Col), r.x(cur.Col+cellWidth(&row[cur.Col]))
		c := r.pal.cursor
		switch {
		case cur.Shape == vt.CursorBlock && !focused:
			r.rect(ops, x0, 0, x1, 1, c)
			r.rect(ops, x0, r.cellH-1, x1, r.cellH, c)
			r.rect(ops, x0, 0, x0+1, r.cellH, c)
			r.rect(ops, x1-1, 0, x1, r.cellH, c)
		case cur.Shape == vt.CursorUnderline:
			r.rect(ops, x0, r.cellH-2, x1, r.cellH, c)
		case cur.Shape == vt.CursorBar:
			r.rect(ops, x0, 0, x0+2, r.cellH, c)
		}
	}
	return &rowMacro{ops: ops, call: rec.Stop()}
}

// isPlainASCII reports whether s is one printable ASCII character.
func isPlainASCII(s string) bool { return len(s) == 1 && s[0] >= 0x20 && s[0] < 0x7f }

func (r *renderer) rect(ops *op.Ops, x0, y0, x1, y1 int, c color.NRGBA) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	paint.FillShape(ops, c, clip.Rect{Min: image.Pt(x0, y0), Max: image.Pt(x1, y1)}.Op())
}

// glyphs shapes str and paints it with its first glyph's dot at
// (x, baseline). Colour emoji come as bitmaps.
func (r *renderer) glyphs(ops *op.Ops, str string, x int, st cellStyle) {
	r.sh.LayoutString(r.params(st.bold, st.it), str)
	var line []text.Glyph
	for g, ok := r.sh.NextGlyph(); ok; g, ok = r.sh.NextGlyph() {
		line = append(line, g)
	}
	if len(line) == 0 {
		return
	}
	defer op.Offset(image.Pt(x, r.baseline)).Push(ops).Pop()
	path := r.sh.Shape(line)
	cl := clip.Outline{Path: path}.Op().Push(ops)
	paint.ColorOp{Color: st.fg}.Add(ops)
	paint.PaintOp{}.Add(ops)
	cl.Pop()
	if call := r.sh.Bitmaps(line); call != (op.CallOp{}) {
		call.Add(ops)
	}
}

func (r *renderer) underline(ops *op.Ops, x0, x1 int, st cellStyle) {
	y := r.cellH - 2
	t := 1 + int(r.ppem.Round())/16
	switch st.ul {
	case vt.UnderlineDouble:
		r.rect(ops, x0, y-2, x1, y-2+t, st.ulc)
		r.rect(ops, x0, y+1, x1, y+1+t, st.ulc)
	case vt.UnderlineCurly:
		for x := x0; x < x1; x += 2 {
			dy := 0
			if (x-x0)/2%2 == 1 {
				dy = 2
			}
			r.rect(ops, x, y-1+dy, min(x+2, x1), y-1+dy+t, st.ulc)
		}
	case vt.UnderlineDotted:
		for x := x0; x < x1; x += 3 {
			r.rect(ops, x, y, min(x+1, x1), y+t, st.ulc)
		}
	case vt.UnderlineDashed:
		for x := x0; x < x1; x += 6 {
			r.rect(ops, x, y, min(x+4, x1), y+t, st.ulc)
		}
	default:
		r.rect(ops, x0, y, x1, y+t, st.ulc)
	}
}

// drawBox paints the box-drawing and block characters of U+2500–U+259F that
// are simple enough to draw exactly (light and heavy lines, blocks, shades),
// so lines join without the gaps a font leaves. It returns false for the
// rest, which the font draws.
//
// TODO(glyphs): double lines (U+2550–U+256C) fall back to the font; rounded
// corners are drawn square and dashed lines solid; blink (SGR 5) is not
// drawn (all as in the spike).
func (r *renderer) drawBox(ops *op.Ops, s string, col int, st cellStyle) bool {
	ch, size := utf8.DecodeRuneInString(s)
	if size != len(s) || ch < 0x2500 || ch > 0x259f {
		return false
	}
	x0, x1 := r.x(col), r.x(col+1)
	w, h := x1-x0, r.cellH
	if ch >= 0x2580 {
		switch {
		case ch == 0x2580:
			r.rect(ops, x0, 0, x1, h/2, st.fg)
		case ch == 0x2588:
			r.rect(ops, x0, 0, x1, h, st.fg)
		case ch == 0x258c:
			r.rect(ops, x0, 0, x0+w/2, h, st.fg)
		case ch == 0x2590:
			r.rect(ops, x0+w/2, 0, x1, h, st.fg)
		case ch >= 0x2591 && ch <= 0x2593:
			r.rect(ops, x0, 0, x1, h, blend(st.bg, st.fg, float32(ch-0x2590)/4))
		case ch >= 0x2581 && ch <= 0x2587:
			k := int(ch - 0x2580)
			r.rect(ops, x0, h-h*k/8, x1, h, st.fg)
		case ch >= 0x2589 && ch <= 0x258f:
			k := 8 - int(ch-0x2588)
			r.rect(ops, x0, 0, x0+w*k/8, h, st.fg)
		default:
			return false
		}
		return true
	}
	a, ok := boxArms[ch]
	if !ok {
		return false
	}
	cx, cy := x0+w/2, h/2
	light, heavy := 1, 2+h/16
	th := func(k uint8) int {
		if k == 2 {
			return heavy
		}
		return light
	}
	// Arms: left, right, up, down; 0 none, 1 light, 2 heavy.
	l, rt, u, d := a[0], a[1], a[2], a[3]
	mx, my := th(max(u, d)), th(max(l, rt))
	if l > 0 {
		r.rect(ops, x0, cy-th(l)/2, cx+mx/2+(mx&1), cy-th(l)/2+th(l), st.fg)
	}
	if rt > 0 {
		r.rect(ops, cx-mx/2, cy-th(rt)/2, x1, cy-th(rt)/2+th(rt), st.fg)
	}
	if u > 0 {
		r.rect(ops, cx-th(u)/2, 0, cx-th(u)/2+th(u), cy+my/2+(my&1), st.fg)
	}
	if d > 0 {
		r.rect(ops, cx-th(d)/2, cy-my/2, cx-th(d)/2+th(d), h, st.fg)
	}
	return true
}

// boxArms gives the left, right, up and down arm weights of the light and
// heavy box-drawing characters (the spike's table).
var boxArms = map[rune][4]uint8{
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
	// Rounded corners, drawn square.
	0x256d: {0, 1, 0, 1}, 0x256e: {1, 0, 0, 1}, 0x256f: {1, 0, 1, 0}, 0x2570: {0, 1, 1, 0},
	// Half lines.
	0x2574: {1, 0, 0, 0}, 0x2575: {0, 0, 1, 0}, 0x2576: {0, 1, 0, 0}, 0x2577: {0, 0, 0, 1},
	0x2578: {2, 0, 0, 0}, 0x2579: {0, 0, 2, 0}, 0x257a: {0, 2, 0, 0}, 0x257b: {0, 0, 0, 2},
	0x257c: {1, 2, 0, 0}, 0x257d: {0, 0, 1, 2}, 0x257e: {2, 1, 0, 0}, 0x257f: {0, 0, 2, 1},
	// Dashed lines, drawn solid.
	0x2504: {1, 1, 0, 0}, 0x2508: {1, 1, 0, 0}, 0x254c: {1, 1, 0, 0},
	0x2505: {2, 2, 0, 0}, 0x2509: {2, 2, 0, 0}, 0x254d: {2, 2, 0, 0},
	0x2506: {0, 0, 1, 1}, 0x250a: {0, 0, 1, 1}, 0x254e: {0, 0, 1, 1},
	0x2507: {0, 0, 2, 2}, 0x250b: {0, 0, 2, 2}, 0x254f: {0, 0, 2, 2},
}
