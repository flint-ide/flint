package ext

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"gioui.org/x/component"
)

type fieldState struct {
	f      Field
	ed     widget.Editor
	chk    widget.Bool
	sel    widget.Clickable // enum drop-down button
	selCtx component.ContextArea
	menu   component.MenuState
	opts   []widget.Clickable
	value  string // enum value
	err    string // shown error: the client-side one, else the server's while the value is unchanged
	srv    string // error from form/submit
	snap   string // the value srv was reported for
}

func (s *fieldState) snapshot() string {
	return s.ed.Text() + "\x00" + s.value + fmt.Sprint(s.chk.Value)
}

// Form draws a form view model: one widget per field type, client-side validation with the
// settings-schema keywords (required, minimum, maximum, maxLength, pattern, format), and the
// answer of form/submit (per-field errors, a general error, a confirmation message).
type Form struct {
	h      Host
	v      View
	fields []*fieldState
	submit widget.Clickable
	list   widget.List

	mu      sync.Mutex
	busy    bool
	general string
	okMsg   string
	touched bool
	res     *SubmitResult // answer waiting for the next frame (editors belong to the UI goroutine)
}

func NewForm(v View, h Host) *Form {
	f := &Form{h: h, v: v}
	f.list.Axis = layout.Vertical
	if len(v.Fields) > 50 {
		v.Fields = v.Fields[:50]
	}
	for _, fd := range v.Fields {
		s := &fieldState{f: fd}
		s.opts = make([]widget.Clickable, len(fd.Enum))
		init := fd.Value
		if init == nil {
			init = fd.Default
		}
		switch {
		case fd.Type == "boolean":
			b, _ := init.(bool)
			s.chk.Value = b
		case len(fd.Enum) > 0:
			s.value = fmt.Sprint(init)
			if init == nil && len(fd.Enum) > 0 {
				s.value = fd.Enum[0]
			}
		default:
			s.ed.SingleLine = !fd.Multiline && fd.Type != "array"
			if fd.MaxLength > 0 {
				s.ed.MaxLen = min(fd.MaxLength, 4096) // Editor has MaxLen: unlike Fyne's Entry
			}
			if fd.Secret {
				s.ed.Mask = '•'
			} else if init != nil {
				switch x := init.(type) {
				case float64:
					s.ed.SetText(strconv.FormatFloat(x, 'f', -1, 64))
				case []any:
					var ls []string
					for _, e := range x {
						ls = append(ls, fmt.Sprint(e))
					}
					s.ed.SetText(strings.Join(ls, "\n"))
				default:
					s.ed.SetText(fmt.Sprint(x))
				}
			}
		}
		f.fields = append(f.fields, s)
	}
	return f
}

var hostnameRE = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// value returns the typed value for form/submit and a client-side validation error.
func (s *fieldState) value2() (any, string) {
	f := s.f
	switch {
	case f.Type == "boolean":
		return s.chk.Value, ""
	case len(f.Enum) > 0:
		return s.value, ""
	}
	txt := s.ed.Text()
	switch f.Type {
	case "integer", "number":
		txt = strings.TrimSpace(txt)
		if txt == "" {
			if f.Required {
				return nil, "Required"
			}
			return nil, ""
		}
		n, err := strconv.ParseFloat(txt, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, "Not a number"
		}
		if f.Type == "integer" && n != math.Trunc(n) {
			return nil, "Not a whole number"
		}
		if f.Minimum != nil && n < *f.Minimum {
			return nil, fmt.Sprintf("At least %v", *f.Minimum)
		}
		if f.Maximum != nil && n > *f.Maximum {
			return nil, fmt.Sprintf("At most %v", *f.Maximum)
		}
		if f.Type == "integer" {
			return int64(n), ""
		}
		return n, ""
	case "array":
		var items []string
		for _, l := range strings.Split(txt, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				items = append(items, l)
			}
		}
		if f.Required && len(items) == 0 {
			return nil, "Required"
		}
		if f.Pattern != "" {
			re, err := regexp.Compile("^(?:" + f.Pattern + ")$")
			if err == nil {
				for _, it := range items {
					if !re.MatchString(it) {
						return nil, fmt.Sprintf("%q does not match %s", it, f.Pattern)
					}
				}
			}
		}
		return items, ""
	}
	if txt == "" {
		if f.Required {
			return nil, "Required"
		}
		return "", ""
	}
	if f.MaxLength > 0 && len([]rune(txt)) > min(f.MaxLength, 4096) {
		return nil, "Too long"
	}
	if f.Pattern != "" {
		if re, err := regexp.Compile(f.Pattern); err == nil && !re.MatchString(txt) {
			return nil, "Does not match " + f.Pattern
		}
	}
	switch f.Format {
	case "hostname":
		if !hostnameRE.MatchString(txt) {
			return nil, "Not a host name"
		}
	case "email":
		if _, err := mail.ParseAddress(txt); err != nil {
			return nil, "Not an email address"
		}
	case "uri", "url":
		if u, err := url.Parse(txt); err != nil || u.Scheme == "" {
			return nil, "Not a URI"
		}
	}
	return txt, ""
}

