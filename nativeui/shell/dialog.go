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
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/hand"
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
			return layout.Inset{Left: dp(8)}.Layout(gtx, func(gtx C) D { return hand.Over(gtx, b.Layout) })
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

// ---- prompts: one line of text asked for ----

// PromptOptions say what Shell.Prompt asks (the web UI's inline inputs:
// lsp rename, git's new branch, a new file's name).
type PromptOptions struct {
	// Title is the question ("Rename Symbol"); Message muted text below it.
	Title, Message string
	// Placeholder is the field's hint; Value its first text.
	Placeholder, Value string
	// SelectFrom and SelectTo select runes [SelectFrom, SelectTo) of
	// Value when the prompt opens; both 0 selects all of it (a file's
	// name without its extension: 0 and the dot's index).
	SelectFrom, SelectTo int
	// OKLabel is the confirm button's label ("OK" if empty).
	OKLabel string
	// Validate, if set, says what is wrong with a value ("" when nothing):
	// shown under the field, and Return does nothing meanwhile.
	Validate func(value string) string
	// Done gets the value and true on Return or OK, or "" and false on
	// Escape, Cancel or a click outside; on the UI goroutine.
	Done func(value string, ok bool)
}

type promptState struct {
	spec       PromptOptions
	ed         widget.Editor
	ok, cancel widget.Clickable
	focus      bool
	problem    string
}

// Prompt asks for one line of text over the window (replacing a prompt
// that is open, which is cancelled).
func (s *Shell) Prompt(p PromptOptions) {
	if old := s.prompt; old != nil {
		s.prompt = nil
		if old.spec.Done != nil {
			old.spec.Done("", false)
		}
	}
	st := &promptState{spec: p, focus: true}
	st.ed.SingleLine, st.ed.Submit = true, true
	st.ed.SetText(p.Value)
	n := len([]rune(p.Value))
	from, to := min(max(p.SelectFrom, 0), n), min(max(p.SelectTo, 0), n)
	if from == 0 && to == 0 {
		to = n
	}
	st.ed.SetCaret(to, from)
	s.prompt = st
	s.Invalidate()
}

// PromptOpen reports whether a prompt is open; PromptValue is its text.
func (s *Shell) PromptOpen() bool { return s.prompt != nil }

// PromptValue is the open prompt's text ("" without one).
func (s *Shell) PromptValue() string {
	if s.prompt == nil {
		return ""
	}
	return s.prompt.ed.Text()
}

// SetPromptValue replaces the open prompt's text (tests, programmatic use).
func (s *Shell) SetPromptValue(v string) {
	if s.prompt != nil {
		s.prompt.ed.SetText(v)
	}
}

// AnswerPrompt answers the open prompt as Return (ok) or Escape would; a
// value Validate rejects is not taken (false is returned).
func (s *Shell) AnswerPrompt(ok bool) bool {
	st := s.prompt
	if st == nil {
		return false
	}
	v := st.ed.Text()
	if ok && st.spec.Validate != nil {
		if st.problem = st.spec.Validate(v); st.problem != "" {
			s.Invalidate()
			return false
		}
	}
	s.prompt = nil
	if !ok {
		v = ""
	}
	if st.spec.Done != nil {
		st.spec.Done(v, ok)
	}
	s.Invalidate()
	return true
}

