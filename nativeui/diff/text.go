package diff

import (
	"image"
	"image/color"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"gioui.org/f32"
	giofont "gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/image/math/fixed"

	"flint/nativeui/editor/syntax"
	"flint/nativeui/theme"
)

// Drawing helpers: monospace lines with syntax colours (a reduced copy of
// the editor's line shaping, nativeui/editor/shaping.go: split at tabs,
// clusters with byte and x ranges; drawn as Gio paths, without the editor's
// glyph cache), and one-line UI text.

type cluster struct {
	b0, b1 int
	x0, x1 float32
	g0, g1 int
}

type shapedLine struct {
	glyphs   []text.Glyph // X from the line start
	clusters []cluster    // sorted by b0
	width    float32
}

// mono shapes and draws lines of one monospace face at one size.
type mono struct {
	sh       *text.Shaper
	params   text.Parameters
	px       float32
	cellW    float32
	tabW     float32
	lineH    float32
	baseline float32
	cache    map[string]*shapedLine
}

const monoCacheLines = 4096

func newMono(sh *text.Shaper, f giofont.Font, px, lineMul float32) *mono {
	m := &mono{sh: sh, px: px, cache: map[string]*shapedLine{}}
	m.params = text.Parameters{Font: f, PxPerEm: fixed.Int26_6(px * 64), MaxWidth: 1 << 24, MaxLines: 1, DisableSpaceTrim: true}
	ascent, descent := px*0.8, px*0.2
	if gs := m.segment("Mg"); len(gs) > 0 {
		ascent, descent = float32(gs[0].Ascent)/64, float32(gs[0].Descent)/64
	}
	if gs := m.segment("M"); len(gs) > 0 {
		m.cellW = float32(gs[0].Advance) / 64
	}
	if m.cellW <= 0 {
		m.cellW = px / 2
	}
	m.tabW = 4 * m.cellW
	m.lineH = float32(math.Round(float64(max(px*lineMul, ascent+descent))))
	m.baseline = float32(int((m.lineH-ascent-descent)/2 + ascent + 0.5))
	return m
}

func (m *mono) segment(s string) []text.Glyph {
	if s == "" {
		return nil
	}
	m.sh.LayoutString(m.params, s)
	var out []text.Glyph
	for {
		g, ok := m.sh.NextGlyph()
		if !ok {
			break
		}
		if g.Flags&text.FlagParagraphBreak != 0 && g.Runes == 0 && g.Advance == 0 {
			continue
		}
		out = append(out, g)
	}
	return out
}

func (m *mono) line(s string) *shapedLine {
	if sl, ok := m.cache[s]; ok {
		return sl
	}
	if len(m.cache) >= monoCacheLines {
		clear(m.cache)
	}
	sl := &shapedLine{}
	x := float32(0)
	seg := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != '\t' {
			continue
		}
		if i > seg {
			x = m.addSegment(sl, s[seg:i], seg, x)
		}
		if i < len(s) {
			next := (float32(int(x/m.tabW+0.001)) + 1) * m.tabW
			if next-x < m.cellW*0.5 {
				next += m.tabW
			}
			sl.clusters = append(sl.clusters, cluster{b0: i, b1: i + 1, x0: x, x1: next, g0: len(sl.glyphs), g1: len(sl.glyphs)})
			x = next
		}
		seg = i + 1
	}
	sl.width = x
	sort.Slice(sl.clusters, func(i, j int) bool { return sl.clusters[i].b0 < sl.clusters[j].b0 })
	m.cache[s] = sl
	return sl
}

