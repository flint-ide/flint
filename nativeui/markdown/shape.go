package markdown

import (
	"strings"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"
)

// fontKey picks a face: UI or monospace, regular or bold, upright or italic.
type fontKey struct{ mono, bold, italic bool }

type shapeKey struct {
	fk fontKey
	px float32
	s  string
}

// shaped is a string shaped on one line: its glyphs (X from the start of the
// string, Y 0 at the baseline), its size and the x of every rune boundary
// (for hit testing and selection).
type shaped struct {
	glyphs   []text.Glyph
	w        float32
	asc, dsc float32
	offs     []float32 // len = runes+1
}

// shaperCache shapes short strings (words) with Gio's text.Shaper and keeps
// the results; one per View, used on the UI goroutine only.
type shaperCache struct {
	sh       *text.Shaper
	ui, mono font.Typeface
	m        map[shapeKey]*shaped
}

// maxShapeCache bounds the cache: when full it starts over (words in use are
// shaped again on the next frame).
const maxShapeCache = 40000

func newShaperCache(sh *text.Shaper, ui, mono []string) *shaperCache {
	return &shaperCache{
		sh:   sh,
		ui:   font.Typeface(strings.Join(ui, ", ")),
		mono: font.Typeface(strings.Join(mono, ", ")),
		m:    map[shapeKey]*shaped{},
	}
}

func (c *shaperCache) font(fk fontKey) font.Font {
	f := font.Font{Typeface: c.ui}
	if fk.mono {
		f.Typeface = c.mono
	}
	if fk.bold {
		f.Weight = font.Bold
	}
	if fk.italic {
		f.Style = font.Italic
	}
	return f
}

// shape shapes s (no line breaks) at px pixels per em.
func (c *shaperCache) shape(fk fontKey, px float32, s string) *shaped {
	key := shapeKey{fk, px, s}
	if sh, ok := c.m[key]; ok {
		return sh
	}
	if len(c.m) >= maxShapeCache {
		c.m = map[shapeKey]*shaped{}
	}
	sh := c.doShape(fk, px, s)
	c.m[key] = sh
	return sh
}

func (c *shaperCache) doShape(fk fontKey, px float32, s string) *shaped {
	out := &shaped{}
	n := utf8.RuneCountInString(s)
	out.offs = make([]float32, 1, n+1)
	c.sh.LayoutString(text.Parameters{
		Font:             c.font(fk),
		PxPerEm:          fixed.Int26_6(px * 64),
		MaxWidth:         1 << 24,
		DisableSpaceTrim: true,
	}, s)
	var x0, y0 float32
	first := true
	var clusterStart float32
	runes := 0
	for {
		g, ok := c.sh.NextGlyph()
		if !ok {
			break
		}
		if g.Flags&text.FlagParagraphBreak != 0 && g.Runes == 0 && g.Advance == 0 {
			continue
		}
		if first {
			x0, y0 = float32(g.X)/64, float32(g.Y)
			first = false
		}
		g.X -= fixed.Int26_6(x0 * 64)
		g.Y -= int32(y0)
		out.glyphs = append(out.glyphs, g)
		if a := float32(g.Ascent) / 64; a > out.asc {
			out.asc = a
		}
		if d := float32(g.Descent) / 64; d > out.dsc {
			out.dsc = d
		}
		end := float32(g.X+g.Advance) / 64
		if end > out.w {
			out.w = end
		}
		if g.Flags&text.FlagClusterBreak != 0 {
			r := int(g.Runes)
			if r < 1 {
				r = 1
			}
			for j := 1; j <= r; j++ {
				out.offs = append(out.offs, clusterStart+(end-clusterStart)*float32(j)/float32(r))
			}
			runes += r
			clusterStart = end
		}
	}
	// Defensive: make offs exactly one entry per rune boundary.
	for len(out.offs) < n+1 {
		out.offs = append(out.offs, out.w)
	}
	out.offs = out.offs[:n+1]
	_ = runes
	return out
}
