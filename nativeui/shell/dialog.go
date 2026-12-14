package shell

import (
	"context"
	"image"
	"regexp"
	"slices"
	"strings"
	"sync"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Modal dialogs: one at a time over the window, the oldest question first;
// nothing behind a dialog takes input. Two kinds:
//
//   - Ask, the backend's questions (uiHost.Ask / Choose): Cancel is the
//     default, as in the Wails host's native dialog: Escape and Return
//     choose it, the other buttons are clicked. The caller's goroutine waits
//     for the answer or for its context to end.
//   - Confirm, the UI's own (store/dialog.ts confirmAction, ConfirmDialog
//     .tsx): the message's question is the title, the rest below; the
//     confirm button is the default (Return), Escape cancels, a confirm
//     button that loses something is red.

// DialogCancel is the answer of Cancel (and of a context that ended).
const DialogCancel = -1

// Dialog is one question.
type Dialog struct {
	Title, Message string
	// Buttons are the choices; Cancel (CancelLabel, "Cancel" if empty)
	// comes after them.
	Buttons     []string
	CancelLabel string
	// Default is the index Return chooses; DialogCancel for Cancel.
	Default int
	// Destructive draws the buttons in --danger (the web UI's red confirm).
	Destructive bool

	done   chan int
	clicks []widget.Clickable
	cancel widget.Clickable
}

// Dialogs is the queue of questions. Safe for concurrent use.
type Dialogs struct {
	// changed asks the window for a frame (a question came or went).
	changed func()

	mu   sync.Mutex
	reqs []*Dialog
}

// NewDialogs makes a queue; changed (may be nil) asks the window for a frame
// when a question comes or goes. A host that answers the backend's
// questions before the shell exists makes it and hands it to New
// (Options.Dialogs).
func NewDialogs(changed func()) *Dialogs { return &Dialogs{changed: changed} }

// Ask shows a question with buttons and Cancel (cancelLabel, "" for
// "Cancel"), Cancel the default, and waits for the answer: the index of the
// button chosen, or DialogCancel for Cancel or when ctx ends first (the
// question is then taken off the screen). Call it off the UI goroutine.
func (q *Dialogs) Ask(ctx context.Context, title, message string, buttons []string, cancelLabel string) int {
	return q.Show(ctx, &Dialog{Title: title, Message: message, Buttons: buttons, CancelLabel: cancelLabel, Default: DialogCancel})
}

// Show shows d and waits for the answer (see Ask).
func (q *Dialogs) Show(ctx context.Context, d *Dialog) int {
	if d.CancelLabel == "" {
		d.CancelLabel = "Cancel"
	}
	d.done = make(chan int, 1)
	d.clicks = make([]widget.Clickable, len(d.Buttons))
	q.mu.Lock()
	q.reqs = append(q.reqs, d)
	q.mu.Unlock()
	q.notify()
	select {
	case i := <-d.done:
		return i
	case <-ctx.Done():
	}
	if !q.remove(d) {
		return <-d.done // answered at the same time: the answer stands
	}
	q.notify()
	return DialogCancel
}

// Current is the question on screen, nil for none.
func (q *Dialogs) Current() *Dialog { return q.current() }

func (q *Dialogs) current() *Dialog {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.reqs) == 0 {
		return nil
	}
	return q.reqs[0]
}

// Answer answers d with the index of a button (DialogCancel for Cancel); a
// question already answered or withdrawn, or an index out of range, is
// ignored.
func (q *Dialogs) Answer(d *Dialog, i int) {
	if i < DialogCancel || i >= len(d.Buttons) {
		return
	}
	if q.remove(d) {
		d.done <- i
		q.notify()
	}
}

func (q *Dialogs) remove(d *Dialog) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.Index(q.reqs, d)
	if i < 0 {
		return false
	}
	q.reqs = slices.Delete(q.reqs, i, i+1)
	return true
}

func (q *Dialogs) notify() {
	if q.changed != nil {
		q.changed()
	}
}

// Len is the number of questions waiting, the one on screen included.
func (q *Dialogs) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.reqs)
}

// DialogKey is what a key does in a dialog: Escape chooses Cancel, Return
// the default; other keys do nothing.
func DialogKey(d *Dialog, name key.Name) (answer int, ok bool) {
	switch name {
	case key.NameEscape:
		return DialogCancel, true
	case key.NameReturn, key.NameEnter:
		return d.Default, true
	}
	return 0, false
}

