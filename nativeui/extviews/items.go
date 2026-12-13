package extviews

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

// callbacks are what a body widget calls back into; the Panel binds them to
// the Host. They return at once: the work runs on goroutines and asks for
// another frame with invalidate when it is done.
type callbacks struct {
	// action sends view/action for an item or row ("" for a message's button).
	action func(item, action string)
	// command runs one of the extension's commands (command/execute).
	command func(c CommandRef)
	// resolve is view/resolve with a parent, for a tree node; it blocks.
	resolve func(parent string) (View, error)
	// submit is form/submit; it blocks.
	submit func(values map[string]any) (FormResult, error)
	// accepted: the extension accepted a form's values; the view is loaded again.
	accepted func()
	// invalidate asks the window for another frame (Gio draws on demand, and
	// state changed off the UI goroutine is not seen until a frame runs).
	invalidate func()
}

func (cb callbacks) redraw() {
	if cb.invalidate != nil {
		cb.invalidate()
	}
}

// body is the drawn content of a panel or tab.
type body interface {
	Layout(gtx C, l *Look) D
}

// rowW is the state of one tree or list line: a click target, a context menu
// built from the item's actions and a tooltip.
type rowW struct {
	click  widget.Clickable
	toggle widget.Clickable
	menu   menu
	tip    component.TipArea
}

// rowSpec says what one line shows.
type rowSpec struct {
	item       Item
	depth      int
	twisty     bool // a tree node that can open
	open       bool
	selected   bool
	onToggle   func()
	onActivate func()
}

// layout draws icon, label and description, and handles a click, the twisty,
// the context menu and the tooltip. Like the web UI's TreeRow, the tooltip is
// the item's tooltip, else its label (item.tooltip || item.label).
func (r *rowW) layout(gtx C, l *Look, cb callbacks, s rowSpec) D {
	it := s.item
	for r.toggle.Clicked(gtx) {
		s.onToggle()
	}
	for r.click.Clicked(gtx) {
		s.onActivate()
	}
	row := func(gtx C) D {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx C) D {
				sz := gtx.Constraints.Min
				switch {
				case s.selected:
					fill(gtx, l.C("--bg-active"), image.Rectangle{Max: sz})
				case r.click.Hovered():
					fill(gtx, l.C("--bg-hover"), image.Rectangle{Max: sz})
				}
				return D{Size: sz}
			}),
			layout.Stacked(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(4 + 14*s.depth), Right: 8, Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							sz := gtx.Dp(16)
							gtx.Constraints = layout.Exact(image.Pt(sz, sz))
							if !s.twisty {
								return D{Size: gtx.Constraints.Min}
							}
							return r.toggle.Layout(gtx, func(gtx C) D {
								data := icons.NavigationChevronRight
								if s.open {
									data = icons.NavigationExpandMore
								}
								w, _ := widget.NewIcon(data)
								return w.Layout(gtx, l.C("--fg-muted"))
							})
						}),
						layout.Rigid(func(gtx C) D {
							ic, _, ok := IconFor(it.Icon)
							if it.Icon == "" || !ok {
								return D{}
							}
							return layout.Inset{Left: 2, Right: 6}.Layout(gtx, func(gtx C) D {
								sz := gtx.Dp(16)
								gtx.Constraints = layout.Exact(image.Pt(sz, sz))
								return ic.Layout(gtx, l.C("--fg-muted"))
							})
						}),
						layout.Flexed(1, func(gtx C) D {
							lb := l.label(it.Label, "--fg")
							lb.MaxLines = 1
							lb.Truncator = "…"
							return lb.Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							if it.Description == "" {
								return D{}
							}
							return layout.Inset{Left: 8}.Layout(gtx, l.label(it.Description, "--fg-muted").Layout)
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
	tip := it.Tooltip
	if tip == "" {
		tip = it.Label
	}
	withTip := func(gtx C) D {
		if tip == "" {
			return row(gtx)
		}
		return r.tip.Layout(gtx, component.DesktopTooltip(l.Mat, tip), row)
	}
	if len(it.Actions) == 0 {
		return withTip(gtx)
	}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(withTip),
		layout.Expanded(func(gtx C) D {
			return r.menu.layout(gtx, l, actionLabels(it.Actions), func(i int) { cb.action(it.ID, it.Actions[i].ID) })
		}),
	)
}

// run runs an item's command (a row's, on click).
func runCommand(cb callbacks, c *CommandRef) bool {
	if c == nil {
		return false
	}
	cb.command(*c)
	return true
}

// emptyNote is a muted line for an empty view.
func emptyNote(gtx C, l *Look, s string) D {
	return layout.UniformInset(12).Layout(gtx, l.label(s, "--fg-muted").Layout)
}

// ---- tree ----

// childState is a tree node's children: loaded, loading, or why they
// couldn't be.
type childState struct {
	items   []Item
	loading bool
	err     string
	// seq numbers the loads; only the newest one's answer is kept.
	seq int
}

// treeView draws a tree view. A node's children are asked for with view/resolve
// {parent} when it opens, and again when the panel is refreshed
// (ExtensionPanel.tsx).
type treeView struct {
	cb        callbacks
	root      []Item
	truncated bool

	mu       sync.Mutex
	children map[string]childState
	expanded map[string]bool
	selected string

	rows map[string]*rowW
	list widget.List
}

