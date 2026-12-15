// Package hand lays out a widget.Clickable that shows the hand cursor, as
// the web UI's buttons and links did (style.css gives every button
// cursor: pointer); list and menu rows keep the arrow, as they did there.
//
// Gio's widget.Clickable sets no cursor. Its Layout replays the content
// inside the clip area it registers for the clicks, so a cursor added first
// in the content is that area's cursor.
package hand

import (
	"image"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
)

// Layout lays out c around w with the hand cursor over it.
func Layout(gtx layout.Context, c *widget.Clickable, w layout.Widget) layout.Dimensions {
	return c.Layout(gtx, Cursor(w))
}

// Cursor is w with the hand cursor over the area it is laid out in: the
// content of a widget.Clickable (Layout) or of a material button.
func Cursor(w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		return w(gtx)
	}
}

// Over lays out w, a button that keeps its widget.Clickable inside (a
// material.ButtonStyle), with the hand cursor over it: the cursor is set on
// an area around w's, which the router falls back to (an area without a
// cursor of its own takes its parent's).
func Over(gtx layout.Context, w layout.Widget) layout.Dimensions {
	m := op.Record(gtx.Ops)
	d := w(gtx)
	call := m.Stop()
	defer clip.Rect(image.Rectangle{Max: d.Size}).Push(gtx.Ops).Pop()
	pointer.CursorPointer.Add(gtx.Ops)
	call.Add(gtx.Ops)
	return d
}
