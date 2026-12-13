package editor

// Line shaping. Every line is shaped with Gio's text.Shaper (go-text
// underneath: HarfBuzz-port shaping, font fallback, bidi runs), split at tabs
// so the editor controls tab stops. The result keeps the glyphs (for
// drawing, with their font face, so fallback fonts and bitmap emoji are drawn
// as shaped) and one entry per shaping cluster with its logical byte range
// and visual x range (for carets, selections and hit testing). Grapheme
// boundaries come from go-text's segmenter (buffer.GraphemeBreaks).

import (
	"sort"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"

	"flint/nativeui/editor/buffer"
)

// cluster is one shaping cluster, or a tab.
type cluster struct {
	b0, b1 int     // byte range in the line (logical)
	x0, x1 float32 // visual extent in px from the line's start
	rtl    bool
	g0, g1 int // glyph index range in shapedLine.glyphs
}

// shapedLine is one shaped line of text.
type shapedLine struct {
	glyphs   []text.Glyph // X is from the line start; Y is unused
	clusters []cluster    // sorted by b0
	width    float32
	breaks   []int // grapheme boundaries (byte offsets), including 0 and len
}

// lineShaper shapes lines and caches the result by content. It uses one
// text.Shaper, which must not be used on two goroutines at once.
type lineShaper struct {
	sh     *text.Shaper
	params text.Parameters
	cellW  float32
	tabW   float32
	// Two generations: lookups promote from old to cur; when cur is full,
	// old is dropped and cur becomes old. Memory stays bounded and lines in
	// use survive.
	cur, old map[string]*shapedLine
	limit    int
	// shaped counts lines shaped (for tests and statistics).
	shaped int
}

// shapeCacheLines bounds the shaped-line cache (per generation).
const shapeCacheLines = 8192

func newLineShaper(sh *text.Shaper, f font.Font, px float32, tabCols int) *lineShaper {
	ls := &lineShaper{sh: sh, cur: map[string]*shapedLine{}, limit: shapeCacheLines}
	ls.params = text.Parameters{
		Font:             f,
		PxPerEm:          fixed.Int26_6(px * 64),
		MaxWidth:         1 << 24,
		MaxLines:         1,
		DisableSpaceTrim: true,
	}
	if m := ls.shapeSegment("M"); len(m) > 0 {
		ls.cellW = float32(m[0].Advance) / 64
	}
	if ls.cellW <= 0 {
		ls.cellW = px / 2
	}
	ls.tabW = ls.cellW * float32(max(tabCols, 1))
	return ls
}

// shapeSegment shapes a string without tabs or newlines.
func (ls *lineShaper) shapeSegment(s string) []text.Glyph {
	if s == "" {
		return nil
	}
	ls.sh.LayoutString(ls.params, s)
	var out []text.Glyph
	for {
		g, ok := ls.sh.NextGlyph()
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

// line returns the shaped line for s. An edited line is a new key, so there
// is nothing to invalidate.
func (ls *lineShaper) line(s string) *shapedLine {
	if sl, ok := ls.cur[s]; ok {
		return sl
	}
	sl, ok := ls.old[s]
	if !ok {
		sl = ls.shape(s)
		ls.shaped++
	}
	if len(ls.cur) >= ls.limit {
		ls.old, ls.cur = ls.cur, make(map[string]*shapedLine, ls.limit)
	}
	ls.cur[s] = sl
	return sl
}

func (ls *lineShaper) shape(s string) *shapedLine {
	sl := &shapedLine{}
	x := float32(0)
	segStart := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != '\t' {
			continue
		}
		if i > segStart {
			x = ls.addSegment(sl, s[segStart:i], segStart, x)
		}
		if i < len(s) { // the tab itself
			next := (float32(int(x/ls.tabW+0.001)) + 1) * ls.tabW
			if next-x < ls.cellW*0.5 {
				next += ls.tabW
			}
			sl.clusters = append(sl.clusters, cluster{b0: i, b1: i + 1, x0: x, x1: next, g0: len(sl.glyphs), g1: len(sl.glyphs)})
			x = next
		}
		segStart = i + 1
	}
	sl.width = x
	sort.Slice(sl.clusters, func(i, j int) bool { return sl.clusters[i].b0 < sl.clusters[j].b0 })
	sl.breaks = buffer.GraphemeBreaks(s, nil)
	return sl
}

// TODO: a space next to fallback text takes the fallback font's width
// (17.4 px after an emoji, 3.6 px after CJK against an 8.4 px cell in the
// spike), so columns drift; runs need splitting to stay monospaced.

// addSegment shapes seg (which starts at byte off of the line) at x and
// appends its glyphs and clusters. Gio's NextGlyph yields glyphs in logical
// order; in a run that flows toward the origin (RTL) their X decreases, so
// the segment's left edge is the minimum X, not the first glyph's.
func (ls *lineShaper) addSegment(sl *shapedLine, seg string, off int, x float32) float32 {
	gs := ls.shapeSegment(seg)
	if len(gs) == 0 {
		return x
	}
	base := gs[0].X
	for _, g := range gs {
		base = min(base, g.X)
	}
	runeCursor := 0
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
			cur.rtl = g.Flags&text.FlagTowardOrigin != 0
			cur.b0 = off + runeToByte(seg, runeCursor)
			runeCursor += int(g.Runes)
			cur.b1 = off + runeToByte(seg, runeCursor)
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

// x returns the caret x for byte offset col (a grapheme boundary).
func (sl *shapedLine) x(col int) float32 {
	cs := sl.clusters
	if len(cs) == 0 {
		return 0
	}
	i := sort.Search(len(cs), func(i int) bool { return cs[i].b1 > col })
	if i == len(cs) {
		last := cs[len(cs)-1]
		if last.rtl {
			return last.x0
		}
		return last.x1
	}
	c := cs[i]
	if col <= c.b0 {
		if c.rtl {
			return c.x1
		}
		return c.x0
	}
	// Inside a shaping cluster (a grapheme boundary inside a ligature):
	// interpolate.
	f := float32(col-c.b0) / float32(c.b1-c.b0)
	if c.rtl {
		return c.x1 - f*(c.x1-c.x0)
	}
	return c.x0 + f*(c.x1-c.x0)
}

// col returns the grapheme boundary nearest to x (hit testing).
func (sl *shapedLine) col(x float32) int {
	best, bestD := 0, float32(1e9)
	for _, b := range sl.breaks {
		d := sl.x(b) - x
		if d < 0 {
			d = -d
		}
		if d < bestD {
			best, bestD = b, d
		}
	}
	return best
}
