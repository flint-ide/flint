// Package wtest is a headless frame loop for the widgets' tests: a layout
// context with a real input router, so events can be queued between frames.
package wtest

import (
	"image"

	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
)

// Window runs frames of a widget at 1 px per dp.
type Window struct {
	Router input.Router
	Gtx    layout.Context
	Shaper *text.Shaper
}

// New returns a Window of the given size.
func New(size image.Point) *Window {
	w := &Window{Shaper: text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))}
	w.Gtx = layout.Context{
		Ops:         new(op.Ops),
		Source:      w.Router.Source(),
		Constraints: layout.Exact(size),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
	return w
}

// Frame lays the widget out and hands the result to the router, so that the
// events queued afterwards reach its handlers.
func (w *Window) Frame(widget func(gtx layout.Context)) {
	w.Gtx.Reset()
	widget(w.Gtx)
	w.Router.Frame(w.Gtx.Ops)
}

// Press, Release and Move queue a mouse event at (x, y).
func (w *Window) Press(x, y int, buttons pointer.Buttons) { w.ptr(pointer.Press, x, y, buttons) }

// Release queues a button release at (x, y).
func (w *Window) Release(x, y int, buttons pointer.Buttons) { w.ptr(pointer.Release, x, y, buttons) }

// Move queues a pointer move at (x, y).
func (w *Window) Move(x, y int) { w.ptr(pointer.Move, x, y, 0) }

// Drag queues a pointer move to (x, y) with the primary button down; the router
// turns it into a drag event (it refuses Drag events as input).
func (w *Window) Drag(x, y int) { w.ptr(pointer.Move, x, y, pointer.ButtonPrimary) }

func (w *Window) ptr(k pointer.Kind, x, y int, b pointer.Buttons) {
	w.Router.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Buttons: b, Position: f32.Pt(float32(x), float32(y))})
}
