//go:build gio && !headless

package main

import (
	"context"
	"image"
	"image/color"
	"slices"
	"sync"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/theme"
)

// The Gio host's questions (uiHost.Ask and Choose): a modal dialog drawn in
// the window. Like the Wails host's native dialog, Cancel is the default:
// Esc and Return choose it, and nothing in the window behind the dialog
// takes input while it is up. The backend's goroutine waits for the answer
// or for its context to end.

// dialogCancel is the answer of Cancel (and of a context that ended).
const dialogCancel = -1

// dialogReq is one question.
type dialogReq struct {
	title, message string
	buttons        []string // the choices; Cancel comes after them
	cancelLabel    string   // "Cancel", or "Close" for a dialog that only informs
	done           chan int // buffered: the index chosen, dialogCancel for Cancel

	// The window's state for the dialog, used only on its goroutine.
	clicks []widget.Clickable
	cancel widget.Clickable
}

// dialogQueue holds the questions, the oldest on screen. Safe for
// concurrent use.
type dialogQueue struct {
	// changed asks the window for a frame (a question came or went).
	changed func()

	mu   sync.Mutex
	reqs []*dialogReq
}

// ask shows a question with buttons and Cancel (cancelLabel, "" for
// "Cancel"), and waits for the answer: the index of the button chosen, or
// dialogCancel for Cancel or when ctx ends first (the question is then taken
// off the screen).
func (q *dialogQueue) ask(ctx context.Context, title, message string, buttons []string, cancelLabel string) int {
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	r := &dialogReq{title: title, message: message, buttons: buttons, cancelLabel: cancelLabel, done: make(chan int, 1)}
	r.clicks = make([]widget.Clickable, len(buttons))
	q.mu.Lock()
	q.reqs = append(q.reqs, r)
	q.mu.Unlock()
	q.notify()
	select {
	case i := <-r.done:
		return i
	case <-ctx.Done():
	}
	if !q.remove(r) {
		return <-r.done // answered at the same time: the answer stands
	}
	q.notify()
	return dialogCancel
}

// current is the question on screen, nil for none.
func (q *dialogQueue) current() *dialogReq {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.reqs) == 0 {
		return nil
	}
	return q.reqs[0]
}

// answer answers r with the index of a button (dialogCancel for Cancel); a
// question already answered or withdrawn is left alone.
func (q *dialogQueue) answer(r *dialogReq, i int) {
	if i < dialogCancel || i >= len(r.buttons) {
		return
	}
	if q.remove(r) {
		r.done <- i
		q.notify()
	}
}

// remove takes r off the queue and reports whether it was there.
func (q *dialogQueue) remove(r *dialogReq) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.Index(q.reqs, r)
	if i < 0 {
		return false
	}
	q.reqs = slices.Delete(q.reqs, i, i+1)
	return true
}

func (q *dialogQueue) notify() {
	if q.changed != nil {
		q.changed()
	}
}

// dialogKey is what a key does in a dialog: Esc and Return choose Cancel
// (the default button), as in the Wails host's dialog; the other buttons
// are clicked. Other keys do nothing.
func dialogKey(name key.Name) (answer int, ok bool) {
	switch name {
	case key.NameEscape, key.NameReturn, key.NameEnter:
		return dialogCancel, true
	}
	return 0, false
}

// layoutDialog draws the question r over the window (gtx fills it) and
// handles its input. It is called after the window's content, so the dialog
// is on top and its scrim takes every pointer event.
func (q *dialogQueue) layoutDialog(gtx layout.Context, th *theme.Theme, mat *material.Theme, r *dialogReq) {
	// Keys: the dialog takes the focus and every key while it is up.
	// The focus is asked for until the dialog has it (the tag can take it
	// only after a frame registered it); Tab is taken below, so the focus
	// can't move to the window behind.
	if !gtx.Focused(r) {
		gtx.Execute(key.FocusCmd{Tag: r})
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: r},
			key.Filter{Name: key.NameEscape}, // also when a button has the focus
			key.Filter{Focus: r, Name: key.NameTab, Optional: key.ModShift},
			key.Filter{Focus: r, Name: key.NameReturn},
			key.Filter{Focus: r, Name: key.NameTab, Optional: key.ModShift},
			key.Filter{Focus: r, Name: key.NameReturn},
			key.Filter{Focus: r, Name: key.NameEnter},
		)
		if !ok {
			break
		}
		if e, isKey := ev.(key.Event); isKey && e.State == key.Press {
			if a, handled := dialogKey(e.Name); handled {
				q.answer(r, a)
				return
			}
		}
	}
	for i := range r.clicks {
		if r.clicks[i].Clicked(gtx) {
			q.answer(r, i)
			return
		}
	}
	if r.cancel.Clicked(gtx) {
		q.answer(r, dialogCancel)
		return
	}

	// The scrim: covers the window and takes its pointer events.
	size := gtx.Constraints.Max
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	blockPointer(gtx, r)
	paint.ColorOp{Color: scrimColor}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	area.Pop()

	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(480)))
		return card(gtx, th.Color("--bg-raised"), th.Color("--border"), func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Subtitle1(mat, r.title)
						l.Color = th.Color("--fg")
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(mat, r.message)
						l.Color = th.Color("--fg-muted")
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return dialogButtons(gtx, th, mat, r)
					}),
				)
			})
		})
	})
}

// dialogButtons lays out the choices and then Cancel, right-aligned; Cancel
// is drawn as the default (accent) button.
func dialogButtons(gtx layout.Context, th *theme.Theme, mat *material.Theme, r *dialogReq) layout.Dimensions {
	var children []layout.FlexChild
	children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Min.X}}
	}))
	for i := range r.buttons {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				b := material.Button(mat, &r.clicks[i], r.buttons[i])
				b.Background = th.Color("--bg-hover")
				b.Color = th.Color("--fg")
				return b.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout))
	}
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		b := material.Button(mat, &r.cancel, r.cancelLabel)
		b.Background = th.Color("--accent")
		b.Color = th.Color("--accent-fg")
		return b.Layout(gtx)
	}))
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// scrimColor darkens the window behind a dialog or the command list.
var scrimColor = color.NRGBA{A: 0x80}

// blockPointer makes the current clip area a pointer handler that takes
// presses, releases and scrolls, so nothing drawn under it gets them.
func blockPointer(gtx layout.Context, tag event.Tag) {
	event.Op(gtx.Ops, tag)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}); !ok {
			break
		}
	}
}

// card draws w on a filled, bordered rectangle sized to it.
func card(gtx layout.Context, bg, border color.NRGBA, w layout.Widget) layout.Dimensions {
	m := recordWidget(gtx, w)
	rr := gtx.Dp(unit.Dp(6))
	rect := image.Rectangle{Max: m.dims.Size}
	paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, rr).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.UniformRRect(rect, rr).Path(gtx.Ops), Width: 1}.Op())
	m.call.Add(gtx.Ops)
	return m.dims
}
