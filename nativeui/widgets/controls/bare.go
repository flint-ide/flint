package controls

import (
	"gioui.org/io/key"
	"gioui.org/unit"
)

// BareProps are what a Bare editor shows.
type BareProps struct {
	// Mono selects the monospace families; Size is the text size (BodySize
	// when zero).
	Mono bool
	Size float32
	// Hint is shown while the text is empty.
	Hint string
}

// Bare is a single-line text editor with no frame: the editor inside a table
// cell or a tree row (style.css .inline-input, the grid's CellEditor). The
// caller draws what is around it. Enter submits (Submitted), Escape cancels
// (Cancelled); it takes the focus with Focus. Keep it between frames.
type Bare struct {
	fieldCore
}

// Layout draws the editor at the current origin in the width it is given.
func (b *Bare) Layout(gtx C, k *Kit, p BareProps) D {
	b.ed.SingleLine, b.ed.Submit = true, true
	b.ed.InputHint = key.HintText
	b.update(gtx)
	return b.editorText(gtx, k, TextStyle{Size: unit.Sp(p.Size), Mono: p.Mono}, p.Hint, false)
}
