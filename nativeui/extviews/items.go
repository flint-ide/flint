package extviews

import (
	"image"
	"sync"

	"gioui.org/layout"
	"gioui.org/op"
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
// built from the item's actions, inline buttons and a tooltip.
type rowW struct {
	click  widget.Clickable
	toggle widget.Clickable
	inl    [maxInlineActions]widget.Clickable
	menu   menu
	tip    component.TipArea
}

// maxInlineActions are the actions of a row drawn as buttons (protocol.md,
// "actions": the first 2 with inline set); the others stay in the menu.
const maxInlineActions = 2

// inlineActions are the first maxInlineActions actions with inline set.
func inlineActions(list []Action) []Action {
	var out []Action
	for _, a := range list {
		if a.Inline && len(out) < maxInlineActions {
			out = append(out, a)
		}
	}
	return out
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

// iconName is the icon an item shows: its own, else a dot when it has a
// severity (protocol.md, "severity").
func iconName(it Item) string {
	if it.Icon == "" && it.Severity != "" {
		return "dot"
	}
	return it.Icon
}

// layout draws icon, label, description, badge and inline buttons, and
// handles a click, the twisty, the context menu and the tooltip. Like the web
// UI's TreeRow, the tooltip is the item's tooltip (line breaks kept), else its
// label (item.tooltip || item.label).
func (r *rowW) layout(gtx C, l *Look, cb callbacks, s rowSpec) D {
	it := s.item
	for r.toggle.Clicked(gtx) {
		s.onToggle()
	}
	for r.click.Clicked(gtx) {
		s.onActivate()
	}
	inline := inlineActions(it.Actions)
	for i, a := range inline {
		for r.inl[i].Clicked(gtx) {
			cb.action(it.ID, a.ID)
		}
	}
	// The buttons show on hover and keyboard focus; they are laid out first
	// to know how much room they take from the text.
	var btns op.CallOp
	var btnSize image.Point
	if len(inline) > 0 {
		hot := r.click.Hovered() || gtx.Focused(&r.click)
		for i := range inline {
			hot = hot || r.inl[i].Hovered() || gtx.Focused(&r.inl[i])
		}
		if hot {
			bg := gtx
			bg.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X/2, gtx.Dp(32))}
			rec := op.Record(gtx.Ops)
			d := r.inlineButtons(bg, l, inline)
			btns, btnSize = rec.Stop(), d.Size
		}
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
				right := unit.Dp(8 + float32(btnSize.X)/gtx.Metric.PxPerDp)
				return layout.Inset{Left: unit.Dp(4 + 14*s.depth), Right: right, Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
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
							name := iconName(it)
							ic, _, ok := IconFor(name)
							if name == "" || !ok {
								return D{}
							}
							return layout.Inset{Left: 2, Right: 6}.Layout(gtx, func(gtx C) D {
								sz := gtx.Dp(16)
								gtx.Constraints = layout.Exact(image.Pt(sz, sz))
								col := l.C("--fg-muted")
								if it.Severity != "" {
									col = l.Severity(it.Severity)
								}
								return ic.Layout(gtx, col)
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
						layout.Rigid(func(gtx C) D {
							if it.Badge == "" {
								return D{}
							}
							return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return l.pill(gtx, it.Badge, it.Severity) })
						}),
					)
				})
			}),
			layout.Expanded(func(gtx C) D { // click target over the whole row
				defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Min}).Push(gtx.Ops).Pop()
				return r.click.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Min} })
			}),
			layout.Expanded(func(gtx C) D { // inline buttons, above the click target
				if btnSize == (image.Point{}) {
					return D{Size: gtx.Constraints.Min}
				}
				sz := gtx.Constraints.Min
				defer op.Offset(image.Pt(sz.X-btnSize.X-gtx.Dp(6), (sz.Y-btnSize.Y)/2)).Push(gtx.Ops).Pop()
				btns.Add(gtx.Ops)
				return D{Size: sz}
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
			return r.menu.layout(gtx, l, actionEntries(it.Actions), func(i int) { cb.action(it.ID, it.Actions[i].ID) })
		}),
	)
}

