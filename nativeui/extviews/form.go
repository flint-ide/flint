package extviews

import (
	"image"
	"sync"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// fieldState is one field's widgets and state.
type fieldState struct {
	f      FormField
	ed     widget.Editor // text, numbers, lists (one entry per line)
	chk    widget.Bool   // booleans
	sel    widget.Clickable
	menu   menu   // an enum's drop-down
	choice string // an enum's chosen value

	srv  string // why form/submit refused the value
	snap string // the draft srv was reported for
	err  string // what is shown under the field this frame
}

func (s *fieldState) isEnum() bool {
	return s.f.Property.Type == "string" && len(s.f.Property.Enum) > 0
}

func (s *fieldState) draft() draft {
	switch {
	case s.f.Property.Type == "boolean":
		return draft{On: s.chk.Value}
	case s.isEnum():
		return draft{Text: s.choice}
	}
	return draft{Text: s.ed.Text()}
}

func (s *fieldState) snapshot() string {
	d := s.draft()
	if d.On {
		return "\x00on"
	}
	return d.Text
}

// formView draws a form view (ViewForm.tsx): one control per property type,
// the property's checks before anything is sent, the reasons the host or the
// extension gave under the fields, a problem with the form as a whole above
// the button and a confirmation next to it. A secret field is masked and
// starts empty. Typed values stay when the same form is loaded again (the
// Panel keeps this widget then).
type formView struct {
	cb     callbacks
	form   *Form
	fields []*fieldState
	submit widget.Clickable
	list   widget.List

	touched bool // the button was pressed: fields are checked while typing

	mu           sync.Mutex
	busy         bool
	problem      string
	note         string
	result       *FormResult // an answer waiting for the next frame (editors belong to the UI goroutine)
	clearSecrets bool
}

func newForm(v View, cb callbacks) *formView {
	f := &formView{cb: cb, form: v.Form}
	f.list.Axis = layout.Vertical
	if v.Form == nil {
		return f
	}
	drafts := initialDrafts(v.Form.Fields)
	for i, fd := range v.Form.Fields {
		s := &fieldState{f: fd}
		d := drafts[i]
		switch {
		case fd.Property.Type == "boolean":
			s.chk.Value = d.On
		case s.isEnum():
			s.choice = d.Text
			if s.choice == "" {
				s.choice = fd.Property.Enum[0]
			}
			s.menu.area.Activation = pointer.ButtonPrimary
			s.menu.area.AbsolutePosition = true
		default:
			s.ed.SingleLine = !fd.Multiline && fd.Property.Type != "array"
			s.ed.MaxLen = maxFieldLength
			if n := fd.Property.MaxLength; n > 0 {
				s.ed.MaxLen = min(n, maxFieldLength)
			}
			switch fd.Property.Type {
			case "integer":
				s.ed.Filter = "0123456789+-"
			case "number":
				s.ed.Filter = "0123456789+-.eE"
			}
			if fd.Secret {
				s.ed.Mask = '•'
			} else {
				s.ed.SetText(d.Text)
			}
		}
		f.fields = append(f.fields, s)
	}
	return f
}

// drafts are what the user has typed in every field.
func (f *formView) drafts() []draft {
	out := make([]draft, len(f.fields))
	for i, s := range f.fields {
		out[i] = s.draft()
	}
	return out
}

func (f *formView) fieldList() []FormField {
	out := make([]FormField, len(f.fields))
	for i, s := range f.fields {
		out[i] = s.f
	}
	return out
}

// press is a click on the button: check the values, and send them unless a
// submit is under way. It returns the reasons of the fields that failed.
func (f *formView) press() map[string]string {
	f.touched = true
	fields := f.fieldList()
	drafts := f.drafts()
	if bad := validateForm(fields, drafts); len(bad) > 0 {
		return bad
	}
	f.mu.Lock()
	if f.busy {
		f.mu.Unlock()
		return nil
	}
	f.busy, f.problem, f.note = true, "", ""
	f.mu.Unlock()
	values := submitValues(fields, drafts)
	go func() { // form/submit takes up to 30 s: never block the UI
		res, err := f.cb.submit(values)
		accepted := false
		f.mu.Lock()
		f.busy = false
		switch {
		case err != nil:
			f.problem = err.Error()
		default:
			f.result = &res
			f.problem = res.Error
			if len(res.Errors) == 0 && res.Error == "" {
				accepted = true
				f.note = res.Message
				if f.note == "" {
					f.note = "Done."
				}
				f.clearSecrets = true
			}
		}
		f.mu.Unlock()
		f.cb.redraw()
		if accepted && f.cb.accepted != nil {
			f.cb.accepted()
		}
	}()
	return nil
}

// Layout draws the form.
func (f *formView) Layout(gtx C, l *Look) D {
	for f.submit.Clicked(gtx) {
		f.press()
	}
	f.mu.Lock()
	busy, problem, note, res, clear := f.busy, f.problem, f.note, f.result, f.clearSecrets
	f.result, f.clearSecrets = nil, false
	f.mu.Unlock()
	if clear {
		f.touched = false
	}
	for _, s := range f.fields {
		if clear && s.f.Secret {
			s.ed.SetText("") // a secret that was sent is not kept
		}
		if res != nil {
			s.srv, s.snap = res.Errors[s.f.Property.Key], s.snapshot()
		}
		s.err = ""
		if f.touched {
			s.err = fieldError(s.f, valueOf(s.f, s.draft()))
		}
		if s.srv != "" && s.snap == s.snapshot() {
			s.err = s.srv
		}
		if s.err != "" {
			s.err = capital(s.err)
		}
	}
	desc := ""
	if f.form != nil {
		desc = f.form.Description
	}
	label := "Submit"
	if f.form != nil && f.form.Submit != "" {
		label = f.form.Submit
	}
	if busy {
		label = "Sending…"
	}
	return material.List(l.Mat, &f.list).Layout(gtx, len(f.fields)+3, func(gtx C, i int) D {
		return layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 2}.Layout(gtx, func(gtx C) D {
			switch {
			case i == 0:
				if desc == "" {
					return D{}
				}
				return l.label(desc, "--fg-muted").Layout(gtx)
			case i <= len(f.fields):
				return f.field(gtx, l, f.fields[i-1])
			case i == len(f.fields)+1:
				if problem == "" {
					return D{}
				}
				return banner(gtx, l, "--danger", problem)
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(l.primary(&f.submit, label).Layout),
				layout.Rigid(func(gtx C) D {
					if note == "" {
						return D{}
					}
					return layout.Inset{Left: 10}.Layout(gtx, l.label(note, "--fg-muted").Layout)
				}),
			)
		})
	})
}

