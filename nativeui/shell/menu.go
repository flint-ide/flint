package shell

import (
	"image"
	"image/color"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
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
	// Keywords are extra words a dropdown's filter matches.
	Keywords string
}

// MenuOptions open a menu as the web UI's Dropdown (Dropdown.tsx's Menu):
// under its trigger, at least MinWidth wide, a check column on every row,
// hints at the row's end and, with Filter, a filter box on top.
type MenuOptions struct {
	// Anchor is the trigger in window coordinates (BarAnchor): the menu
	// opens 4 dp under it, left-aligned, as wide as it at least, and
	// above it when there is more room there.
	Anchor image.Rectangle
	// MinWidth defaults to 200 dp (Dropdown's minWidth).
	MinWidth unit.Dp
	// Filter adds the filter box (searchable); a menu of 9 items or more
	// gets one anyway (AUTO_SEARCH_AT). Placeholder defaults to "Filter…".
	Filter      bool
	Placeholder string
}

// dropdownAutoFilter is Dropdown.tsx's AUTO_SEARCH_AT.
const dropdownAutoFilter = 9

// OpenDropdown shows items as a dropdown under o.Anchor.
func (s *Shell) OpenDropdown(items []MenuItem, o MenuOptions) {
	s.OpenMenu(items)
	m := &s.menu
	m.drop, m.all, m.last = &o, items, ""
	m.placed = true
	n := 0
	for i := range items {
		if m.pickable(i) {
			n++
		}
	}
	m.filter = o.Filter || n >= dropdownAutoFilter
	m.query = widget.Editor{SingleLine: true, Submit: true}
	m.list = widget.List{List: layout.List{Axis: layout.Vertical}}
	m.selectChecked()
}

// filterMenu is Dropdown.tsx's filterItems: the items whose label, hint or
// keywords hold q (case ignored), each under its section; no separators.
func filterMenu(items []MenuItem, q string) []MenuItem {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return items
	}
	var out []MenuItem
	var section *MenuItem
	for _, it := range items {
		switch {
		case it.Separator:
			continue
		case it.Section:
			section = &it
			continue
		}
		if !strings.Contains(strings.ToLower(it.Label+" "+it.Hint+" "+it.Keywords), q) {
			continue
		}
		if section != nil {
			out = append(out, *section)
			section = nil
		}
		out = append(out, it)
	}
	return out
}

// selectChecked starts on the checked item, else the first one.
func (m *contextMenu) selectChecked() {
	m.sel = slices.IndexFunc(m.items, func(it MenuItem) bool { return it.Checked })
	if m.sel < 0 || !m.pickable(m.sel) {
		m.sel = m.next(-1, 1)
	}
	m.reveal = true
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

	// A dropdown (OpenDropdown): its options, all its items (items are
	// those the filter keeps), the filter box and the scrolling list.
	drop   *MenuOptions
	all    []MenuItem
	filter bool
	query  widget.Editor
	last   string
	list   widget.List
	reveal bool
}