func (f *Form) validate() (map[string]any, bool) {
	vals := map[string]any{}
	ok := true
	for _, s := range f.fields {
		v, e := s.value2()
		s.err = e
		if e != "" {
			ok = false
			continue
		}
		if v != nil {
			vals[s.f.ID] = v
		}
	}
	return vals, ok
}

func (f *Form) Layout(gtx C, th *Theme) D {
	for f.submit.Clicked(gtx) {
		f.touched = true
		vals, ok := f.validate()
		f.mu.Lock()
		busy := f.busy
		if ok && !busy {
			f.busy, f.general, f.okMsg = true, "", ""
		}
		f.mu.Unlock()
		if ok && !busy {
			go func() { // form/submit takes up to 30 s: never block the UI
				res := f.h.Submit(vals)
				f.mu.Lock()
				f.busy, f.general, f.okMsg = false, res.Error, res.Message
				f.res = &res
				f.mu.Unlock()
				f.h.invalidate()
			}()
		}
	}
	f.mu.Lock()
	busy, general, okMsg, res := f.busy, f.general, f.okMsg, f.res
	f.res = nil
	f.mu.Unlock()
	for _, s := range f.fields {
		if res != nil {
			s.srv, s.snap = res.Errors[s.f.ID], s.snapshot()
		}
		if f.touched { // validate while typing once the user has pressed the button
			_, s.err = s.value2()
			if s.err == "" && s.srv != "" && s.snap == s.snapshot() {
				s.err = s.srv
			}
		}
	}
	return material.List(th.Theme, &f.list).Layout(gtx, len(f.fields)+3, func(gtx C, i int) D {
		return layout.Inset{Left: dp(12), Right: dp(12), Top: dp(6), Bottom: dp(2)}.Layout(gtx, func(gtx C) D {
			switch {
			case i == 0:
				if f.v.Description == "" {
					return D{}
				}
				return lbl(th, f.v.Description, th.C("--fg-muted")).Layout(gtx)
			case i <= len(f.fields):
				return f.field(gtx, th, f.fields[i-1])
			case i == len(f.fields)+1:
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if general == "" && okMsg == "" {
							return D{}
						}
						col, msg := th.C("--danger"), general
						if general == "" {
							col, msg = th.C("--ok"), okMsg
						}
						return banner(gtx, th, col, msg)
					}),
				)
			default:
				label := f.v.Submit
				if label == "" {
					label = "Submit"
				}
				if busy {
					label = "Sending…"
				}
				b := material.Button(th.Theme, &f.submit, label)
				return layout.W.Layout(gtx, b.Layout)
			}
		})
	})
}

func banner(gtx C, th *Theme, col color.NRGBA, msg string) D {
	return layout.Inset{Bottom: dp(6)}.Layout(gtx, func(gtx C) D {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx C) D {
				fillRR(gtx, withAlpha(col, 50), image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(4))
				return D{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx C) D {
				return layout.UniformInset(dp(8)).Layout(gtx, lbl(th, msg, col).Layout)
			}),
		)
	})
}

