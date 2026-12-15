package shell

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"flint/nativeui/hand"
	"flint/nativeui/widgets/fileicons"
	"flint/nativeui/widgets/tabs"
)

// The editor area: one strip of tabs that files, terminals, chats, diffs
// and every other area's views share, as in the web UI (EditorArea.tsx:
// "Files, terminals and agent chats share one tab area"; there is no bottom
// panel and no split). Each area registers its tab kinds and opens tabs of
// them with content it owns. With no tab open the welcome screen shows.

// TabContent is what a tab shows. Layout is called only while the tab is
// the active one; the content keeps its state between (the web UI keeps
// every tab mounted).
type TabContent interface {
	Layout(gtx C) D
}

// Optional interfaces of a TabContent (and, where it says so, of a side
// panel's content).
type (
	// TabCloser asks before its tab closes (unsaved edits, a running
	// program): it calls close when the tab may go, or never.
	TabCloser interface{ RequestClose(close func()) }
	// TabDisposer is told its tab is gone (stop a shell, cancel calls).
	TabDisposer interface{ Dispose() }
	// Activator is told when it is shown or hidden: the active tab, or the
	// side panel on screen (an extension's view/visible).
	Activator interface{ SetActive(active bool) }
	// Focuser takes the keyboard focus when its tab is activated (or its
	// panel is focused, FocusPanel).
	Focuser interface{ Focus() }
	// FocusScoper says where the focus is inside it, for shortcuts the
	// focused widget owns (Command.IgnoredIn); 0 when it has no focus.
	FocusScoper interface{ FocusScope() Scope }
	// Saver saves (editor.save, ⌘S / Ctrl+S, and Save All when quitting);
	// done is called on the UI goroutine.
	Saver interface{ Save(done func(error)) }
)

// Tab is an open tab.
type Tab struct {
	// ID is unique among tabs, by convention "<kind>:<what>" (the web UI's
	// "file:/p/a.go", "term:<id>").
	ID string
	// Kind is a registered TabKind's id.
	Kind string
	// Title is the strip's text; Tip the tooltip (a file's path).
	Title, Tip string
	// Status is the status bar's location text while the tab is active
	// (a file's path in its folder); "" shows the title.
	Status string
	// Path is the file or folder the tab is about (a file's path, a
	// terminal's folder): ActiveRoot follows it.
	Path string
	// Dirty shows the unsaved dot.
	Dirty bool
	// Dimmed draws the title faint (an exited terminal).
	Dimmed bool
	// Content draws it.
	Content TabContent
}

// TabKind is a kind of tab an area opens.
type TabKind struct {
	// ID is unique ("file", "terminal", "chat", "diff", "settings"…; the
	// web UI's Tab['kind'] values, or "<area>.<name>").
	ID string
	// Icon is an icon name (IconFor) for the kind, drawn before the title
	// of its tabs.
	Icon string
	// Menu, if set, is the tab's context menu (right click on it).
	Menu func(tabID string) []MenuItem
	// AskBeforeQuit: dirty tabs of this kind are named when quitting (the
	// web UI: file and remote-file tabs).
	AskBeforeQuit bool
}

type tabArea struct {
	s     *Shell
	kinds map[string]TabKind
	model tabModel
	tabs  map[string]*Tab

	state tabs.State
	strip tabs.Strip
	shown string // the tab whose content was told it is active
	plus  widget.Clickable
	extra []newTabItems

	published string // the active tab ActiveTabChanged last told
	banners   []banner
	bannerSeq int
	origin    image.Point // the active content's origin, in the window
}

// ActiveTabChanged is published on the bus whenever another tab becomes the
// active one (ID "" when the last tab closed): areas that follow the active
// tab (the git panel's repository, the language server's editor snapshot)
// subscribe instead of checking each frame. Kind and Path are the tab's.
type ActiveTabChanged struct {
	ID, Kind, Path string
}

// TabsChanged is published on the bus whenever the drawn tabs change (a tab
// opened, closed, hidden or shown): the session autosave follows it, as the
// web UI's follows the editor store's tabs.
type TabsChanged struct{}

type banner struct {
	id     int
	order  int
	layout func(gtx C) D
}

type newTabItems struct {
	order int
	items func() []MenuItem
}

