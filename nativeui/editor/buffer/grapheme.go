package buffer

import (
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/segmenter"
)

// segPool holds segmenters (go-text's UAX #29 implementation), which keep
// buffers between uses.
var segPool = sync.Pool{New: func() any { return new(segmenter.Segmenter) }}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// GraphemeBreaks appends to dst[:0] the grapheme cluster boundaries of s
// (UAX #29 extended grapheme clusters, from go-text's segmenter) as byte
// offsets, starting with 0 and ending with len(s). An invalid UTF-8 byte is a
// cluster of its own.
func GraphemeBreaks(s string, dst []int) []int {
	dst = append(dst[:0], 0)
	if s == "" {
		return dst
	}
	if isASCII(s) { // no two ASCII characters form one cluster except "\r\n", and lines have no "\n"
		for i := 1; i <= len(s); i++ {
			dst = append(dst, i)
		}
		return dst
	}
	rs := make([]rune, 0, len(s))
	offs := make([]int, 0, len(s)+1)
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		rs = append(rs, r)
		offs = append(offs, i)
		i += n
	}
	offs = append(offs, len(s))
	seg := segPool.Get().(*segmenter.Segmenter)
	seg.Init(rs)
	it := seg.GraphemeIterator()
	for it.Next() {
		g := it.Grapheme()
		dst = append(dst, offs[g.Offset+len(g.Text)])
	}
	segPool.Put(seg)
	return dst
}

// NextGraphemeIn returns the grapheme boundary after col in s, or len(s).
func NextGraphemeIn(s string, col int) int {
	if col >= len(s) {
		return len(s)
	}
	if s[col] < utf8.RuneSelf && (col+1 == len(s) || s[col+1] < utf8.RuneSelf) {
		return col + 1
	}
	for _, b := range GraphemeBreaks(s, nil) {
		if b > col {
			return b
		}
	}
	return len(s)
}

// PrevGraphemeIn returns the grapheme boundary before col in s, or 0.
func PrevGraphemeIn(s string, col int) int {
	if col <= 0 {
		return 0
	}
	// An ASCII character after another ASCII character is a cluster of its
	// own (a Prepend character before it would join it, hence the check).
	if col <= len(s) && s[col-1] < utf8.RuneSelf && (col == 1 || s[col-2] < utf8.RuneSelf) {
		return col - 1
	}
	br := GraphemeBreaks(s, nil)
	for i := len(br) - 1; i >= 0; i-- {
		if br[i] < col {
			return br[i]
		}
	}
	return 0
}

// NextGrapheme returns the position one grapheme cluster after p; at the end
// of a line that is the start of the next line.
func (b *Buffer) NextGrapheme(p Pos) Pos {
	s := b.Line(p.Line)
	if p.Col < len(s) {
		return Pos{p.Line, NextGraphemeIn(s, p.Col)}
	}
	if p.Line+1 < b.nlines {
		return Pos{p.Line + 1, 0}
	}
	return p
}

// PrevGrapheme returns the position one grapheme cluster before p; at the
// start of a line that is the end of the previous line.
func (b *Buffer) PrevGrapheme(p Pos) Pos {
	if p.Col > 0 {
		return Pos{p.Line, PrevGraphemeIn(b.Line(p.Line), p.Col)}
	}
	if p.Line > 0 {
		return Pos{p.Line - 1, len(b.Line(p.Line - 1))}
	}
	return p
}

// Character classes for word movement, as code editors do it: a run of
// letters, digits, marks and '_' is a word, a run of other non-space
// characters is a word too, and spaces separate them.
const (
	classSpace = iota
	classWord
	classPunct
)

func classOf(s string, col int) int {
	r, _ := utf8.DecodeRuneInString(s[col:])
	switch {
	case unicode.IsSpace(r):
		return classSpace
	case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
		return classWord
	}
	return classPunct
}

// NextWord returns the end of the word after p (skipping spaces first); at
// the end of a line it returns the start of the next line. Word ends are
// grapheme boundaries.
func (b *Buffer) NextWord(p Pos) Pos {
	s := b.Line(p.Line)
	if p.Col >= len(s) {
		return b.NextGrapheme(p)
	}
	br := GraphemeBreaks(s, nil)
	i := indexOf(br, p.Col)
	for i < len(br)-1 && classOf(s, br[i]) == classSpace {
		i++
	}
	if i < len(br)-1 {
		c := classOf(s, br[i])
		for i < len(br)-1 && classOf(s, br[i]) == c {
			i++
		}
	}
	return Pos{p.Line, br[i]}
}

// PrevWord returns the start of the word before p (skipping spaces first);
// at the start of a line it returns the end of the previous line.
func (b *Buffer) PrevWord(p Pos) Pos {
	if p.Col == 0 {
		return b.PrevGrapheme(p)
	}
	s := b.Line(p.Line)
	br := GraphemeBreaks(s, nil)
	i := indexOf(br, p.Col)
	for i > 0 && classOf(s, br[i-1]) == classSpace {
		i--
	}
	if i > 0 {
		c := classOf(s, br[i-1])
		for i > 0 && classOf(s, br[i-1]) == c {
			i--
		}
	}
	return Pos{p.Line, br[i]}
}

// WordAt returns the word (or run of spaces, or of punctuation) around p,
// as a double click selects it. At the end of a word it is that word.
func (b *Buffer) WordAt(p Pos) (from, to Pos) {
	s := b.Line(p.Line)
	if s == "" {
		return p, p
	}
	br := GraphemeBreaks(s, nil)
	i := indexOf(br, p.Col)
	if i == len(br)-1 || (i > 0 && classOf(s, br[i]) != classWord && classOf(s, br[i-1]) == classWord) {
		i--
	}
	c := classOf(s, br[i])
	j := i + 1
	for i > 0 && classOf(s, br[i-1]) == c {
		i--
	}
	for j < len(br)-1 && classOf(s, br[j]) == c {
		j++
	}
	return Pos{p.Line, br[i]}, Pos{p.Line, br[j]}
}

// indexOf returns the index of the last boundary at or before col.
func indexOf(br []int, col int) int {
	i := 0
	for i+1 < len(br) && br[i+1] <= col {
		i++
	}
	return i
}
