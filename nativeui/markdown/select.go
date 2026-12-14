package markdown

import (
	"strings"
	"unicode"
)

// Hit testing and selection over the scene's text blocks. A position is a
// block (index into scene.texts) and a rune offset in that block's text.

type pos struct{ blk, off int }

func (a pos) less(b pos) bool { return a.blk < b.blk || (a.blk == b.blk && a.off < b.off) }

type hit struct {
	pos  pos
	link string // link under the point ("" when none)
	text bool   // the point is over text (not just near it)
}

// codeX maps an x in the viewport to content x for a code block, which
// scrolls sideways by hs.
func (s *scene) blockScroll(tb *textBlock, hs map[int]float32) float32 {
	if tb.code {
		return hs[tb.codeIdx]
	}
	return 0
}

// hit finds what is at (x, y) in scene coordinates. With no text at all it
// returns the zero hit.
func (s *scene) hit(x, y float32, hs map[int]float32) hit {
	if len(s.texts) == 0 {
		return hit{}
	}
	best, bestDX := -1, float32(0)
	for i, tb := range s.texts {
		if y < tb.y || y > tb.y+tb.h {
			continue
		}
		dx := float32(0)
		if x < tb.x {
			dx = tb.x - x
		} else if x > tb.x+tb.w {
			dx = x - (tb.x + tb.w)
		}
		if best < 0 || dx < bestDX {
			best, bestDX = i, dx
		}
	}
	if best < 0 {
		// Between blocks: before the first or after the nearest one above.
		for i, tb := range s.texts {
			if y < tb.y {
				return hit{pos: pos{i, 0}}
			}
		}
		last := len(s.texts) - 1
		return hit{pos: pos{last, len(s.texts[last].text)}}
	}
	tb := s.texts[best]
	h := tb.hitIn(x+s.blockScroll(tb, hs), y)
	h.pos.blk = best
	if tb.code && (x < tb.x || x > tb.x+tb.w) {
		h.text, h.link = false, ""
	}
	return h
}

func (tb *textBlock) hitIn(x, y float32) hit {
	li := len(tb.lines) - 1
	for i, l := range tb.lines {
		if y < l.y+l.h {
			li = i
			break
		}
	}
	l := &tb.lines[li]
	inY := y >= l.y && y <= l.y+l.h
	var first, last *frag
	for i := range l.frags {
		f := &l.frags[i]
		if f.hidden {
			continue
		}
		if first == nil {
			first = f
		}
		last = f
		if x < f.x {
			if f == first {
				return hit{pos: pos{off: f.runeStart}}
			}
			return hit{pos: pos{off: f.runeStart}, link: ""}
		}
		if x <= f.x+f.w {
			return hit{pos: pos{off: f.runeStart + f.runeAt(x)}, link: f.link, text: inY}
		}
	}
	if last == nil {
		// A line of nothing visible: its start.
		off := 0
		if len(l.frags) > 0 {
			off = l.frags[0].runeStart
		}
		return hit{pos: pos{off: off}}
	}
	return hit{pos: pos{off: last.runeStart + last.runeLen}}
}

// runeAt returns the rune boundary of the fragment nearest x.
func (f *frag) runeAt(x float32) int {
	if f.sh == nil { // image or checkbox: before or after the middle
		if x < f.x+f.w/2 {
			return 0
		}
		return f.runeLen
	}
	rel := x - f.textX()
	offs := f.sh.offs
	for k := 1; k < len(offs); k++ {
		if rel < (offs[k-1]+offs[k])/2 {
			return k - 1
		}
	}
	return len(offs) - 1
}

// xAt is the x (scene) of rune boundary k (0…runeLen) of the fragment.
func (f *frag) xAt(k int) float32 {
	if f.sh == nil {
		if k <= 0 {
			return f.x
		}
		return f.x + f.w
	}
	k = min(max(k, 0), len(f.sh.offs)-1)
	return f.textX() + f.sh.offs[k]
}

// ---- selection ---------------------------------------------------------------

// selection is the selected range; zero when none.
type selection struct {
	has    bool
	anchor pos
	head   pos
}

func (s selection) ordered() (a, b pos) {
	if s.head.less(s.anchor) {
		return s.head, s.anchor
	}
	return s.anchor, s.head
}

func (s selection) empty() bool { return !s.has || s.anchor == s.head }

// rangeIn returns the selected rune range of block i (from == to: none).
func (s selection) rangeIn(i int, n int) (from, to int) {
	if s.empty() {
		return 0, 0
	}
	a, b := s.ordered()
	if i < a.blk || i > b.blk {
		return 0, 0
	}
	from, to = 0, n
	if i == a.blk {
		from = a.off
	}
	if i == b.blk {
		to = b.off
	}
	return min(from, n), min(to, n)
}

// text returns the selected text: blocks joined by their separators.
func (s *scene) selectedText(sel selection) string {
	if sel.empty() {
		return ""
	}
	a, b := sel.ordered()
	var sb strings.Builder
	for i := a.blk; i <= b.blk && i < len(s.texts); i++ {
		tb := s.texts[i]
		from, to := sel.rangeIn(i, len(tb.text))
		if i > a.blk {
			sb.WriteString(tb.sep)
		}
		piece := string(tb.text[from:to])
		if i < b.blk {
			piece = strings.TrimRight(piece, " ")
		}
		sb.WriteString(piece)
	}
	return sb.String()
}

func (s *scene) plainText() string {
	if len(s.texts) == 0 {
		return ""
	}
	last := len(s.texts) - 1
	return s.selectedText(selection{has: true, anchor: pos{0, 0}, head: pos{last, len(s.texts[last].text)}})
}

func wordClass(r rune) int {
	switch {
	case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
		return 1
	case unicode.IsSpace(r):
		return 2
	}
	return 3
}

// wordAt returns the range of the word (or run of spaces or punctuation)
// around offset off of text.
func wordAt(text []rune, off int) (int, int) {
	if len(text) == 0 {
		return 0, 0
	}
	i := min(off, len(text)-1)
	c := wordClass(text[i])
	from, to := i, i+1
	for from > 0 && wordClass(text[from-1]) == c {
		from--
	}
	for to < len(text) && wordClass(text[to]) == c {
		to++
	}
	return from, to
}