func (m *mono) addSegment(sl *shapedLine, seg string, off int, x float32) float32 {
	gs := m.segment(seg)
	if len(gs) == 0 {
		return x
	}
	base := gs[0].X
	for _, g := range gs {
		base = min(base, g.X)
	}
	runes := 0
	cur := cluster{g0: len(sl.glyphs), x0: 1e9, x1: -1e9}
	end := x
	for _, g := range gs {
		gx := x + float32(g.X-base)/64
		g.X = fixed.Int26_6(gx * 64)
		sl.glyphs = append(sl.glyphs, g)
		cur.x0 = min(cur.x0, gx)
		cur.x1 = max(cur.x1, gx+float32(g.Advance)/64)
		end = max(end, gx+float32(g.Advance)/64)
		if g.Flags&text.FlagClusterBreak != 0 {
			cur.g1 = len(sl.glyphs)
			cur.b0 = off + runeToByte(seg, runes)
			runes += int(g.Runes)
			cur.b1 = off + runeToByte(seg, runes)
			sl.clusters = append(sl.clusters, cur)
			cur = cluster{g0: len(sl.glyphs), x0: 1e9, x1: -1e9}
		}
	}
	return end
}

func runeToByte(s string, r int) int {
	b := 0
	for r > 0 && b < len(s) {
		_, n := utf8.DecodeRuneInString(s[b:])
		b += n
		r--
	}
	return b
}

// x returns the x of byte offset col from the line's start.
func (sl *shapedLine) x(col int) float32 {
	cs := sl.clusters
	i := sort.Search(len(cs), func(i int) bool { return cs[i].b1 > col })
	if i == len(cs) {
		return sl.width
	}
	if col <= cs[i].b0 {
		return cs[i].x0
	}
	f := float32(col-cs[i].b0) / float32(cs[i].b1-cs[i].b0)
	return cs[i].x0 + f*(cs[i].x1-cs[i].x0)
}

// draw draws sl with its top-left at (x, y), coloured by spans (palette
// indexed by syntax.Kind), or all in one colour when palette is nil.
func (m *mono) draw(ops *op.Ops, sl *shapedLine, spans []syntax.Span, palette []color.NRGBA, one color.NRGBA, x, y float32) {
	if len(sl.glyphs) == 0 {
		return
	}
	colors := make([]color.NRGBA, len(sl.glyphs))
	si := 0
	for _, c := range sl.clusters {
		col := one
		if palette != nil {
			for si < len(spans) && int(spans[si].End) <= c.b0 {
				si++
			}
			k := syntax.Plain
			if si < len(spans) && int(spans[si].Start) <= c.b0 {
				k = spans[si].Kind
			}
			col = palette[min(int(k), len(palette)-1)]
		}
		for g := c.g0; g < c.g1; g++ {
			colors[g] = col
		}
	}
	base := y + m.baseline
	start := 0
	for i := 1; i <= len(sl.glyphs); i++ {
		if i < len(sl.glyphs) && colors[i] == colors[start] {
			continue
		}
		gs := sl.glyphs[start:i]
		gx := x + float32(gs[0].X)/64
		t := op.Affine(f32.AffineId().Offset(f32.Pt(gx, base))).Push(ops)
		st := clip.Outline{Path: m.sh.Shape(gs)}.Op().Push(ops)
		paint.ColorOp{Color: colors[start]}.Add(ops)
		paint.PaintOp{}.Add(ops)
		st.Pop()
		m.sh.Bitmaps(gs).Add(ops)
		t.Pop()
		start = i
	}
}

// palette returns the syntax colours of th, indexed by syntax.Kind.
func palette(th *theme.Theme) []color.NRGBA {
	p := make([]color.NRGBA, syntax.NumKinds)
	for k := syntax.Kind(0); k < syntax.NumKinds; k++ {
		p[k] = th.Color(k.ThemeVar())
	}
	return p
}

func fill(ops *op.Ops, r image.Rectangle, c color.NRGBA) {
	if c.A == 0 || r.Empty() {
		return
	}
	st := clip.Rect(r).Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	st.Pop()
}

func rectF(x0, y0, x1, y1 float32) image.Rectangle {
	return image.Rect(int(math.Round(float64(x0))), int(math.Round(float64(y0))), int(math.Round(float64(x1))), int(math.Round(float64(y1))))
}

