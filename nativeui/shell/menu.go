package shell

import (
	"image"
	"slices"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
)

// Context menus (store/contextMenu.ts, components/ui/ContextMenu.tsx): one
// at a time, at the pointer; it closes when an item is picked, on Escape or
// on a click elsewhere. The "+" menu of the tab strip is one too.

// MenuItem is a row of a menu.
type MenuItem struct {
	// Label is the row's text; with Section it is a group heading.
	Label string
	// Hint is muted text after the label (a path); Keys a shortcut shown
	// at the end ("Mod+Shift+T", formatted for the platform).
	Hint, Keys string
	Section    bool
	Separator  bool
	Disabled   bool
	// Checked draws a check mark before the label (AppMenu's checked). A
	// menu with any Checkable or Checked item keeps the check column on
	// every row, as the web UI does when an item's checked is set at all.
	Checked, Checkable bool
	// Run runs on the UI goroutine once the menu closed.
	Run func()
	// RunMods, when set, runs instead of Run with the modifiers held for the
	// pick (AppMenu's onSelect({altKey, metaKey}): ⌥ sends an agent request
	// right away).
	RunMods func(mods key.Modifiers)
}

func (it MenuItem) checkable() bool { return it.Checked || it.Checkable }

type contextMenu struct {
	open   bool
	items  []MenuItem
	clicks []widget.Clickable
	sel    int
	at     image.Point
	placed bool
	focus  bool
	// checks: some item is checkable, so every row has the check column.
	checks bool
}

// OpenMenu shows a menu at the pointer; an empty one says "Nothing here".
func (s *Shell) OpenMenu(items []MenuItem) {
	m := &s.menu
	m.open, m.items, m.placed, m.focus = true, items, false, true
	m.clicks = make([]widget.Clickable, len(items))
	m.sel = m.next(-1, 1)
	s.Invalidate()
}

// OpenMenuAt shows a menu with its top left corner at pt, in window
// coordinates (a code action menu under the cursor: TabContentOrigin plus
// the editor's PosRect).
func (s *Shell) OpenMenuAt(items []MenuItem, pt image.Point) {
	s.OpenMenu(items)
	s.menu.placed, s.menu.at = true, pt
}

// MenuItems are the open menu's rows (tests).
func (s *Shell) MenuItems() []MenuItem {
	if !s.menu.open {
		return nil
	}
	return s.menu.items
}

// CloseMenu closes the menu, if one is open.
func (s *Shell) CloseMenu() { s.menu.open = false }

// MenuOpen reports whether a menu is open.
func (s *Shell) MenuOpen() bool { return s.menu.open }

func (m *contextMenu) pickable(i int) bool {
	it := m.items[i]
	return !it.Section && !it.Separator && !it.Disabled && (it.Run != nil || it.RunMods != nil)
}

// next is the next pickable row after i in direction d, or i.
func (m *contextMenu) next(i, d int) int {
	for j := i + d; j >= 0 && j < len(m.items); j += d {
		if m.pickable(j) {
			return j
		}
	}
	if i < 0 {
		return -1
	}
	return i
}

func (m *contextMenu) pick(s *Shell, i int, mods key.Modifiers) {
	if i < 0 || i >= len(m.items) || !m.pickable(i) {
		return
	}
	it := m.items[i]
	m.open = false
	if it.RunMods != nil {
		it.RunMods(mods)
		return
	}
	it.Run()
}