// Confirm asks the UI's own confirmation (confirmAction): message, Cancel
// and confirmLabel, the default; done gets the answer on the UI goroutine.
func (s *Shell) Confirm(message, confirmLabel string, done func(ok bool)) {
	title, desc := SplitConfirm(message)
	d := &Dialog{Title: title, Message: desc, Buttons: []string{confirmLabel}, Default: 0, Destructive: Destructive(confirmLabel)}
	go func() {
		ok := s.Dialogs.Show(context.Background(), d) == 0
		s.Post(func() { done(ok) })
	}()
}

// SplitConfirm splits a message after its first question: the question is
// the title, the rest the description; a message whose question comes last,
// or is longer than 120 characters, is all title (lib/confirmText.ts).
func SplitConfirm(message string) (title, description string) {
	t := strings.TrimSpace(message)
	loc := questionEnd.FindStringIndex(t)
	if loc == nil || loc[0]+1 > 120 {
		return t, ""
	}
	return t[:loc[0]+1], strings.TrimSpace(t[loc[0]+1:])
}

var questionEnd = regexp.MustCompile(`\?\s+\S`)

var destructive = regexp.MustCompile(`(?i)\b(delete|remove|discard|revert|clear|drop|reset|force|overwrite|kill|stop|uninstall|close|abort)\b`)

// Destructive reports whether a confirm button loses something (red).
func Destructive(label string) bool { return destructive.MatchString(label) }

// layout draws the question d over the window and handles its input.
func (q *Dialogs) layout(gtx C, s *Shell, d *Dialog) {
	// The dialog takes the focus and every key while it is up; Tab is
	// taken so the focus can't move to the window behind.
	if !gtx.Focused(d) {
		gtx.Execute(key.FocusCmd{Tag: d})
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: d},
			key.Filter{Name: key.NameEscape},
			key.Filter{Focus: d, Name: key.NameTab, Optional: key.ModShift},
			key.Filter{Focus: d, Name: key.NameReturn},
			key.Filter{Focus: d, Name: key.NameEnter},
		)
		if !ok {
			break
		}
		if e, isKey := ev.(key.Event); isKey && e.State == key.Press {
			if a, handled := DialogKey(d, e.Name); handled {
				q.Answer(d, a)
				return
			}
		}
	}
	for i := range d.clicks {
		if d.clicks[i].Clicked(gtx) {
			q.Answer(d, i)
			return
		}
	}
	if d.cancel.Clicked(gtx) {
		q.Answer(d, DialogCancel)
		return
	}
	Scrim(gtx, d)
	layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(480))
		return Card(gtx, s.Color("--bg-raised"), s.Color("--border"), func(gtx C) D {
			return layout.UniformInset(dp(16)).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						l := material.Subtitle1(s.Mat, d.Title)
						l.Color = s.Color("--fg")
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						if d.Message == "" {
							return D{}
						}
						return layout.Inset{Top: dp(8)}.Layout(gtx, func(gtx C) D {
							l := material.Body2(s.Mat, d.Message)
							l.Color = s.Color("--fg-muted")
							return l.Layout(gtx)
						})
					}),
					layout.Rigid(layout.Spacer{Height: dp(16)}.Layout),
					layout.Rigid(func(gtx C) D { return dialogButtons(gtx, s, d) }),
				)
			})
		})
	})
}

// dialogButtons: Cancel, then the choices, right-aligned; the default is
// drawn as the accent (or danger) button.
func dialogButtons(gtx C, s *Shell, d *Dialog) D {
	button := func(c *widget.Clickable, label string, def bool) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			b := material.Button(s.Mat, c, label)
			b.Background, b.Color = s.Color("--bg-hover"), s.Color("--fg")
			if def {
				b.Background, b.Color = s.Color("--accent"), s.Color("--accent-fg")
				if d.Destructive {
					b.Background = s.Color("--danger")
				}
			}
			return layout.Inset{Left: dp(8)}.Layout(gtx, b.Layout)
		})
	}
	children := []layout.FlexChild{layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} })}
	children = append(children, button(&d.cancel, d.CancelLabel, d.Default == DialogCancel))
	for i := range d.Buttons {
		children = append(children, button(&d.clicks[i], d.Buttons[i], d.Default == i))
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

var regexpSlash = regexp.MustCompile(` / `)
