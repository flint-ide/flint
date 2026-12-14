//go:build gio && !headless

package main

import (
	"image"
	"strings"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/theme"
)

// The Gio window's command list (Ctrl+Shift+P, ⌘⇧P on macOS): the native
// menu's items (buildMenu, installed with uiHost.SetMenu) and the window's
// own commands, filtered as the user types. It also lists recent folders for
// File ▸ Open Folder… (menu:open-recent).

// command is one entry of the list.
type command struct {
	// label is what is shown and matched: the menu path, "File › Open Recent › api".
	label string
	run   func()
}

// menuSep separates the levels of a menu path.
const menuSep = " › " // in the Go font, which has no ▸

// menuCommands flattens the menu into commands: every item with an action,
// labelled with its path. Separators, hidden and disabled items are left out.
// Of the standard items (roles, macOS), About runs about and Quit runs quit;
// the others (Services, Hide, the Edit and Window menus) are the system's
// and have no command here.
func menuCommands(items []menuItem, about, quit func()) []command {
	var out []command
	var walk func(items []menuItem, prefix string)
	walk = func(items []menuItem, prefix string) {
		for _, it := range items {
			switch {
			case it.Separator, it.Hidden, it.Disabled:
			case it.Role == roleAbout && about != nil:
				out = append(out, command{label: prefix + "About Flint", run: about})
			case it.Role == roleQuit && quit != nil:
				out = append(out, command{label: prefix + "Quit", run: quit})
			case it.Role != roleNone:
			case it.Items != nil:
				walk(it.Items, prefix+it.Label+menuSep)
			case it.Action != nil:
				out = append(out, command{label: prefix + it.Label, run: it.Action})
			}
		}
	}
	walk(items, "")
	return out
}

// filterCommands keeps the commands whose label holds every word of query,
// ignoring case, in their order.
func filterCommands(cmds []command, query string) []command {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return cmds
	}
	var out []command
next:
	for _, c := range cmds {
		label := strings.ToLower(c.label)
		for _, w := range words {
			if !strings.Contains(label, w) {
				continue next
			}
		}
		out = append(out, c)
	}
	return out
}

// palette is the command list's state; used on the window's goroutine.
type palette struct {
	open   bool
	title  string
	all    []command
	shown  []command
	sel    int
	query  widget.Editor
	list   widget.List
	clicks []widget.Clickable
	// focus: the query field asks for the keyboard focus on the next frame.
	focus     bool
	lastQuery string
}

// show opens the list with cmds.
func (p *palette) show(title string, cmds []command) {
	p.open, p.title, p.all = true, title, cmds
	p.query.SingleLine, p.query.Submit = true, true
	p.query.SetText("")
	p.lastQuery = ""
	p.shown, p.sel, p.focus = cmds, 0, true
}

// close hides the list.
func (p *palette) close() { p.open, p.all, p.shown = false, nil, nil }

// setQuery filters the list again when the query changed.
func (p *palette) setQuery(q string) {
	if q == p.lastQuery {
		return
	}
	p.lastQuery = q
	p.shown = filterCommands(p.all, q)
	p.sel = 0
}

// move moves the selection by d, staying in the list.
func (p *palette) move(d int) {
	if len(p.shown) == 0 {
		p.sel = 0
		return
	}
	p.sel = min(max(p.sel+d, 0), len(p.shown)-1)
}

// choose closes the list and returns the selected command, false for none.
func (p *palette) choose() (command, bool) {
	if p.sel < 0 || p.sel >= len(p.shown) {
		return command{}, false
	}
	c := p.shown[p.sel]
	p.close()
	return c, true
}

// layout draws the list at the top of the window and handles its input; it
// returns the command chosen, if any. Like a dialog it covers the window.
func (p *palette) layout(gtx layout.Context, th *theme.Theme, mat *material.Theme) (command, bool) {
	if p.focus {
		p.focus = false
		gtx.Execute(key.FocusCmd{Tag: &p.query})
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &p.query, Name: key.NameEscape},
			key.Filter{Focus: &p.query, Name: key.NameUpArrow},
			key.Filter{Focus: &p.query, Name: key.NameDownArrow},
			// Tab would move the focus to the window behind the list.
			key.Filter{Focus: &p.query, Name: key.NameTab, Optional: key.ModShift},
		)
		if !ok {
			break
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			p.close()
			return command{}, false
		case key.NameUpArrow:
			p.move(-1)
		case key.NameDownArrow:
			p.move(1)
		}
	}
	for {
		ev, ok := p.query.Update(gtx)
		if !ok {
			break
		}
		if _, submit := ev.(widget.SubmitEvent); submit {
			return p.choose()
		}
	}
	p.setQuery(p.query.Text())
	if len(p.clicks) < len(p.shown) {
		p.clicks = make([]widget.Clickable, len(p.shown))
	}
	for i := range p.shown {
		if p.clicks[i].Clicked(gtx) {
			p.sel = i
			return p.choose()
		}
	}

	// The scrim takes the pointer events of the window behind.
	size := gtx.Constraints.Max
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	blockPointer(gtx, p)
	paint.ColorOp{Color: scrimColor}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	area.Pop()

	layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(640)))
		gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(unit.Dp(420)))
		return layout.Inset{Top: unit.Dp(48)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return card(gtx, th.Color("--bg-raised"), th.Color("--border"), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Caption(mat, p.title)
							l.Color = th.Color("--fg-muted")
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.UniformInset(unit.Dp(4)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								e := material.Editor(mat, &p.query, "Type to filter")
								e.Color = th.Color("--fg")
								e.HintColor = th.Color("--fg-faint")
								return e.Layout(gtx)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if len(p.shown) == 0 {
								l := material.Body2(mat, "No matching command")
								l.Color = th.Color("--fg-faint")
								return layout.UniformInset(unit.Dp(4)).Layout(gtx, l.Layout)
							}
							p.list.Axis = layout.Vertical
							return material.List(mat, &p.list).Layout(gtx, len(p.shown), func(gtx layout.Context, i int) layout.Dimensions {
								return p.row(gtx, th, mat, i)
							})
						}),
					)
				})
			})
		})
	})
	return command{}, false
}

func (p *palette) row(gtx layout.Context, th *theme.Theme, mat *material.Theme, i int) layout.Dimensions {
	return p.clicks[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		m := recordWidget(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(mat, p.shown[i].label)
				l.Color = th.Color("--fg")
				l.MaxLines = 1
				return l.Layout(gtx)
			})
		})
		if i == p.sel || p.clicks[i].Hovered() {
			c := th.Color("--bg-hover")
			if i == p.sel {
				c = th.Color("--bg-active")
			}
			paint.FillShape(gtx.Ops, c, clip.Rect(image.Rectangle{Max: m.dims.Size}).Op())
		}
		m.call.Add(gtx.Ops)
		return m.dims
	})
}
