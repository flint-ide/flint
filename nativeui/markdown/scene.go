package markdown

import (
	"image"
	"image/color"
	"unicode"
)

// The scene is a Doc laid out for one width: a flat list of things to draw
// at absolute positions (px, from the top left of the content), and the text
// blocks that selection and hit testing work on. It has no Gio ops in it, so
// layout is testable without a window.

type runStyle struct {
	fk        fontKey
	px        float32
	col       color.NRGBA
	strike    bool
	underline bool
	code      bool
}

type atomKind uint8

const (
	aWord atomKind = iota
	aSpace
	aBreak
	aImage
	aBox // task list checkbox
)

// atom is the unit of line breaking: a word, a space, a line break, an
// image or a checkbox.
type atom struct {
	kind       atomKind
	text       string // what copying yields
	rs         runStyle
	link       string
	padL, padR float32 // inline code's horizontal padding
	w          float32 // advance width, pads included
	// aImage
	img        *imageEntry
	imgW, imgH float32
	// aBox
	checked bool
}

// frag is an atom placed on a line (a long word may be split in several).
type frag struct {
	kind       atomKind
	x, w       float32 // x of the left edge (pads included), width
	rs         runStyle
	link       string
	padL, padR float32
	text       string
	runeStart  int
	runeLen    int
	sh         *shaped
	hidden     bool // a space at the start or end of a line
	img        *imageEntry
	imgW, imgH float32
	checked    bool
}

// textX is where a fragment's glyphs start.
func (f *frag) textX() float32 { return f.x + f.padL }

type line struct {
	y, base, h float32 // top, baseline and height
	frags      []frag
}

// textBlock is a run of laid-out text that selection treats as a unit: a
// paragraph, a heading, a table cell, a code block.
type textBlock struct {
	x, y, w, h float32
	lines      []line
	text       []rune
	sep        string // goes before this block when copying after another
	// code blocks don't wrap; they scroll sideways inside [x, x+w].
	code     bool
	codeIdx  int
	contentW float32
	color    color.NRGBA // text colour (quote text is muted)
}

type rectF struct{ x0, y0, x1, y1 float32 }

func (r rectF) rect() image.Rectangle {
	return image.Rect(int(r.x0+0.5), int(r.y0+0.5), int(r.x1+0.5), int(r.y1+0.5))
}

// fill is a filled (rounded) rectangle; radii are NW, NE, SE, SW.
type fill struct {
	r     rectF
	col   color.NRGBA
	radii [4]float32
}

type markKind uint8

const (
	markDisc markKind = iota
	markCircle
	markSquare
	markNumber
)

// mark is a list marker, drawn but not selectable.
type mark struct {
	kind markKind
	x, y float32 // centre of a bullet; right edge and baseline of a number
	size float32
	col  color.NRGBA
	sh   *shaped
}

type scene struct {
	w, h    float32
	fills   []fill
	marks   []mark
	texts   []*textBlock
	anchors map[string]float32 // heading id → y
	// headingY[i] is the y of Doc.Headings[i].
	headingY []float32
	// nodes is how many code blocks there are (the length of code scroll state).
	codeBlocks int
	// baseLine is the body's line height in px.
	baseLine float32
}

func isSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }

// isWideBreak reports characters that may break a line on their own (CJK
// ideographs, kana, Hangul), since their text has no spaces.
func isWideBreak(r rune) bool {
	return r >= 0x2e80 && (unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) || (r >= 0x3000 && r <= 0x303f) || (r >= 0xff00 && r <= 0xffef))
}