func (s *Shell) layoutPrompt(gtx C) {
	st := s.prompt
	if st.focus {
		st.focus = false
		gtx.Execute(key.FocusCmd{Tag: &st.ed})
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &st.ed, Name: key.NameEscape},
			key.Filter{Focus: &st.ed, Name: key.NameTab, Optional: key.ModShift},
		)
		if !ok {
			break
		}
		if e, isKey := ev.(key.Event); isKey && e.State == key.Press && e.Name == key.NameEscape {
			s.AnswerPrompt(false)
			return
		}
	}
	for {
		ev, ok := st.ed.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.SubmitEvent:
			if s.AnswerPrompt(true) {
				return
			}
		case widget.ChangeEvent:
			if st.spec.Validate != nil && st.problem != "" {
				st.problem = st.spec.Validate(st.ed.Text())
			}
		}
	}
	if st.ok.Clicked(gtx) {
		if s.AnswerPrompt(true) {
			return
		}
	}
	if st.cancel.Clicked(gtx) {
		s.AnswerPrompt(false)
		return
	}
	if Scrim(gtx, st) {
		s.AnswerPrompt(false)
		return
	}
	layout.N.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X*92/100, gtx.Dp(480))
		return layout.Inset{Top: dp(56)}.Layout(gtx, func(gtx C) D {
			rec := Record(gtx, func(gtx C) D {
				return Card(gtx, s.Color("--bg-raised"), s.Color("--border"), func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.UniformInset(dp(14)).Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								if st.spec.Title == "" {
									return D{}
								}
								l := material.Subtitle1(s.Mat, st.spec.Title)
								l.Color = s.Color("--fg")
								return layout.Inset{Bottom: dp(6)}.Layout(gtx, l.Layout)
							}),
							layout.Rigid(func(gtx C) D {
								if st.spec.Message == "" {
									return D{}
								}
								l := material.Body2(s.Mat, st.spec.Message)
								l.Color = s.Color("--fg-muted")
								return layout.Inset{Bottom: dp(8)}.Layout(gtx, l.Layout)
							}),
							layout.Rigid(func(gtx C) D {
								border := s.Color("--accent")
								if st.problem != "" {
									border = s.Color("--danger")
								}
								return Card(gtx, s.Color("--bg-editor"), border, func(gtx C) D {
									gtx.Constraints.Min.X = gtx.Constraints.Max.X
									return layout.UniformInset(dp(7)).Layout(gtx, func(gtx C) D {
										e := material.Editor(s.Mat, &st.ed, st.spec.Placeholder)
										e.Color, e.HintColor = s.Color("--fg"), s.Color("--fg-faint")
										e.SelectionColor = s.Color("--selection")
										return e.Layout(gtx)
									})
								})
							}),
							layout.Rigid(func(gtx C) D {
								if st.problem == "" {
									return D{}
								}
								return layout.Inset{Top: dp(4)}.Layout(gtx, func(gtx C) D { return s.Caption(gtx, st.problem, "--danger") })
							}),
							layout.Rigid(layout.Spacer{Height: dp(12)}.Layout),
							layout.Rigid(func(gtx C) D {
								label := st.spec.OKLabel
								if label == "" {
									label = "OK"
								}
								return promptButtons(gtx, s, &st.cancel, &st.ok, label)
							}),
						)
					})
				})
			})
			area := clip.Rect{Max: rec.Dims.Size}.Push(gtx.Ops)
			BlockPointer(gtx, &st.spec)
			area.Pop()
			rec.Call.Add(gtx.Ops)
			return rec.Dims
		})
	})
}

func promptButtons(gtx C, s *Shell, cancel, ok *widget.Clickable, label string) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
		layout.Rigid(func(gtx C) D {
			b := material.Button(s.Mat, cancel, "Cancel")
			b.Background, b.Color = s.Color("--bg-hover"), s.Color("--fg")
			return hand.Over(gtx, b.Layout)
		}),
		layout.Rigid(func(gtx C) D {
			b := material.Button(s.Mat, ok, label)
			b.Background, b.Color = s.Color("--accent"), s.Color("--accent-fg")
			return layout.Inset{Left: dp(8)}.Layout(gtx, func(gtx C) D { return hand.Over(gtx, b.Layout) })
		}),
	)
}

// ---- modals: an area's own card over the window ----

// Modal is a card an area shows over the window (the web UI's Modal:
// git's stash and worktree forms, Background Terminals, the VS Code import).
// The area draws its body; the shell draws the frame, the title, a scrim
// that takes the clicks behind it, and closes it on Escape (when nothing in
// it used the key) or a click on the scrim. The last one opened is on top.
type Modal struct {
	// Title is drawn at the top ("" for none).
	Title string
	// Width is the card's width (520 dp if 0; never wider than the
	// window).
	Width unit.Dp
	// Content draws the body.
	Content func(gtx C) D
	// OnClose is called when the user closes it (Escape, the scrim), not
	// when the area calls the close function OpenModal returned.
	OnClose func()
}

type modalState struct{ spec Modal }

// OpenModal shows m over the window; close takes it away.
func (s *Shell) OpenModal(m Modal) (close func()) {
	st := &modalState{spec: m}
	s.modals = append(s.modals, st)
	s.Invalidate()
	return func() {
		s.modals = slices.DeleteFunc(s.modals, func(x *modalState) bool { return x == st })
		s.Invalidate()
	}
}

// ModalOpen reports whether a modal is open.
func (s *Shell) ModalOpen() bool { return len(s.modals) > 0 }

// CloseTopModal closes the modal on top as the user would (OnClose runs).
func (s *Shell) CloseTopModal() {
	if len(s.modals) == 0 {
		return
	}
	st := s.modals[len(s.modals)-1]
	s.modals = s.modals[:len(s.modals)-1]
	if st.spec.OnClose != nil {
		st.spec.OnClose()
	}
	s.Invalidate()
}