func (f *Form) field(gtx C, th *Theme, s *fieldState) D {
	fd := s.f
	title := fd.Title
	if title == "" {
		title = fd.ID
	}
	if fd.Required {
		title += " *"
	}
	input := func(gtx C) D {
		switch {
		case fd.Type == "boolean":
			c := material.CheckBox(th.Theme, &s.chk, title)
			c.IconColor = th.C("--accent")
			return c.Layout(gtx)
		case len(fd.Enum) > 0:
			return f.dropdown(gtx, th, s)
		}
		ed := material.Editor(th.Theme, &s.ed, fd.Placeholder)
		ed.HintColor = th.C("--fg-faint")
		ed.SelectionColor = withAlpha(th.C("--selection"), 200)
		ed.Color = th.C("--fg")
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(520))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx C) D {
				sz := gtx.Constraints.Min
				col := th.C("--border")
				if gtx.Focused(&s.ed) {
					col = th.C("--accent")
				}
				if s.err != "" {
					col = th.C("--danger")
				}
				fillRR(gtx, col, image.Rectangle{Max: sz}, gtx.Dp(3))
				fillRR(gtx, th.C("--bg"), image.Rect(1, 1, sz.X-1, sz.Y-1), gtx.Dp(3))
				return D{Size: sz}
			}),
			layout.Stacked(func(gtx C) D {
				in := layout.UniformInset(dp(6))
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				if s.f.Multiline || s.f.Type == "array" {
					gtx.Constraints.Min.Y = gtx.Dp(64)
				}
				return in.Layout(gtx, ed.Layout)
			}),
		)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if fd.Type == "boolean" {
				return D{}
			}
			return lbl(th, title, th.C("--fg")).Layout(gtx)
		}),
		layout.Rigid(input),
		layout.Rigid(func(gtx C) D {
			if s.err != "" {
				return lbl(th, s.err, th.C("--danger")).Layout(gtx)
			}
			if fd.Description != "" {
				return lbl(th, fd.Description, th.C("--fg-faint")).Layout(gtx)
			}
			return D{}
		}),
	)
}

// dropdown: Gio has no select widget; this is a button plus x/component's ContextArea and Menu.
func (f *Form) dropdown(gtx C, th *Theme, s *fieldState) D {
	s.selCtx.Activation = 1 // pointer.ButtonPrimary
	s.selCtx.AbsolutePosition = true
	for i := range s.opts {
		for s.opts[i].Clicked(gtx) {
			s.value = s.f.Enum[i]
			s.selCtx.Dismiss()
		}
	}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return s.sel.Layout(gtx, func(gtx C) D {
				return layout.Stack{}.Layout(gtx,
					layout.Expanded(func(gtx C) D {
						sz := gtx.Constraints.Min
						fillRR(gtx, th.C("--border"), image.Rectangle{Max: sz}, gtx.Dp(3))
						fillRR(gtx, th.C("--bg-raised"), image.Rect(1, 1, sz.X-1, sz.Y-1), gtx.Dp(3))
						return D{Size: sz}
					}),
					layout.Stacked(func(gtx C) D {
						return layout.Inset{Left: dp(8), Right: dp(8), Top: dp(5), Bottom: dp(5)}.Layout(gtx, lbl(th, s.value+"  ▾", th.C("--fg")).Layout)
					}),
				)
			})
		}),
		layout.Expanded(func(gtx C) D {
			return s.selCtx.Layout(gtx, func(gtx C) D {
				s.menu.Options = s.menu.Options[:0]
				for i, e := range s.f.Enum {
					i, e := i, e
					s.menu.Options = append(s.menu.Options, func(gtx C) D {
						mi := component.MenuItem(th.Theme, &s.opts[i], e)
						mi.Label.Color = th.C("--fg")
						mi.HoverColor = th.C("--bg-hover")
						return mi.Layout(gtx)
					})
				}
				return menuSurface(gtx, th, &s.menu)
			})
		}),
	)
}
