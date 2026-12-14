package remote

import (
	"image"
	"image/color"
	"strconv"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// ui keeps the widgets of a view by key between frames and runs what was
// clicked after the frame's layout, so a click never changes a list being
// drawn.

type (
	C = layout.Context
	D = layout.Dimensions
)

type ui struct {
	s      *shell.Shell
	k      *controls.Kit
	btns   map[string]*controls.Button
	inputs map[string]*controls.Input
	areas  map[string]*controls.TextArea
	checks map[string]*controls.Checkbox
	sels   map[string]*controls.Select
	clicks map[string]*widget.Clickable
	list   widget.List
	acts   []func()
}

func newUI(s *shell.Shell) *ui {
	u := &ui{s: s, k: controls.NewKit(s.Theme, s.UIShaper), btns: map[string]*controls.Button{},
		inputs: map[string]*controls.Input{}, areas: map[string]*controls.TextArea{},
		checks: map[string]*controls.Checkbox{}, sels: map[string]*controls.Select{}, clicks: map[string]*widget.Clickable{}}
	u.list.Axis = layout.Vertical
	return u
}

func get[T any](m map[string]*T, key string) *T {
	v := m[key]
	if v == nil {
		v = new(T)
		m[key] = v
	}
	return v
}

// later runs f after this frame's layout.
func (u *ui) later(f func()) { u.acts = append(u.acts, f) }

// flush runs what the frame's clicks asked for.
func (u *ui) flush() {
	acts := u.acts
	u.acts = nil
	for _, f := range acts {
		f()
	}
	if len(acts) > 0 {
		u.s.Invalidate() // show what they changed
	}
}

// page draws rows in a scrolling column with padding and runs the clicks.
func (u *ui) page(gtx C, rows []layout.Widget) D {
	defer u.flush()
	shell.FillMax(gtx, u.s.Color("--bg-editor"))
	return u.list.Layout(gtx, len(rows), func(gtx C, i int) D {
		return layout.Inset{Left: 16, Right: 16, Top: unit.Dp(gap(i)), Bottom: 4}.Layout(gtx, rows[i])
	})
}

func gap(i int) int {
	if i == 0 {
		return 12
	}
	return 4
}

// button draws a button; run is called after the frame when it was clicked.
func (u *ui) button(key string, p controls.ButtonProps, run func()) layout.Widget {
	b := get(u.btns, key)
	return func(gtx C) D {
		d := b.Layout(gtx, u.k, p)
		if b.Clicked() && !p.Disabled && !p.Pending && run != nil {
			u.later(run)
		}
		return d
	}
}

func (u *ui) small(key, label string, v controls.Variant, disabled bool, run func()) layout.Widget {
	return u.button(key, controls.ButtonProps{Label: label, Variant: v, Size: controls.SM, Disabled: disabled}, run)
}

// link is clickable text (a row of a list).
func (u *ui) link(key string, w layout.Widget, run func()) layout.Widget {
	c := get(u.clicks, key)
	return func(gtx C) D {
		if c.Clicked(gtx) && run != nil {
			u.later(run)
		}
		return c.Layout(gtx, w)
	}
}

func (u *ui) text(s, colorVar string) layout.Widget {
	return func(gtx C) D { return u.k.Text(gtx, s, controls.TextStyle{Color: u.color(colorVar)}) }
}

func (u *ui) wrap(s, colorVar string) layout.Widget {
	return func(gtx C) D { return u.k.Text(gtx, s, controls.TextStyle{Color: u.color(colorVar), Wrap: true}) }
}

func (u *ui) mono(s string) layout.Widget {
	return func(gtx C) D {
		return u.k.Text(gtx, s, controls.TextStyle{Mono: true, Wrap: true, Color: u.color("--fg-muted")})
	}
}

func (u *ui) heading(s string, size unit.Sp) layout.Widget {
	return func(gtx C) D { return u.k.Text(gtx, s, controls.TextStyle{Size: size, Weight: font.SemiBold}) }
}

func (u *ui) color(v string) color.NRGBA {
	if v == "" {
		v = "--fg"
	}
	return u.s.Color(v)
}

func (u *ui) badge(s string) layout.Widget {
	return func(gtx C) D {
		var b controls.Badge
		return b.Layout(gtx, u.k, controls.BadgeProps{Text: s})
	}
}

// row lays widgets out side by side, the one at grow (-1: none) taking the
// rest of the width.
func row(grow int, ws ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		cs := make([]layout.FlexChild, 0, len(ws)*2)
		for i, w := range ws {
			if w == nil {
				continue
			}
			if len(cs) > 0 {
				cs = append(cs, layout.Rigid(layout.Spacer{Width: 8}.Layout))
			}
			if i == grow {
				cs = append(cs, layout.Flexed(1, w))
			} else {
				cs = append(cs, layout.Rigid(w))
			}
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, cs...)
	}
}

// col stacks widgets.
func col(ws ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		cs := make([]layout.FlexChild, 0, len(ws))
		for _, w := range ws {
			if w == nil {
				continue
			}
			w := w
			cs = append(cs, layout.Rigid(func(gtx C) D {
				return layout.Inset{Bottom: 4}.Layout(gtx, w)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, cs...)
	}
}

// indent shifts w right by dp.
func indent(dp int, w layout.Widget) layout.Widget {
	return func(gtx C) D { return layout.Inset{Left: unit.Dp(dp)}.Layout(gtx, w) }
}

// width gives w at most dp of width.
func width(dp int, w layout.Widget) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(dp)))
		gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, gtx.Constraints.Max.X)
		return w(gtx)
	}
}

// bar is a tinted strip (an alert or a banner).
func (u *ui) bar(tone Tone, w layout.Widget) layout.Widget {
	bg := "--bg-raised"
	switch tone {
	case ToneError:
		bg = "--diff-del-bg"
	case ToneBusy:
		bg = "--accent-dim"
	}
	return func(gtx C) D {
		m := shell.Record(gtx, func(gtx C) D { return layout.UniformInset(8).Layout(gtx, w) })
		shell.FillRRect(gtx, u.s.Color(bg), image.Rectangle{Max: m.Dims.Size}, gtx.Dp(4))
		m.Call.Add(gtx.Ops)
		return m.Dims
	}
}

func (u *ui) input(key string, p controls.InputProps) (*controls.Input, layout.Widget) {
	in := get(u.inputs, key)
	return in, func(gtx C) D { return in.Layout(gtx, u.k, p) }
}

func (u *ui) area(key string, p controls.TextAreaProps) (*controls.TextArea, layout.Widget) {
	ta := get(u.areas, key)
	return ta, func(gtx C) D { return ta.Layout(gtx, u.k, p) }
}

// check draws a checkbox showing on; a toggle calls run after the frame.
func (u *ui) check(key string, on bool, p controls.CheckboxProps, run func()) layout.Widget {
	c := get(u.checks, key)
	return func(gtx C) D {
		c.Checked = on
		d := c.Layout(gtx, u.k, p)
		if c.Changed() && run != nil {
			u.later(run)
		}
		return d
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