// inlineButtons draws a row's inline actions as small buttons.
func (r *rowW) inlineButtons(gtx C, l *Look, list []Action) D {
	kids := make([]layout.FlexChild, 0, len(list))
	for i, a := range list {
		kids = append(kids, layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D {
				return r.inl[i].Layout(gtx, func(gtx C) D {
					col := l.C("--fg")
					if a.Danger {
						col = l.C("--danger")
					}
					return layout.Stack{Alignment: layout.Center}.Layout(gtx,
						layout.Expanded(func(gtx C) D {
							bg := l.C("--bg-raised")
							if r.inl[i].Hovered() {
								bg = l.C("--bg-hover")
							}
							fillRR(gtx, bg, image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(3))
							return D{Size: gtx.Constraints.Min}
						}),
						layout.Stacked(func(gtx C) D {
							return layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
								lb := l.caption(a.Label, "--fg")
								lb.Color = col
								lb.MaxLines = 1
								return lb.Layout(gtx)
							})
						}),
					)
				})
			})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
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

// childState is a tree node's lazily loaded children: loaded, loading, or why
// they couldn't be.
type childState struct {
	items   []Item
	loading bool
	err     string
	// seq numbers the loads; only the newest one's answer is kept.
	seq int
}

// isInline: the item came with its children (never resolved with parent,
// even when there are none: then it is a leaf).
func isInline(it Item) bool { return it.Children != nil }

// isNode: the item can be opened, because it has inline children or
// hasChildren (children asked for with view/resolve {parent}).
func isNode(it Item) bool { return len(it.Children) > 0 || (!isInline(it) && it.HasChildren) }

// isLazy: the item's children come from view/resolve with parent.
func isLazy(it Item) bool { return !isInline(it) && it.HasChildren }

// treeView draws a tree view. Inline children (Item.Children) are drawn
// without asking; the children of a lazy node (hasChildren only) are asked
// for with view/resolve {parent} when it opens, and again when the panel is
// refreshed (ExtensionPanel.tsx). A node is open the first time its id is seen
// when the item says expanded; after the user opens or closes it, their
// choice wins for as long as the panel lives, across refreshes.
type treeView struct {
	cb        callbacks
	root      []Item
	truncated bool

	mu       sync.Mutex
	children map[string]childState
	expanded map[string]bool // open or closed: the user's choice, else the first state
	seen     map[string]bool // ids whose first state was taken
	selected string
	filter   string // the toolbar filter's query (filterQuery)

	rows map[string]*rowW
	list widget.List
}

// newTree makes a tree of a view. prev is the tree being replaced, if any:
// the nodes the user opened or closed keep their state and the children of
// the open lazy ones are asked for again.
func newTree(v View, cb callbacks, prev *treeView) *treeView {
	t := &treeView{cb: cb, root: v.Items, truncated: v.Truncated, children: map[string]childState{}, expanded: map[string]bool{}, seen: map[string]bool{}, rows: map[string]*rowW{}}
	t.list.Axis = layout.Vertical
	if prev != nil {
		prev.mu.Lock()
		for id, open := range prev.expanded {
			t.expanded[id] = open
		}
		for id := range prev.seen {
			t.seen[id] = true
		}
		t.selected, t.filter = prev.selected, prev.filter
		prev.mu.Unlock()
	}
	inline := map[string]bool{}
	t.seed(v.Items, inline)
	if prev != nil {
		for id, open := range t.expanded {
			if open && !inline[id] {
				t.loadChildren(id)
			}
		}
	}
	return t
}

// seed takes the first state of items Flint hasn't seen before: expanded
// nodes start open. inline, when given, collects the ids of nodes whose
// children came inline. Callers hold t.mu (or own t).
func (t *treeView) seed(items []Item, inline map[string]bool) {
	for _, it := range items {
		if !t.seen[it.ID] {
			t.seen[it.ID] = true
			if it.Expanded && isNode(it) {
				t.expanded[it.ID] = true
			}
		}
		if isInline(it) {
			if inline != nil {
				inline[it.ID] = true
			}
			t.seed(it.Children, inline)
		}
	}
}

// setFilter is the toolbar filter's text (filterable).
func (t *treeView) setFilter(typed string) {
	t.mu.Lock()
	t.filter = filterQuery(typed)
	t.mu.Unlock()
}

// loadChildren asks the extension for a lazy node's children without blocking.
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
			t.seed(v.Items, nil)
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
	if open && t.lazy(id) {
		t.loadChildren(id)
	}
}

