package vt

import (
	"image/color"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Color is a cell colour as the program chose it: the default colour, one of
// the 256 indexed colours, or a 24-bit RGB colour. The renderer resolves it
// against the theme, so a theme change recolours text already on screen.
type Color uint32

const (
	colorIndexed = 1 << 24
	colorRGB     = 2 << 24
	colorKind    = 0xff << 24
)

// DefaultColor is the terminal's default foreground or background.
const DefaultColor Color = 0

// IndexedColor returns indexed colour i (0–15: the ANSI colours of the theme,
// 16–255: the xterm 256-colour cube and grey ramp).
func IndexedColor(i uint8) Color { return Color(colorIndexed | uint32(i)) }

// RGBColor returns a 24-bit colour.
func RGBColor(r, g, b uint8) Color {
	return Color(colorRGB | uint32(r)<<16 | uint32(g)<<8 | uint32(b))
}

// IsDefault reports whether c is the default colour.
func (c Color) IsDefault() bool { return c == DefaultColor }

// Index returns the colour's index when it is an indexed colour.
func (c Color) Index() (uint8, bool) {
	return uint8(c), uint32(c)&colorKind == colorIndexed
}

// RGB returns the colour's components when it is a 24-bit colour.
func (c Color) RGB() (r, g, b uint8, ok bool) {
	return uint8(c >> 16), uint8(c >> 8), uint8(c), uint32(c)&colorKind == colorRGB
}

// colorOf converts a colour of the emulator (nil, ansi.BasicColor,
// ansi.IndexedColor or any color.Color for 24-bit colours).
func colorOf(c color.Color) Color {
	switch v := c.(type) {
	case nil:
		return DefaultColor
	case ansi.BasicColor:
		if v < 16 {
			return IndexedColor(uint8(v))
		}
	case ansi.IndexedColor:
		return IndexedColor(uint8(v))
	}
	r, g, b, _ := c.RGBA()
	return RGBColor(uint8(r>>8), uint8(g>>8), uint8(b>>8))
}

// Attr is a set of text attributes (SGR).
type Attr uint8

// Text attributes; the values are those of ultraviolet's Attr* constants, so
// a cell's attributes are copied without translation.
const (
	AttrBold          Attr = uv.AttrBold
	AttrFaint         Attr = uv.AttrFaint
	AttrItalic        Attr = uv.AttrItalic
	AttrBlink         Attr = uv.AttrBlink
	AttrRapidBlink    Attr = uv.AttrRapidBlink
	AttrReverse       Attr = uv.AttrReverse
	AttrConceal       Attr = uv.AttrConceal
	AttrStrikethrough Attr = uv.AttrStrikethrough
)

// Underline is an underline style (SGR 4, 4:x, 21).
type Underline uint8

// Underline styles, with the values of ansi.Underline*.
const (
	UnderlineNone   Underline = Underline(ansi.UnderlineNone)
	UnderlineSingle Underline = Underline(ansi.UnderlineSingle)
	UnderlineDouble Underline = Underline(ansi.UnderlineDouble)
	UnderlineCurly  Underline = Underline(ansi.UnderlineCurly)
	UnderlineDotted Underline = Underline(ansi.UnderlineDotted)
	UnderlineDashed Underline = Underline(ansi.UnderlineDashed)
)

// Cell is a copy of one screen cell in plain values, safe to keep after the
// screen's lock is released.
type Cell struct {
	// Text is the grapheme cluster in the cell: " " for a blank cell, "" for
	// the second column of a wide character.
	Text string
	// Width is 1 or 2, or 0 for the second column of a wide character.
	Width uint8
	// Fg, Bg and UnderlineColor are the cell's colours; a default
	// UnderlineColor means the foreground.
	Fg, Bg, UnderlineColor Color
	Attrs                  Attr
	Underline              Underline
	// Link is the cell's OSC 8 hyperlink: an index into Frame.Links, 0 for
	// none.
	Link uint16
	// Selected is true when the cell is in the selection.
	Selected bool
}

// CursorShape is the shape a program asked for with DECSCUSR.
type CursorShape uint8

// Cursor shapes.
const (
	CursorBlock CursorShape = iota
	CursorUnderline
	CursorBar
)

// Cursor is the cursor of a Frame.
type Cursor struct {
	// Col and Row are in viewport cells.
	Col, Row int
	// Visible is false when the program hid the cursor or the viewport is
	// scrolled away from it.
	Visible bool
	Shape   CursorShape
	Blink   bool
}

// Frame is a copy of what the viewport shows.
type Frame struct {
	Cols, Rows int
	// Cells holds Rows rows of Cols cells.
	Cells []Cell
	// Links are the OSC 8 URLs of the frame's cells; Links[0] is "".
	Links  []string
	Cursor Cursor
	// Top is the absolute row (see Screen) of the first viewport row.
	Top int
	// ScrollbackLen is the number of lines in the scrollback, and Offset how
	// many lines the viewport is scrolled up from the bottom.
	ScrollbackLen, Offset int
	// AltScreen is true while a full-screen program uses the alternate
	// screen.
	AltScreen bool
	// Generation is Screen.Generation at the time of the copy.
	Generation uint64
}

// Row returns the cells of viewport row y.
func (f *Frame) Row(y int) []Cell { return f.Cells[y*f.Cols : (y+1)*f.Cols] }

func cursorShape(s cvt.CursorStyle) CursorShape {
	switch s {
	case cvt.CursorUnderline:
		return CursorUnderline
	case cvt.CursorBar:
		return CursorBar
	}
	return CursorBlock
}

// copyCell fills dst from an emulator cell (nil: blank).
func copyCell(dst *Cell, c *uv.Cell) {
	if c == nil {
		*dst = Cell{Text: " ", Width: 1}
		return
	}
	dst.Text = c.Content
	switch {
	case c.Width == 0 && c.Content == "":
		dst.Width = 0
	case c.Width >= 2:
		dst.Width = 2
	default:
		dst.Width = 1
		if dst.Text == "" {
			dst.Text = " "
		}
	}
	dst.Fg, dst.Bg = colorOf(c.Style.Fg), colorOf(c.Style.Bg)
	dst.UnderlineColor = colorOf(c.Style.UnderlineColor)
	dst.Attrs, dst.Underline = Attr(c.Style.Attrs), Underline(c.Style.Underline)
	dst.Link, dst.Selected = 0, false
}