func (a *tabArea) init(s *Shell) {
	a.s = s
	a.kinds = map[string]TabKind{}
	a.tabs = map[string]*Tab{}
	a.strip.State = &a.state
	a.strip.Icon = func(gtx C, name string, size int, c color.NRGBA) {
		gtx.Constraints = layout.Exact(image.Pt(size, size))
		st := s.fileIconStyle(float32(size) / gtx.Metric.PxPerDp)
		switch {
		case strings.HasPrefix(name, "file:"):
			fileicons.File(gtx, st, strings.TrimPrefix(name, "file:"))
		case strings.HasPrefix(name, "kind:"):
			fileicons.Kind(gtx, st, strings.TrimPrefix(name, "kind:"))
		default:
			drawIcon(gtx, name, size, c)
		}
	}
	a.strip.OnClose = func(i int) { s.RequestCloseTab(a.state.Tab(i).ID) }
	a.strip.OnMenu = func(i int) {
		t := a.tabs[a.state.Tab(i).ID]
		if t == nil {
			return
		}
		if k := a.kinds[t.Kind]; k.Menu != nil {
			s.OpenMenu(k.Menu(t.ID))
		}
	}
}

// RegisterTabKind adds a tab kind; an id already taken is an error.
func (s *Shell) RegisterTabKind(k TabKind) (remove func(), err error) {
	if k.ID == "" {
		return nil, fmt.Errorf("tab kind without an id")
	}
	if _, dup := s.tabs.kinds[k.ID]; dup {
		return nil, fmt.Errorf("duplicate tab kind: %s", k.ID)
	}
	s.tabs.kinds[k.ID] = k
	return func() { delete(s.tabs.kinds, k.ID) }, nil
}

// OpenTab opens t after the active tab and activates it; a tab with its id
// already open is activated instead (its content stays; title and tip are
// updated). It panics on an unregistered kind (a programming error).
func (s *Shell) OpenTab(t Tab) { s.openTab(t, false) }

// AddTab adds t at the end without switching to it (session restore,
// background terminals); no-op when it is open.
func (s *Shell) AddTab(t Tab) { s.openTab(t, true) }

func (s *Shell) openTab(t Tab, background bool) {
	a := &s.tabs
	if _, ok := a.kinds[t.Kind]; !ok {
		panic("shell: tab of an unregistered kind " + t.Kind)
	}
	if old := a.tabs[t.ID]; old != nil {
		if !background {
			old.Title, old.Tip = t.Title, t.Tip
			a.model.activate(t.ID)
			a.sync()
		}
		return
	}
	nt := t
	a.tabs[t.ID] = &nt
	a.model.open(t.ID, background)
	a.sync()
}

// Tab returns the open tab with this id.
func (s *Shell) Tab(id string) (*Tab, bool) {
	t, ok := s.tabs.tabs[id]
	return t, ok
}

// Tabs are the open tabs' ids in strip order (hidden ones included).
func (s *Shell) Tabs() []string { return slices.Clone(s.tabs.model.order) }

// TabsOfKind are the open tabs of a kind, in order.
func (s *Shell) TabsOfKind(kind string) []*Tab {
	var out []*Tab
	for _, id := range s.tabs.model.order {
		if t := s.tabs.tabs[id]; t.Kind == kind {
			out = append(out, t)
		}
	}
	return out
}

// ActiveTab is the active tab's id, "" for none.
func (s *Shell) ActiveTab() string { return s.tabs.model.active }

// BackHistory is the Back history: the previously active tabs, most
// recent last (terminal.toggle looks for the last terminal used).
func (s *Shell) BackHistory() []string { return slices.Clone(s.tabs.model.back) }

// GoBack activates the previously active tab (nav.back).
func (s *Shell) GoBack() { s.tabs.navigate(-1) }

// ActivateTab switches to the tab with this id.
func (s *Shell) ActivateTab(id string) {
	if s.tabs.tabs[id] != nil {
		s.tabs.model.activate(id)
		s.tabs.sync()
	}
}

// SetTabTitle, SetTabDirty and SetTabDimmed change an open tab.
func (s *Shell) SetTabTitle(id, title string) {
	if t := s.tabs.tabs[id]; t != nil && t.Title != title {
		t.Title = title
		s.tabs.state.SetTitle(id, title)
	}
}

func (s *Shell) SetTabDirty(id string, dirty bool) {
	if t := s.tabs.tabs[id]; t != nil && t.Dirty != dirty {
		t.Dirty = dirty
		s.tabs.state.SetDirty(id, dirty)
	}
}

func (s *Shell) SetTabDimmed(id string, dimmed bool) {
	if t := s.tabs.tabs[id]; t != nil && t.Dimmed != dimmed {
		t.Dimmed = dimmed
		s.tabs.state.SetFaint(id, dimmed)
	}
}

// SetTabBadge sets the short text drawn after a tab's title (a terminal
// agent's "waiting") in a theme colour ("" for --fg-muted); "" removes it.
func (s *Shell) SetTabBadge(id, badge, colorVar string) {
	if t := s.tabs.tabs[id]; t != nil {
		s.tabs.state.SetBadge(id, badge, colorVar)
		s.Invalidate()
	}
}