// lazy says whether id is a node whose children are asked for: not one that
// came with its children. Unknown ids (a node under a lazy one) are lazy.
func (t *treeView) lazy(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if it, ok := t.find(t.root, id); ok {
		return isLazy(it)
	}
	return true
}

// find looks an item up among the root's and the loaded children, inline
// ones included. Callers hold t.mu.
func (t *treeView) find(items []Item, id string) (Item, bool) {
	for _, it := range items {
		if it.ID == id {
			return it, true
		}
		if got, ok := t.find(t.kids(it), id); ok {
			return got, true
		}
	}
	return Item{}, false
}

// kids are an item's children as far as they are known: inline, or loaded.
// Callers hold t.mu.
func (t *treeView) kids(it Item) []Item {
	if isInline(it) {
		return it.Children
	}
	return t.children[it.ID].items
}

// anyMatch says whether an item of the list, or a loaded descendant of one,
// matches the filter. Callers hold t.mu.
func (t *treeView) anyMatch(items []Item) bool {
	for _, it := range items {
		if matchesFilter(t.filter, it.Label) || t.anyMatch(t.kids(it)) {
			return true
		}
	}
	return false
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

// flatten lists the visible rows. With a filter, an item is shown when it or
// a loaded descendant matches, and the ancestors of a match are open.
// Callers hold t.mu.
func (t *treeView) flatten(items []Item, depth int, out []flatRow) []flatRow {
	for _, it := range items {
		node := isNode(it)
		forced := false
		if t.filter != "" {
			below := node && t.anyMatch(t.kids(it))
			if !below && !matchesFilter(t.filter, it.Label) {
				continue
			}
			forced = below
		}
		open := node && (t.expanded[it.ID] || forced)
		out = append(out, flatRow{item: it, depth: depth, node: node, open: open})
		if !open {
			continue
		}
		c := t.children[it.ID]
		switch {
		case isInline(it):
			out = t.flatten(it.Children, depth+1, out)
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
	filtered := t.filter != ""
	t.mu.Unlock()
	if len(rows) == 0 {
		if filtered && len(t.root) > 0 {
			return emptyNote(gtx, l, "Nothing matches.")
		}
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
				if !runCommand(t.cb, f.item.Command) && f.node {
					t.toggle(id)
				}
			},
		})
	})
}

// ---- list ----

// listView draws a list view: the same rows without children (hasChildren,
// children and expanded are ignored in a list).
type listView struct {
	cb        callbacks
	items     []Item
	shown     []int // indexes into items that the toolbar filter keeps
	query     string
	truncated bool
	rows      []rowW
	selected  int
	list      widget.List
}

func newList(v View, cb callbacks) *listView {
	li := &listView{cb: cb, items: v.Items, truncated: v.Truncated, rows: make([]rowW, len(v.Items)), selected: -1}
	li.shown = filterItems(li.items, "")
	li.list.Axis = layout.Vertical
	return li
}

// setFilter is the toolbar filter's text (filterable).
func (li *listView) setFilter(typed string) {
	if q := filterQuery(typed); q != li.query {
		li.query = q
		li.shown = filterItems(li.items, q)
	}
}

// Layout draws the list.
func (li *listView) Layout(gtx C, l *Look) D {
	if len(li.shown) == 0 {
		if li.query != "" && len(li.items) > 0 {
			return emptyNote(gtx, l, "Nothing matches.")
		}
		return emptyNote(gtx, l, "Nothing here.")
	}
	n := len(li.shown)
	if li.truncated {
		n++
	}
	return material.List(l.Mat, &li.list).Layout(gtx, n, func(gtx C, i int) D {
		if i == len(li.shown) {
			return emptyNote(gtx, l, "Only the first 5,000 items are shown.")
		}
		idx := li.shown[i]
		it := li.items[idx]
		it.HasChildren, it.Children, it.Expanded = false, nil, false
		return li.rows[idx].layout(gtx, l, li.cb, rowSpec{
			item: it, selected: li.selected == idx,
			onToggle: func() {},
			onActivate: func() {
				li.selected = idx
				runCommand(li.cb, it.Command)
			},
		})
	})
}

// filterable is a body the toolbar's filter applies to (a tree, a list or a
// table); the Panel hands it the filter's text each frame.
type filterable interface{ setFilter(typed string) }