func (m *contextMenu) layout(gtx C, s *Shell) {
	if !m.placed {
		m.placed, m.at = true, s.pointer
	}
	if m.focus {
		m.focus = false
		gtx.Execute(key.FocusCmd{Tag: m})
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: m}, // else the focus it asks for is dropped
			key.Filter{Name: key.NameEscape},
			key.Filter{Focus: m, Name: key.NameUpArrow},
			key.Filter{Focus: m, Name: key.NameDownArrow},
			key.Filter{Focus: m, Name: key.NameReturn, Optional: key.ModAlt | key.ModShortcut},
			key.Filter{Focus: m, Name: key.NameEnter, Optional: key.ModAlt | key.ModShortcut},
			key.Filter{Focus: m, Name: key.NameTab, Optional: key.ModShift},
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
			m.open = false
			return
		case key.NameUpArrow:
			m.sel = m.next(m.sel, -1)
		case key.NameDownArrow:
			m.sel = m.next(m.sel, 1)
		case key.NameReturn, key.NameEnter:
			m.pick(s, m.sel, e.Modifiers)
			return
		}
	}
	for i := range m.clicks {
		if c, ok := m.clicks[i].Update(gtx); ok {
			m.pick(s, i, c.Modifiers)
			return
		}
	}
	// A click outside closes it: a transparent layer under the menu.
	full := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	if BlockPointer(gtx, &m.items) {
		full.Pop()
		m.open = false
		return
	}
	full.Pop()

	rec := Record(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return Card(gtx, s.Color("--bg-raised"), s.Color("--border"), func(gtx C) D {
			return layout.UniformInset(dp(4)).Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(200)
				if len(m.items) == 0 {
					return layout.UniformInset(dp(6)).Layout(gtx, func(gtx C) D { return s.Label(gtx, "Nothing here", "--fg-faint") })
				}
				m.checks = slices.ContainsFunc(m.items, MenuItem.checkable)
				var rows []layout.FlexChild
				for i := range m.items {
					rows = append(rows, layout.Rigid(func(gtx C) D { return m.row(gtx, s, i) }))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		})
	})
	at := m.at
	lim := gtx.Constraints.Max
	at.X = min(at.X, lim.X-rec.Dims.Size.X)
	if at.Y+rec.Dims.Size.Y > lim.Y {
		at.Y = max(0, at.Y-rec.Dims.Size.Y)
	}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	area := clip.Rect{Max: rec.Dims.Size}.Push(gtx.Ops)
	BlockPointer(gtx, m) // the menu itself takes its clicks (the rows' come first)
	area.Pop()
	rec.Call.Add(gtx.Ops)
}

func (m *contextMenu) row(gtx C, s *Shell, i int) D {
	it := m.items[i]
	switch {
	case it.Separator:
		h := gtx.Dp(9)
		Fill(gtx, s.Color("--border"), image.Rect(0, h/2, gtx.Constraints.Min.X, h/2+1))
		return D{Size: image.Pt(gtx.Constraints.Min.X, h)}
	case it.Section:
		return layout.Inset{Top: dp(6), Bottom: dp(2), Left: dp(8), Right: dp(8)}.Layout(gtx, func(gtx C) D {
			return s.Caption(gtx, it.Label, "--fg-faint")
		})
	}
	body := func(gtx C) D {
		r := Record(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: dp(4), Bottom: dp(4), Left: dp(8), Right: dp(8)}.Layout(gtx, func(gtx C) D {
				col := "--fg"
				if it.Disabled {
					col = "--fg-faint"
				}
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if !m.checks {
							return D{}
						}
						// .app-menu-check: a 14 px column, a 13 px --accent check.
						d := layout.Inset{Right: dp(8)}.Layout(gtx, func(gtx C) D {
							gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(14), gtx.Dp(14)))
							if !it.Checked {
								return D{Size: gtx.Constraints.Min}
							}
							return layout.Center.Layout(gtx, func(gtx C) D { return s.DrawIcon(gtx, "check", 13, "--accent") })
						})
						d.Baseline = gtx.Dp(2) // sits on the label's baseline like a glyph
						return d
					}),
					layout.Rigid(func(gtx C) D { return s.Label(gtx, it.Label, col) }),
					layout.Rigid(func(gtx C) D {
						if it.Hint == "" {
							return D{}
						}
						return layout.Inset{Left: dp(8)}.Layout(gtx, func(gtx C) D { return s.Caption(gtx, it.Hint, "--fg-faint") })
					}),
					layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
					layout.Rigid(func(gtx C) D {
						if it.Keys == "" {
							return D{}
						}
						return layout.Inset{Left: dp(16)}.Layout(gtx, func(gtx C) D { return s.Caption(gtx, s.FormatKeys(it.Keys), "--fg-muted") })
					}),
				)
			})
		})
		if m.pickable(i) && (i == m.sel || m.clicks[i].Hovered()) {
			FillRRect(gtx, s.Color("--bg-active"), image.Rectangle{Max: r.Dims.Size}, gtx.Dp(4))
		}
		r.Call.Add(gtx.Ops)
		return r.Dims
	}
	if !m.pickable(i) {
		return body(gtx)
	}
	if m.clicks[i].Hovered() {
		m.sel = i
	}
	return m.clicks[i].Layout(gtx, body)
}