// hatch fills r with diagonal stripes of c, the web view's spacer
// (repeating-linear-gradient(-45deg, transparent 0 6px, c 6px 8px)).
func hatch(ops *op.Ops, r image.Rectangle, c color.NRGBA, scale float32) {
	if r.Empty() {
		return
	}
	defer clip.Rect(r).Push(ops).Pop()
	period, w := 8*scale*float32(math.Sqrt2), 2*scale*float32(math.Sqrt2)
	h := float32(r.Dy())
	var p clip.Path
	p.Begin(ops)
	for x := float32(r.Min.X) - h; x < float32(r.Max.X); x += period {
		y0, y1 := float32(r.Min.Y), float32(r.Max.Y)
		p.MoveTo(f32.Pt(x, y1))
		p.LineTo(f32.Pt(x+h, y0))
		p.LineTo(f32.Pt(x+h+w, y0))
		p.LineTo(f32.Pt(x+w, y1))
		p.Close()
	}
	paint.FillShape(ops, c, clip.Outline{Path: p.End()}.Op())
}

// Gio blends in linear light, browsers in sRGB, so a translucent CSS
// colour (--diff-ins-bg is 8% green) painted as is comes out several times
// stronger than in the web UI. Where the background is known, over
// composites in sRGB and paints opaque; tint adjusts the alpha of a colour
// that must stay translucent (drawn over text).

func toLin(v uint8) float64 {
	f := float64(v) / 255
	if f <= 0.04045 {
		return f / 12.92
	}
	return math.Pow((f+0.055)/1.055, 2.4)
}

// over returns c composited over the opaque colour bg in sRGB, as a
// browser does.
func over(bg, c color.NRGBA) color.NRGBA {
	a := float32(c.A) / 255
	ch := func(b, f uint8) uint8 { return uint8(float32(b)*(1-a) + float32(f)*a + 0.5) }
	return color.NRGBA{R: ch(bg.R, c.R), G: ch(bg.G, c.G), B: ch(bg.B, c.B), A: 255}
}

// tint returns c with the alpha that, blended in linear light over bg,
// comes closest (least squares over the channels) to over(bg, c).
func tint(c, bg color.NRGBA) color.NRGBA {
	t := over(bg, c)
	var num, den float64
	for _, p := range [3][3]uint8{{c.R, bg.R, t.R}, {c.G, bg.G, t.G}, {c.B, bg.B, t.B}} {
		d := toLin(p[0]) - toLin(p[1])
		num += (toLin(p[2]) - toLin(p[1])) * d
		den += d * d
	}
	if den == 0 {
		return c
	}
	c.A = uint8(min(1, max(0, num/den))*255 + 0.5)
	return c
}

// withAlpha scales c's alpha by f (capped at opaque).
func withAlpha(c color.NRGBA, f float32) color.NRGBA {
	c.A = uint8(min(255, float32(c.A)*f+0.5))
	return c
}

// mix is c at alpha a/255, as CSS color-mix(in srgb, c a%, transparent).
func mix(c color.NRGBA, a uint8) color.NRGBA {
	c.A = uint8(uint16(c.A) * uint16(a) / 255)
	return c
}

// ui draws one line of UI text.
type ui struct {
	sh *text.Shaper
	th *theme.Theme
}

func (u ui) font() giofont.Font {
	return giofont.Font{Typeface: giofont.Typeface(strings.Join(u.th.UIFont, ", "))}
}

func (u ui) size() unit.Sp {
	if u.th.UISize > 0 {
		return unit.Sp(u.th.UISize)
	}
	return 13
}

