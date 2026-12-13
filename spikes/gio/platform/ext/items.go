package ext

import (
	"image"
	"sync"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"gioui.org/x/component"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

// rowW is the state of one tree or list line: a click target, a context menu built from the
// item's actions (x/component ContextArea + Menu) and a tooltip (x/component TipArea).
type rowW struct {
	click  widget.Clickable
	toggle widget.Clickable
	ctx    component.ContextArea
	tip    component.TipArea
	menu   component.MenuState
	acts   []widget.Clickable
}

// layoutRow draws icon, label and description and handles click, double click, context menu and tooltip.
func (r *rowW) layoutRow(gtx C, t *Theme, h Host, it Item, depth int, expandable, expanded, selected bool, onToggle func(), onClick func()) D {
	if len(r.acts) != len(it.Actions) {
		r.acts = make([]widget.Clickable, len(it.Actions))
	}
	for r.toggle.Clicked(gtx) {
		onToggle()
	}
	for {
		c, ok := r.click.Update(gtx)
		if !ok {
			break
		}
		if c.NumClicks == 2 && expandable {
			onToggle()
		}
		onClick()
	}
	for i := range r.acts {
		for r.acts[i].Clicked(gtx) {
			h.Action(it.ID, it.Actions[i].ID)
			r.ctx.Dismiss()
		}
	}
	row := func(gtx C) D {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx C) D {
				sz := gtx.Constraints.Min
				switch {
				case selected:
					fill(gtx, t.C("--bg-active"), image.Rectangle{Max: sz})
				case r.click.Hovered():
					fill(gtx, t.C("--bg-hover"), image.Rectangle{Max: sz})
				}
				return D{Size: sz}
			}),
			layout.Stacked(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(4 + 14*depth), Right: dp(8), Top: dp(3), Bottom: dp(3)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							sz := gtx.Dp(16)
							gtx.Constraints = layout.Exact(image.Pt(sz, sz))
							if !expandable {
								return D{Size: gtx.Constraints.Min}
							}
							return r.toggle.Layout(gtx, func(gtx C) D {
								ic := icons.NavigationChevronRight
								if expanded {
									ic = icons.NavigationExpandMore
								}
								w, _ := widget.NewIcon(ic)
								return w.Layout(gtx, t.C("--fg-muted"))
							})
						}),
						layout.Rigid(func(gtx C) D {
							if it.Icon == "" {
								return D{}
							}
							ic, _ := IconFor(it.Icon)
							return layout.Inset{Left: dp(2), Right: dp(6)}.Layout(gtx, func(gtx C) D {
								sz := gtx.Dp(16)
								gtx.Constraints = layout.Exact(image.Pt(sz, sz))
								return ic.Layout(gtx, t.C("--fg-muted"))
							})
						}),
						layout.Flexed(1, func(gtx C) D {
							l := lbl(t, it.Label, t.C("--fg"))
							l.MaxLines = 1
							l.Truncator = "…"
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							if it.Description == "" {
								return D{}
							}
							return layout.Inset{Left: dp(8)}.Layout(gtx, lbl(t, it.Description, t.C("--fg-muted")).Layout)
						}),
					)
				})
			}),
			layout.Expanded(func(gtx C) D { // click target over the whole row
				defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Min}).Push(gtx.Ops).Pop()
				return r.click.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Min} })
			}),
		)
	}
	withTip := func(gtx C) D {
		if it.Tooltip == "" {
			return row(gtx)
		}
		return r.tip.Layout(gtx, component.DesktopTooltip(t.Theme, it.Tooltip), row)
	}
	if len(it.Actions) == 0 {
		return withTip(gtx)
	}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(withTip),
		layout.Expanded(func(gtx C) D {
			return r.ctx.Layout(gtx, func(gtx C) D {
				r.menu.Options = r.menu.Options[:0]
				for i, a := range it.Actions {
					i, a := i, a
					r.menu.Options = append(r.menu.Options, func(gtx C) D {
						mi := component.MenuItem(t.Theme, &r.acts[i], a.Label)
						mi.Label.Color = t.C("--fg")
						mi.HoverColor = t.C("--bg-hover")
						return mi.Layout(gtx)
					})
				}
				return menuSurface(gtx, t, &r.menu)
			})
		}),
	)
}