// newTree makes a tree of a view. prev is the tree being replaced, if any:
// the nodes the user expanded stay expanded and their children are asked for
// again.
func newTree(v View, cb callbacks, prev *treeView) *treeView {
	t := &treeView{cb: cb, root: v.Items, truncated: v.Truncated, children: map[string]childState{}, expanded: map[string]bool{}, rows: map[string]*rowW{}}
	t.list.Axis = layout.Vertical
	if prev != nil {
		prev.mu.Lock()
		for id := range prev.expanded {
			t.expanded[id] = true
		}
		t.selected = prev.selected
		prev.mu.Unlock()
		for id := range t.expanded {
			t.loadChildren(id)
		}
	}
	return t
}

// loadChildren asks the extension for a node's children without blocking.
func (t *treeView) loadChildren(id string) {
	t.mu.Lock()
	c := t.children[id]
	c.loading, c.err = true, ""
	c.seq++
	seq := c.seq
	t.children[id] = c // earlier items stay shown while they load again
	t.mu.Unlock()
	go func() {
		v, err := t.cb.resolve(id)
		t.mu.Lock()
		if t.children[id].seq != seq { // a newer load replaced this one
			t.mu.Unlock()
			return
		}
		if err != nil {
			t.children[id] = childState{err: err.Error(), seq: seq}
		} else {
			t.children[id] = childState{items: v.Items, seq: seq}
		}
		t.mu.Unlock()
		t.cb.redraw()
	}()
}

func (t *treeView) toggle(id string) {
	t.mu.Lock()
	t.expanded[id] = !t.expanded[id]
	open := t.expanded[id]
	t.mu.Unlock()
	if open {
		t.loadChildren(id)
	}
}

type flatRow struct {
	item  Item
	depth int
	// note, when set, is a "Loading…" or error line instead of an item.
	note    string
	isError bool
	node    bool // a tree node that can open
	open    bool
}

// flatten lists the visible rows. Callers hold t.mu.
func (t *treeView) flatten(items []Item, depth int, out []flatRow) []flatRow {
	for _, it := range items {
		open := t.expanded[it.ID] && it.HasChildren
		out = append(out, flatRow{item: it, depth: depth, node: it.HasChildren, open: open})
		if !open {
			continue
		}
		c := t.children[it.ID]
		switch {
		case c.err != "":
			out = append(out, flatRow{depth: depth + 1, note: c.err, isError: true})
		case c.loading && c.items == nil:
			out = append(out, flatRow{depth: depth + 1, note: "Loading…"})
		default:
			out = t.flatten(c.items, depth+1, out)
		}
	}
	return out
}

// visibleRows is the flattened tree, for tests.
func (t *treeView) visibleRows() []flatRow {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.flatten(t.root, 0, nil)
}

// Layout draws the tree.
func (t *treeView) Layout(gtx C, l *Look) D {
	t.mu.Lock()
	rows := t.flatten(t.root, 0, nil)
	t.mu.Unlock()
	if len(rows) == 0 {
		return emptyNote(gtx, l, "Nothing here.")
	}
	n := len(rows)
	if t.truncated {
		n++
	}
	return material.List(l.Mat, &t.list).Layout(gtx, n, func(gtx C, i int) D {
		if i == len(rows) {
			return emptyNote(gtx, l, "Only the first 5,000 items are shown.")
		}
		f := rows[i]
		if f.note != "" {
			col := "--fg-muted"
			if f.isError {
				col = "--danger"
			}
			return layout.Inset{Left: unit.Dp(4 + 14*f.depth + 16), Top: 3, Bottom: 3}.Layout(gtx, l.label(f.note, col).Layout)
		}
		id := f.item.ID
		r := t.rows[id]
		if r == nil {
			r = &rowW{}
			t.rows[id] = r
		}
		t.mu.Lock()
		selected := t.selected == id
		t.mu.Unlock()
		return r.layout(gtx, l, t.cb, rowSpec{
			item: f.item, depth: f.depth, twisty: f.node, open: f.open, selected: selected,
			onToggle: func() { t.toggle(id) },
			onActivate: func() {
				t.mu.Lock()
				t.selected = id
				t.mu.Unlock()
				// A command runs on click; without one a node opens (activate in ExtensionPanel.tsx).
				if !runCommand(t.cb, f.item.Command) && f.item.HasChildren {
					t.toggle(id)
				}
			},
		})
	})
}

// ---- list ----

// listView draws a list view: the same rows without children.
type listView struct {
	cb        callbacks
	items     []Item
	truncated bool
	rows      []rowW
	selected  int
	list      widget.List
}

func newList(v View, cb callbacks) *listView {
	li := &listView{cb: cb, items: v.Items, truncated: v.Truncated, rows: make([]rowW, len(v.Items)), selected: -1}
	li.list.Axis = layout.Vertical
	return li
}

// Layout draws the list.
func (li *listView) Layout(gtx C, l *Look) D {
	if len(li.items) == 0 {
		return emptyNote(gtx, l, "Nothing here.")
	}
	n := len(li.items)
	if li.truncated {
		n++
	}
	return material.List(l.Mat, &li.list).Layout(gtx, n, func(gtx C, i int) D {
		if i == len(li.items) {
			return emptyNote(gtx, l, "Only the first 5,000 items are shown.")
		}
		it := li.items[i]
		return li.rows[i].layout(gtx, l, li.cb, rowSpec{
			item: it, selected: li.selected == i,
			onToggle: func() {},
			onActivate: func() {
				li.selected = i
				runCommand(li.cb, it.Command)
			},
		})
	})
}