func (s *Shell) layoutModals(gtx C) {
	for i, st := range slices.Clone(s.modals) {
		top := i == len(s.modals)-1
		if top {
			for {
				ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
				if !ok {
					break
				}
				if e, isKey := ev.(key.Event); isKey && e.State == key.Press {
					s.CloseTopModal()
					return
				}
			}
		}
		if Scrim(gtx, st) && top {
			s.CloseTopModal()
			return
		}
		layout.N.Layout(gtx, func(gtx C) D {
			w := st.spec.Width
			if w == 0 {
				w = 520
			}
			gtx.Constraints.Min = image.Point{}
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X*94/100, gtx.Dp(w))
			gtx.Constraints.Max.Y = max(gtx.Constraints.Max.Y-gtx.Dp(96), 0)
			return layout.Inset{Top: dp(56)}.Layout(gtx, func(gtx C) D {
				rec := Record(gtx, func(gtx C) D {
					return Card(gtx, s.Color("--bg-raised"), s.Color("--border"), func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.UniformInset(dp(16)).Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									if st.spec.Title == "" {
										return D{}
									}
									l := material.Subtitle1(s.Mat, st.spec.Title)
									l.Color = s.Color("--fg")
									return layout.Inset{Bottom: dp(10)}.Layout(gtx, l.Layout)
								}),
								layout.Rigid(func(gtx C) D {
									if st.spec.Content == nil {
										return D{}
									}
									return st.spec.Content(gtx)
								}),
							)
						})
					})
				})
				area := clip.Rect{Max: rec.Dims.Size}.Push(gtx.Ops)
				BlockPointer(gtx, &st.spec)
				area.Pop()
				rec.Call.Add(gtx.Ops)
				return rec.Dims
			})
		})
	}
}

// ---- focus after an overlay ----

// overlayState gives the focus back after a picker, menu, prompt, modal or
// dialog closed (the web UI's returnFocusIfLost): to the active tab's
// content or the side panel that had it when the first overlay opened, two
// frames after the last one closed, and only when the active tab and panel
// are still the same and neither of them took the focus meanwhile (what was
// chosen may have focused something on purpose).
type overlayState struct {
	wasOpen      bool
	restore      func()
	tab, panel   string
	pending      int
	pendingFn    func()
	pendTab      string
	pendingPanel string
}

func (s *Shell) anyOverlay() bool {
	return s.picker != nil || s.menu.open || s.prompt != nil || len(s.modals) > 0 || s.Dialogs.current() != nil
}

// focusTarget is how to give the focus back to what has it now, nil when
// neither the active tab's content nor the side panel says it has it.
func (s *Shell) focusTarget() func() {
	if c := s.activeContent(); c != nil && contentFocused(c) {
		if f, ok := c.(Focuser); ok {
			return f.Focus
		}
	}
	if p := s.panels.current(); p != nil && s.panels.visible && p.Content != nil && contentFocused(p.Content) {
		if f, ok := p.Content.(Focuser); ok {
			return f.Focus
		}
	}
	return nil
}

// FocusReporter is a tab's or a panel's content that says whether it holds
// the keyboard focus (FocusScoper's non-zero scope says so too): the focus
// comes back to it after an overlay closes.
type FocusReporter interface{ Focused() bool }

func contentFocused(c any) bool {
	if fr, ok := c.(FocusReporter); ok && fr.Focused() {
		return true
	}
	if fs, ok := c.(FocusScoper); ok && fs.FocusScope() != 0 {
		return true
	}
	return false
}

func (o *overlayState) frame(s *Shell) {
	open := s.anyOverlay()
	panel, _ := s.ActivePanel()
	switch {
	case open && !o.wasOpen:
		o.restore, o.tab, o.panel = s.focusTarget(), s.ActiveTab(), panel
		o.pending = 0
	case !open && o.wasOpen:
		if o.restore != nil {
			o.pending, o.pendingFn, o.pendTab, o.pendingPanel = 2, o.restore, o.tab, o.panel
			s.Invalidate()
		}
		o.restore = nil
	case !open && o.pending > 0:
		o.pending--
		if o.pending > 0 {
			s.Invalidate()
			break
		}
		if s.ActiveTab() == o.pendTab && panel == o.pendingPanel && s.focusTarget() == nil {
			o.pendingFn()
		}
		o.pendingFn = nil
	}
	o.wasOpen = open
}