func menuSurface(gtx C, t *Theme, m *component.MenuState) D {
	gtx.Constraints.Min = image.Point{} // the ContextArea hands over the whole row: a menu is as wide as its items
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(280))
	ms := component.Menu(t.Theme, m)
	ms.Inset = layout.Inset{Top: dp(4), Bottom: dp(4)}
	ms.SurfaceStyle.ShadowStyle = component.ShadowStyle{}
	ms.SurfaceStyle.Fill = t.C("--bg-raised")
	return ms.Layout(gtx)
}

// ---- tree ----

// Tree draws a tree view model. Children are asked for with view/resolve {parent} when a node opens.
type Tree struct {
	h        Host
	mu       sync.Mutex
	children map[string][]Item
	loading  map[string]bool
	expanded map[string]bool
	rows     map[string]*rowW
	selected string
	list     widget.List
}

func NewTree(v View, h Host) *Tree {
	t := &Tree{h: h, children: map[string][]Item{}, loading: map[string]bool{}, expanded: map[string]bool{}, rows: map[string]*rowW{}}
	t.list.Axis = layout.Vertical
	t.put("", v.Items)
	return t
}

func (t *Tree) put(parent string, items []Item) {
	if len(items) > 5000 {
		items = items[:5000] // Flint shows the first 5,000
	}
	t.mu.Lock()
	t.children[parent] = items
	t.mu.Unlock()
}

type flat struct {
	it       Item
	depth    int
	expanded bool
	loading  bool
}

func (t *Tree) flatten(parent string, depth int, out []flat) []flat {
	for _, it := range t.children[parent] {
		e := t.expanded[it.ID]
		out = append(out, flat{it, depth, e, t.loading[it.ID]})
		if e && it.HasChildren {
			out = t.flatten(it.ID, depth+1, out)
		}
	}
	return out
}

func (t *Tree) toggle(id string) {
	t.mu.Lock()
	t.expanded[id] = !t.expanded[id]
	need := t.expanded[id] && t.children[id] == nil && !t.loading[id]
	if need {
		t.loading[id] = true
	}
	t.mu.Unlock()
	if need {
		go func() { // never block the UI on the extension
			nv := t.h.Resolve(id)
			t.put(id, nv.Items)
			t.mu.Lock()
			delete(t.loading, id)
			t.mu.Unlock()
			t.h.invalidate()
		}()
	}
}

func (t *Tree) Layout(gtx C, th *Theme) D {
	t.mu.Lock()
	rows := t.flatten("", 0, nil)
	t.mu.Unlock()
	return material.List(th.Theme, &t.list).Layout(gtx, len(rows), func(gtx C, i int) D {
		f := rows[i]
		r := t.rows[f.it.ID]
		if r == nil {
			r = &rowW{}
			t.rows[f.it.ID] = r
		}
		id := f.it.ID
		return r.layoutRow(gtx, th, t.h, f.it, f.depth, f.it.HasChildren, f.expanded, t.selected == id,
			func() { t.toggle(id) },
			func() {
				t.selected = id
				if f.it.Command != nil {
					t.h.Command(*f.it.Command)
				} else if f.it.HasChildren {
					t.toggle(id)
				}
			})
	})
}

// ---- list ----

// List draws a list view model.
type List struct {
	h        Host
	items    []Item
	rows     []rowW
	selected int
	list     widget.List
}

func NewList(v View, h Host) *List {
	items := v.Items
	if len(items) > 5000 {
		items = items[:5000]
	}
	l := &List{h: h, items: items, rows: make([]rowW, len(items)), selected: -1}
	l.list.Axis = layout.Vertical
	return l
}

func (l *List) Layout(gtx C, th *Theme) D {
	return material.List(th.Theme, &l.list).Layout(gtx, len(l.items), func(gtx C, i int) D {
		it := l.items[i]
		return l.rows[i].layoutRow(gtx, th, l.h, it, 0, false, false, l.selected == i, func() {}, func() {
			l.selected = i
			if it.Command != nil {
				l.h.Command(*it.Command)
			}
		})
	})
}
