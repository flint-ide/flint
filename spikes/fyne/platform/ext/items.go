package ext

import (
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// IconFor maps Flint's panel icon names (protocol.md, contributes.panels) to Fyne theme icons.
// Fyne's set has no branch, fork, helm, ship, sum or updown; those need embedded SVGs.
func IconFor(name string) (fyne.Resource, bool) {
	switch name {
	case "files":
		return theme.DocumentIcon(), true
	case "search":
		return theme.SearchIcon(), true
	case "database":
		return theme.StorageIcon(), true
	case "pencil":
		return theme.DocumentCreateIcon(), true
	case "checkbox":
		return theme.CheckButtonCheckedIcon(), true
	case "cloud":
		return theme.ComputerIcon(), true // no cloud icon in theme
	case "terminal":
		return theme.ComputerIcon(), true
	case "puzzle":
		return theme.QuestionIcon(), true
	}
	return theme.QuestionIcon(), false
}

// row is one tree or list line: icon, label, description; right click opens the item's
// actions; hovering for 500 ms shows the tooltip (Fyne has none, so it is drawn by hand).
type row struct {
	widget.BaseWidget
	host  Host
	item  Item
	icon  *widget.Icon
	label *widget.Label
	desc  *widget.Label
	timer *time.Timer
	tip   *widget.PopUp
	mu    sync.Mutex
	pos   fyne.Position
}

func newRow(h Host) *row {
	r := &row{host: h, icon: widget.NewIcon(theme.QuestionIcon()), label: widget.NewLabel(""), desc: widget.NewLabel("")}
	r.label.Truncation = fyne.TextTruncateEllipsis
	r.desc.Importance = widget.LowImportance
	r.desc.TextStyle.Italic = false
	r.ExtendBaseWidget(r)
	return r
}

func (r *row) set(it Item) {
	r.item = it
	r.label.SetText(it.Label)
	r.desc.SetText(it.Description)
	if it.Icon != "" {
		res, _ := IconFor(it.Icon)
		r.icon.SetResource(res)
		r.icon.Show()
	} else {
		r.icon.Hide()
	}
}

// CreateRenderer implements fyne.Widget.
func (r *row) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, r.icon, r.desc, r.label))
}

// TappedSecondary opens the item's context menu.
func (r *row) TappedSecondary(e *fyne.PointEvent) {
	if len(r.item.Actions) == 0 {
		return
	}
	var items []*fyne.MenuItem
	for _, a := range r.item.Actions {
		a := a
		items = append(items, fyne.NewMenuItem(a.Label, func() { r.host.Action(r.item.ID, a.ID) }))
	}
	c := fyne.CurrentApp().Driver().CanvasForObject(r)
	widget.ShowPopUpMenuAtPosition(fyne.NewMenu("", items...), c, e.AbsolutePosition)
}

// MouseIn, MouseMoved and MouseOut make the hand-drawn tooltip.
func (r *row) MouseIn(e *desktop.MouseEvent) { r.MouseMoved(e) }

// MouseMoved restarts the tooltip timer.
func (r *row) MouseMoved(e *desktop.MouseEvent) {
	if r.item.Tooltip == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pos = e.AbsolutePosition
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(500*time.Millisecond, func() {
		fyne.Do(func() {
			c := fyne.CurrentApp().Driver().CanvasForObject(r)
			if c == nil {
				return
			}
			r.hideTip()
			l := widget.NewLabel(r.item.Tooltip)
			r.tip = widget.NewPopUp(l, c)
			r.tip.ShowAtPosition(r.pos.Add(fyne.NewPos(8, 18)))
		})
	})
}

// MouseOut hides the tooltip.
func (r *row) MouseOut() {
	r.mu.Lock()
	if r.timer != nil {
		r.timer.Stop()
	}
	r.mu.Unlock()
	fyne.Do(r.hideTip)
}

func (r *row) hideTip() {
	if r.tip != nil {
		r.tip.Hide()
		r.tip = nil
	}
}

// store caches children by parent id for lazy tree loading.
type store struct {
	mu       sync.Mutex
	children map[string][]Item
	byID     map[string]Item
	loading  map[string]bool
}

func (s *store) put(parent string, items []Item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(items) > 5000 {
		items = items[:5000] // Flint shows the first 5,000
	}
	s.children[parent] = items
	for _, it := range items {
		s.byID[it.ID] = it
	}
}

func (s *store) get(parent string) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.children[parent]
}

// NewTree draws a tree view model. Children are asked for with view/resolve {parent} when a node opens.
func NewTree(v View, h Host) fyne.CanvasObject {
	s := &store{children: map[string][]Item{}, byID: map[string]Item{}, loading: map[string]bool{}}
	s.put("", v.Items)
	var t *widget.Tree
	t = widget.NewTree(
		func(uid string) []string {
			var ids []string
			for _, it := range s.get(uid) {
				ids = append(ids, it.ID)
			}
			return ids
		},
		func(uid string) bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			if uid == "" {
				return true // Fyne walks from Root and draws nothing unless the root is a branch
			}
			return s.byID[uid].HasChildren
		},
		func(bool) fyne.CanvasObject { return newRow(h) },
		func(uid string, _ bool, o fyne.CanvasObject) {
			s.mu.Lock()
			it := s.byID[uid]
			s.mu.Unlock()
			o.(*row).set(it)
		})
	t.OnBranchOpened = func(uid string) {
		s.mu.Lock()
		if s.children[uid] != nil || s.loading[uid] {
			s.mu.Unlock()
			return
		}
		s.loading[uid] = true
		s.mu.Unlock()
		go func() { // never block the UI on the extension
			nv := h.Resolve(uid)
			s.put(uid, nv.Items)
			fyne.Do(func() { t.Refresh() })
		}()
	}
	t.OnSelected = func(uid string) {
		s.mu.Lock()
		it := s.byID[uid]
		s.mu.Unlock()
		if it.Command != nil {
			h.Command(*it.Command)
		}
		t.Unselect(uid)
	}
	return t
}

// NewList draws a list view model.
func NewList(v View, h Host) fyne.CanvasObject {
	items := v.Items
	if len(items) > 5000 {
		items = items[:5000]
	}
	var l *widget.List
	l = widget.NewList(
		func() int { return len(items) },
		func() fyne.CanvasObject { return newRow(h) },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*row).set(items[i]) })
	l.OnSelected = func(i widget.ListItemID) {
		if c := items[i].Command; c != nil {
			h.Command(*c)
		}
		l.Unselect(i)
	}
	return l
}

// NewMessage draws {kind: message, text, actions}: text with buttons (item is "" in view/action).
func NewMessage(v View, h Host) fyne.CanvasObject {
	l := widget.NewLabel(v.Text)
	l.Wrapping = fyne.TextWrapWord
	box := container.NewVBox(l)
	for _, a := range v.Actions {
		a := a
		box.Add(widget.NewButton(a.Label, func() { h.Action("", a.ID) }))
	}
	return container.NewPadded(box)
}