// label draws s in c at size sp (0: the theme's UI size), vertically
// centred in a band h pixels high, truncated to the constraints' width.
func (u ui) label(gtx layout.Context, s string, c color.NRGBA, sp unit.Sp, h int) layout.Dimensions {
	if sp == 0 {
		sp = u.size()
	}
	rec := op.Record(gtx.Ops)
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	mat := rec.Stop()
	gtx.Constraints.Min = image.Point{}
	rec = op.Record(gtx.Ops)
	dims := widget.Label{MaxLines: 1}.Layout(gtx, u.sh, u.font(), sp, s, mat)
	call := rec.Stop()
	if h > dims.Size.Y {
		defer op.Offset(image.Pt(0, (h-dims.Size.Y)/2)).Push(gtx.Ops).Pop()
		dims.Size.Y = h
	}
	call.Add(gtx.Ops)
	return dims
}

// button is a flat toolbar button: label in --fg (--fg-faint when
// disabled), --bg-hover under the pointer.
func (u ui) button(gtx layout.Context, c *widget.Clickable, s string, enabled bool, h int) layout.Dimensions {
	if !enabled {
		gtx = gtx.Disabled()
	}
	return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		pad := gtx.Dp(8)
		rec := op.Record(gtx.Ops)
		g := gtx
		g.Constraints.Max.X = max(0, g.Constraints.Max.X-2*pad)
		col := u.th.Color("--fg")
		if !enabled {
			col = u.th.Color("--fg-faint")
		}
		d := u.label(g, s, col, unit.Sp(12), h)
		call := rec.Stop()
		size := image.Pt(d.Size.X+2*pad, h)
		if enabled && c.Hovered() {
			fill(gtx.Ops, image.Rectangle{Max: size}, u.th.Color("--bg-hover"))
		}
		st := op.Offset(image.Pt(pad, 0)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
		return layout.Dimensions{Size: size}
	})
}

// toolbar lays out children left to right in a band h high, with an
// expanding gap at index grow (-1: none), on --bg-editor with a --border
// line below (the web UI's ViewToolbar).
func (u ui) toolbar(gtx layout.Context, h int, grow int, items ...layout.Widget) layout.Dimensions {
	return u.bar(gtx, u.th.Color("--bg-editor"), h, grow, items...)
}

// bar is toolbar on the background bg.
func (u ui) bar(gtx layout.Context, bg color.NRGBA, h int, grow int, items ...layout.Widget) layout.Dimensions {
	w := gtx.Constraints.Max.X
	fill(gtx.Ops, image.Rect(0, 0, w, h), bg)
	fill(gtx.Ops, image.Rect(0, h-max(1, gtx.Dp(1)), w, h), u.th.Color("--border"))
	gap := gtx.Dp(6)
	// Measure the items after grow, so they can be right-aligned.
	type placed struct {
		call op.CallOp
		w    int
	}
	lay := func(it layout.Widget, maxW int) placed {
		rec := op.Record(gtx.Ops)
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(max(0, maxW), h)}
		d := it(g)
		return placed{rec.Stop(), d.Size.X}
	}
	x := gtx.Dp(8)
	var right []placed
	rightW := 0
	if grow >= 0 {
		for _, it := range items[grow:] {
			p := lay(it, w)
			right = append(right, p)
			rightW += p.w + gap
		}
		items = items[:grow]
	}
	for _, it := range items {
		p := lay(it, w-x-rightW)
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		p.call.Add(gtx.Ops)
		st.Pop()
		x += p.w + gap
	}
	x = max(x, w-rightW-gtx.Dp(4))
	for _, p := range right {
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		p.call.Add(gtx.Ops)
		st.Pop()
		x += p.w + gap
	}
	return layout.Dimensions{Size: image.Pt(w, h)}
}

// placeholder draws a message centred near the top of the area (the web
// UI's .placeholder), in c.
func (u ui) placeholder(gtx layout.Context, s string, c color.NRGBA) {
	g := gtx
	pad := gtx.Dp(16)
	g.Constraints.Max.X = max(0, g.Constraints.Max.X-2*pad)
	st := op.Offset(image.Pt(pad, pad)).Push(gtx.Ops)
	u.label(g, s, c, 0, 0)
	st.Pop()
}