// AddBanner adds a strip drawn above the editor area's tabs, in order (the
// web UI's TrustBanner over EditorArea); layout returns zero dimensions
// while it has nothing to show. It returns the function that removes it.
func (s *Shell) AddBanner(order int, layout func(gtx C) D) (remove func()) {
	a := &s.tabs
	a.bannerSeq++
	id := a.bannerSeq
	a.banners = append(a.banners, banner{id, order, layout})
	slices.SortStableFunc(a.banners, func(x, y banner) int { return x.order - y.order })
	s.Invalidate()
	return func() {
		a.banners = slices.DeleteFunc(a.banners, func(b banner) bool { return b.id == id })
		s.Invalidate()
	}
}

// TabContentOrigin is where the active tab's content was last drawn, in
// window coordinates: add a position in the content's own coordinates
// (editor.PosRect) to open a menu there (OpenMenuAt).
func (s *Shell) TabContentOrigin() image.Point { return s.tabs.origin }

// SetTabStatus sets the status bar text of a tab.
func (s *Shell) SetTabStatus(id, status string) {
	if t := s.tabs.tabs[id]; t != nil {
		t.Status = status
	}
}

// HideTab stops drawing a tab (it stays open; activating it draws it
// again); false when no other tab is drawn. ShowTab draws it again.
func (s *Shell) HideTab(id string) bool {
	ok := s.tabs.model.hide(id)
	s.tabs.sync()
	return ok
}

func (s *Shell) ShowTab(id string) {
	s.tabs.model.show(id)
	s.tabs.sync()
}

// RequestCloseTab closes a tab after its content agreed (TabCloser).
func (s *Shell) RequestCloseTab(id string) {
	t := s.tabs.tabs[id]
	if t == nil {
		return
	}
	if c, ok := t.Content.(TabCloser); ok {
		c.RequestClose(func() { s.CloseTab(id) })
		return
	}
	s.CloseTab(id)
}

// CloseTab closes a tab without asking; the previously used tab becomes
// active (like IntelliJ).
func (s *Shell) CloseTab(id string) {
	a := &s.tabs
	t := a.tabs[id]
	if t == nil {
		return
	}
	delete(a.tabs, id)
	a.model.remove(id)
	if a.shown == id {
		a.shown = ""
		if act, ok := t.Content.(Activator); ok {
			act.SetActive(false)
		}
	}
	if d, ok := t.Content.(TabDisposer); ok {
		d.Dispose()
	}
	a.sync()
}

// AddNewTabItems adds entries to the "+" menu at the end of the strip (new
// file, scratch, terminals, in order); items is asked when the menu opens.
func (s *Shell) AddNewTabItems(order int, items func() []MenuItem) {
	s.tabs.extra = append(s.tabs.extra, newTabItems{order, items})
	slices.SortStableFunc(s.tabs.extra, func(a, b newTabItems) int { return a.order - b.order })
}

// SaveActive saves the active tab (editor.save).
func (s *Shell) SaveActive() {
	sv, ok := s.activeContent().(Saver)
	if !ok {
		return
	}
	sv.Save(func(err error) {
		if err != nil {
			s.Toast("Not saved: "+err.Error(), ToastError)
		}
	})
}

func (s *Shell) activeContent() TabContent {
	if t := s.tabs.tabs[s.tabs.model.active]; t != nil {
		return t.Content
	}
	return nil
}

// navigate walks the Back (-1) / Forward (1) history.
func (a *tabArea) navigate(d int) {
	if d < 0 {
		a.model.goBack()
	} else {
		a.model.goForward()
	}
	a.sync()
}

func (a *tabArea) cycle(d int) {
	a.model.cycle(d)
	a.sync()
}

// sync makes the strip show the model: rebuilt when the drawn tabs changed,
// else only the active one moves.
func (a *tabArea) sync() {
	drawn := a.model.drawn()
	same := a.state.Len() == len(drawn)
	for i := 0; same && i < len(drawn); i++ {
		same = a.state.Tab(i).ID == drawn[i]
	}
	if !same {
		prev := a.state
		a.state = tabs.State{}
		for _, id := range drawn {
			t := a.tabs[id]
			old := tabs.Tab{}
			if i := prev.Index(id); i >= 0 {
				old = prev.Tab(i)
			}
			a.state.Open(tabs.Tab{ID: id, Title: t.Title, Dirty: t.Dirty, Faint: t.Dimmed, Icon: tabIcon(a.kinds[t.Kind].Icon, t.Title),
				Badge: old.Badge, BadgeColor: old.BadgeColor})
		}
		a.s.Bus.Publish(TabsChanged{})
	}
	if i := a.state.Index(a.model.active); i >= 0 && i != a.state.Active() {
		a.state.Activate(i)
	}
	a.notifyActive()
	a.s.Invalidate()
}