// OpenMenu shows a menu at the pointer; an empty one says "Nothing here".
func (s *Shell) OpenMenu(items []MenuItem) {
	m := &s.menu
	m.open, m.items, m.placed, m.focus = true, items, false, true
	m.drop, m.all, m.filter = nil, nil, false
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
	var focus event.Tag = m
	if m.filter {
		focus = &m.query
	}
	if m.focus {
		m.focus = false
		gtx.Execute(key.FocusCmd{Tag: focus})
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: m}, // else the focus it asks for is dropped
			key.Filter{Name: key.NameEscape},
			key.Filter{Focus: focus, Name: key.NameUpArrow},
			key.Filter{Focus: focus, Name: key.NameDownArrow},
			key.Filter{Focus: focus, Name: key.NameReturn, Optional: key.ModAlt | key.ModShortcut},
			key.Filter{Focus: focus, Name: key.NameEnter, Optional: key.ModAlt | key.ModShortcut},
			key.Filter{Focus: focus, Name: key.NameTab, Optional: key.ModShift},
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
			m.reveal = true
		case key.NameDownArrow:
			m.sel = m.next(m.sel, 1)
			m.reveal = true
		case key.NameReturn, key.NameEnter:
			m.pick(s, m.sel, e.Modifiers)
			return
		}
	}
	if m.filter {
		for {
			ev, ok := m.query.Update(gtx)
			if !ok {
				break
			}
			if _, submit := ev.(widget.SubmitEvent); submit {
				m.pick(s, m.sel, 0)
				return
			}
		}
		if q := m.query.Text(); q != m.last {
			m.last = q
			m.items = filterMenu(m.all, q)
			m.clicks = make([]widget.Clickable, len(m.items))
			m.selectChecked()
		}
	}
	for i := range m.clicks {
		if c, ok := m.clicks[i].Update(gtx); ok {
			m.pick(s, i, c.Modifiers)
			return
		}
	}
	if m.drop != nil {
		m.layoutDropdown(gtx, s)
		return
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

// layoutDropdown draws a dropdown (Dropdown.tsx's Menu, style.css .dd-*):
// a 12 dp rounded popover with a hairline ring, the filter box, then the
// rows in a list at most 420 dp high.
func (m *contextMenu) layoutDropdown(gtx C, s *Shell) {
	o := m.drop
	win := gtx.Constraints.Max
	// A click outside closes it: a transparent layer under the menu.
	full := clip.Rect{Max: win}.Push(gtx.Ops)
	if BlockPointer(gtx, &m.items) {
		full.Pop()
		m.open = false
		return
	}
	full.Pop()
	minW := o.MinWidth
	if minW == 0 {
		minW = 200
	}
	a := o.Anchor
	width := min(max(gtx.Dp(minW), a.Dx()), gtx.Dp(560), win.X-gtx.Dp(16))
	below := win.Y - a.Max.Y - gtx.Dp(8)
	above := a.Min.Y - gtx.Dp(8)
	up := below < gtx.Dp(220) && above > below
	maxH := min(below, gtx.Dp(420))
	if up {
		maxH = min(above, gtx.Dp(420))
	}
	m.checks = true
	rec := Record(gtx, func(gtx C) D {
		gtx.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, max(maxH, 0))}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if !m.filter {
					return D{}
				}
				return layout.Inset{Top: dp(6), Left: dp(6), Right: dp(6), Bottom: dp(2)}.Layout(gtx, func(gtx C) D {
					return m.filterBox(gtx, s)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.UniformInset(dp(4)).Layout(gtx, func(gtx C) D {
					if len(m.items) == 0 {
						return layout.Inset{Top: dp(8), Bottom: dp(8), Left: dp(10), Right: dp(10)}.Layout(gtx, func(gtx C) D {
							return s.Caption(gtx, "Nothing here", "--fg-faint")
						})
					}
					if m.reveal {
						m.reveal = false
						if m.sel >= 0 {
							first, last := m.list.Position.First, m.list.Position.First+m.list.Position.Count-1
							if m.list.Position.Count == 0 || m.sel <= first {
								m.list.Position.First, m.list.Position.Offset = max(m.sel-1, 0), 0
							} else if m.sel >= last {
								m.list.ScrollTo(max(m.sel-m.list.Position.Count+2, 0))
							}
						}
					}
					return material.List(s.Mat, &m.list).Layout(gtx, len(m.items), func(gtx C, i int) D {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return m.dropRow(gtx, s, i)
					})
				})
			}),
		)
	})
	size := rec.Dims.Size
	at := image.Pt(min(a.Min.X, win.X-size.X-gtx.Dp(8)), a.Max.Y+gtx.Dp(4))
	if up {
		at.Y = max(gtx.Dp(8), a.Min.Y-gtx.Dp(4)-size.Y)
	}
	at.X = max(at.X, gtx.Dp(8))
	defer op.Offset(at).Push(gtx.Ops).Pop()
	r := gtx.Dp(12)
	box := image.Rectangle{Max: size}
	// The kit's popup edge: a soft shadow and a hairline ring of --fg at 10 %.
	shadow := color.NRGBA{A: 0x40}
	paint.FillShape(gtx.Ops, shadow, clip.UniformRRect(box.Add(image.Pt(0, gtx.Dp(4))).Inset(-gtx.Dp(2)), r+gtx.Dp(2)).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, s.Color("--bg-raised"), clip.UniformRRect(box, r).Op(gtx.Ops))
	ring := s.Color("--fg")
	ring.A = 26
	paint.FillShape(gtx.Ops, ring, clip.Stroke{Path: clip.UniformRRect(box, r).Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
	area := clip.UniformRRect(box, r).Push(gtx.Ops)
	BlockPointer(gtx, m)
	rec.Call.Add(gtx.Ops)
	area.Pop()
}

// filterBox is the kit's small Input: 28 dp, a 1 dp border, 6 dp corners.
func (m *contextMenu) filterBox(gtx C, s *Shell) D {
	ph := m.drop.Placeholder
	if ph == "" {
		ph = "Filter…"
	}
	h := gtx.Dp(28)
	w := gtx.Constraints.Max.X
	box := image.Rect(0, 0, w, h)
	paint.FillShape(gtx.Ops, s.Color("--bg"), clip.UniformRRect(box, gtx.Dp(6)).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, s.Color("--border"), clip.Stroke{Path: clip.UniformRRect(box, gtx.Dp(6)).Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
	rec := Record(gtx, func(gtx C) D {
		gtx.Constraints = layout.Constraints{Min: image.Pt(w-gtx.Dp(16), 0), Max: image.Pt(w-gtx.Dp(16), h)}
		e := material.Editor(s.Mat, &m.query, ph)
		e.Color = s.Color("--fg")
		e.HintColor = s.Color("--fg-faint")
		return e.Layout(gtx)
	})
	o := op.Offset(image.Pt(gtx.Dp(8), (h-rec.Dims.Size.Y)/2)).Push(gtx.Ops)
	rec.Call.Add(gtx.Ops)
	o.Pop()
	return D{Size: image.Pt(w, h)}
}

// dropRow is a dropdown row (.dd-item, .dd-section, .dd-separator).
func (m *contextMenu) dropRow(gtx C, s *Shell, i int) D {
	it := m.items[i]
	w := gtx.Constraints.Min.X
	switch {
	case it.Separator:
		h := gtx.Dp(9)
		Fill(gtx, s.Color("--border"), image.Rect(gtx.Dp(6), h/2, w-gtx.Dp(6), h/2+1))
		return D{Size: image.Pt(w, h)}
	case it.Section:
		return layout.Inset{Top: dp(8), Bottom: dp(3), Left: dp(10), Right: dp(10)}.Layout(gtx, func(gtx C) D {
			l := material.Body2(s.Mat, strings.ToUpper(it.Label))
			l.TextSize = s.Mat.TextSize * 10 / 13
			l.Color = s.Color("--fg-faint")
			l.MaxLines = 1
			return l.Layout(gtx)
		})
	}
	small := func(gtx C, text, col string, size float32) D {
		l := material.Body2(s.Mat, text)
		l.TextSize = s.Mat.TextSize * unit.Sp(size/13)
		l.Color = s.Color(col)
		l.MaxLines = 1
		return l.Layout(gtx)
	}
	body := func(gtx C) D {
		r := Record(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = w
			return layout.Inset{Top: dp(4), Bottom: dp(4), Left: dp(4), Right: dp(8)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = gtx.Dp(20)
				col := "--fg"
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						// .dd-check: a 12 dp column, the --accent check.
						return layout.Inset{Right: dp(8)}.Layout(gtx, func(gtx C) D {
							gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(12), gtx.Dp(12)))
							if !it.Checked {
								return D{Size: gtx.Constraints.Min}
							}
							return s.DrawIcon(gtx, "check", 12, "--accent")
						})
					}),
					layout.Rigid(func(gtx C) D {
						l := material.Body2(s.Mat, it.Label)
						l.Color = s.Color(col)
						l.MaxLines = 1
						l.Font.Weight = font.Medium
						return l.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx C) D {
						if it.Hint == "" {
							return D{Size: image.Pt(gtx.Constraints.Min.X, 0)}
						}
						// .dd-hint: at the end, 11 px --fg-faint, at most 260 px.
						return layout.E.Layout(gtx, func(gtx C) D {
							gtx.Constraints.Min.X = 0
							gtx.Constraints.Max.X = min(max(gtx.Constraints.Max.X-gtx.Dp(16), 0), gtx.Dp(260))
							return layout.Inset{Left: dp(16)}.Layout(gtx, func(gtx C) D { return small(gtx, it.Hint, "--fg-faint", 11) })
						})
					}),
					layout.Rigid(func(gtx C) D {
						if it.Keys == "" {
							return D{}
						}
						return layout.Inset{Left: dp(8)}.Layout(gtx, func(gtx C) D { return small(gtx, s.FormatKeys(it.Keys), "--fg-muted", 10) })
					}),
				)
			})
		})
		if m.pickable(i) && i == m.sel {
			FillRRect(gtx, s.Color("--bg"), image.Rectangle{Max: r.Dims.Size}, gtx.Dp(8))
		}
		if it.Disabled {
			defer paint.PushOpacity(gtx.Ops, 0.45).Pop()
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