func banner(gtx C, l *Look, col, msg string) D {
	c := l.C(col)
	return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx C) D {
				fillRR(gtx, withAlpha(c, 50), image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(4))
				return D{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx C) D {
				return layout.UniformInset(8).Layout(gtx, l.label(msg, col).Layout)
			}),
		)
	})
}

func (f *formView) field(gtx C, l *Look, s *fieldState) D {
	title := fieldLabel(s.f)
	if s.f.Required {
		title += " *"
	}
	input := func(gtx C) D {
		switch {
		case s.f.Property.Type == "boolean":
			c := material.CheckBox(l.Mat, &s.chk, title)
			c.IconColor = l.C("--accent")
			c.Color = l.C("--fg")
			c.TextSize = l.Mat.TextSize
			return c.Layout(gtx)
		case s.isEnum():
			return f.dropdown(gtx, l, s)
		}
		ed := material.Editor(l.Mat, &s.ed, s.f.Placeholder)
		ed.HintColor = l.C("--fg-faint")
		ed.SelectionColor = l.C("--selection")
		ed.Color = l.C("--fg")
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(520))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		multi := s.f.Multiline || s.f.Property.Type == "array"
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx C) D {
				sz := gtx.Constraints.Min
				col := l.C("--border")
				if gtx.Focused(&s.ed) {
					col = l.C("--accent")
				}
				if s.err != "" {
					col = l.C("--danger")
				}
				fillRR(gtx, col, image.Rectangle{Max: sz}, gtx.Dp(3))
				fillRR(gtx, l.C("--bg"), image.Rect(1, 1, sz.X-1, sz.Y-1), gtx.Dp(3))
				return D{Size: sz}
			}),
			layout.Stacked(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				if multi {
					gtx.Constraints.Min.Y = gtx.Dp(64)
				}
				return layout.UniformInset(6).Layout(gtx, ed.Layout)
			}),
		)
	}
	hint := func(gtx C) D {
		var kids []layout.FlexChild
		if s.err != "" {
			kids = append(kids, layout.Rigid(l.label(s.err, "--danger").Layout))
		}
		if d := s.f.Property.Description; d != "" {
			kids = append(kids, layout.Rigid(l.label(d, "--fg-muted").Layout))
		}
		if s.f.Property.Type == "array" && s.f.Placeholder == "" {
			kids = append(kids, layout.Rigid(l.caption("One per line", "--fg-faint").Layout))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if s.f.Property.Type == "boolean" {
				return D{}
			}
			return l.label(title, "--fg").Layout(gtx)
		}),
		layout.Rigid(input),
		layout.Rigid(hint),
	)
}

// dropdown is an enum's control. Gio has no select widget: this is a button
// and a menu.
//
// TODO: no keyboard support (REPORT.md, "Form").
func (f *formView) dropdown(gtx C, l *Look, s *fieldState) D {
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return s.sel.Layout(gtx, func(gtx C) D {
				return layout.Stack{}.Layout(gtx,
					layout.Expanded(func(gtx C) D {
						sz := gtx.Constraints.Min
						fillRR(gtx, l.C("--border"), image.Rectangle{Max: sz}, gtx.Dp(3))
						fillRR(gtx, l.C("--bg-raised"), image.Rect(1, 1, sz.X-1, sz.Y-1), gtx.Dp(3))
						return D{Size: sz}
					}),
					layout.Stacked(func(gtx C) D {
						return layout.Inset{Left: 8, Right: 8, Top: 5, Bottom: 5}.Layout(gtx, l.label(s.choice+"  ▾", "--fg").Layout)
					}),
				)
			})
		}),
		layout.Expanded(func(gtx C) D {
			return s.menu.layout(gtx, l, s.f.Property.Enum, func(i int) { s.choice = s.f.Property.Enum[i] })
		}),
	)
}