// notifyActive publishes ActiveTabChanged when the active tab changed since
// it was last published.
func (a *tabArea) notifyActive() {
	if a.model.active == a.published {
		return
	}
	a.published = a.model.active
	e := ActiveTabChanged{ID: a.model.active}
	if t := a.tabs[e.ID]; t != nil {
		e.Kind, e.Path = t.Kind, t.Path
	}
	a.s.Bus.Publish(e)
}

// show tells the contents which one is active and focuses a newly shown
// one.
func (a *tabArea) show() {
	if a.shown == a.model.active {
		return
	}
	if old := a.tabs[a.shown]; old != nil {
		if act, ok := old.Content.(Activator); ok {
			act.SetActive(false)
		}
	}
	a.shown = a.model.active
	if t := a.tabs[a.shown]; t != nil {
		if act, ok := t.Content.(Activator); ok {
			act.SetActive(true)
		}
		if f, ok := t.Content.(Focuser); ok {
			f.Focus()
		}
	}
}

func (a *tabArea) layout(gtx C) D {
	s := a.s
	areaX := gtx.Constraints.Max.X
	top := 0
	children := make([]layout.FlexChild, 0, len(a.banners)+2)
	for _, b := range a.banners {
		children = append(children, layout.Rigid(func(gtx C) D {
			d := b.layout(gtx)
			top += d.Size.Y
			return d
		}))
	}
	if len(a.model.order) == 0 {
		a.shown = ""
		children = append(children, layout.Flexed(1, func(gtx C) D { return s.welcome.layout(gtx, s) }))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	a.show()
	children = append(children,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					before := a.state.Active()
					d := a.strip.Layout(gtx, s.Theme, s.UIShaper)
					if i := a.state.Active(); i != before && i >= 0 {
						a.model.activate(a.state.Tab(i).ID) // a click on a tab
						a.notifyActive()
					}
					return d
				}),
				layout.Rigid(a.layoutPlus),
			)
		}),
		layout.Flexed(1, func(gtx C) D {
			a.origin = image.Pt(s.workbenchX+s.workbenchW-areaX, s.titleH+top+gtx.Dp(32))
			FillMax(gtx, s.Color("--bg-editor"))
			t := a.tabs[a.model.active]
			if t == nil {
				return D{Size: gtx.Constraints.Max}
			}
			defer op.Offset(image.Point{}).Push(gtx.Ops).Pop()
			return t.Content.Layout(gtx)
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// layoutPlus is the "+" at the end of the strip: a menu of new tabs.
func (a *tabArea) layoutPlus(gtx C) D {
	s := a.s
	if len(a.extra) == 0 {
		return D{}
	}
	if a.plus.Clicked(gtx) {
		var items []MenuItem
		for i, e := range a.extra {
			if more := e.items(); len(more) > 0 {
				if i > 0 && len(items) > 0 {
					items = append(items, MenuItem{Separator: true})
				}
				items = append(items, more...)
			}
		}
		s.OpenMenu(items)
	}
	if a.plus.Hovered() {
		s.Tooltip("New file, scratch or terminal")
	}
	h := gtx.Dp(32)
	return hand.Layout(gtx, &a.plus, func(gtx C) D {
		sz := image.Pt(h, h)
		if a.plus.Hovered() {
			Fill(gtx, s.Color("--bg-hover"), image.Rectangle{Max: sz})
		}
		inset := (h - gtx.Dp(16)) / 2
		defer op.Offset(image.Pt(inset, inset)).Push(gtx.Ops).Pop()
		s.DrawIcon(gtx, "plus", 16, "--fg-muted")
		return D{Size: sz}
	})
}

// tabIcon is the icon a tab of a kind with icon name icon shows, as the web
// UI's TabIcon (EditorArea.tsx): a file's tab its FileIcon ("file:" and the
// title), the kinds it drew with TabKindIcon that icon ("kind:"), any
// other kind its named icon.
func tabIcon(icon, title string) string {
	switch icon {
	case "file":
		return "file:" + title
	case "terminal", "diff", "history", "settings", "debug", "profile":
		return "kind:" + icon
	case "agents":
		return "kind:chat"
	case "database":
		return "kind:sql"
	case "play":
		return "kind:run"
	}
	return icon
}
