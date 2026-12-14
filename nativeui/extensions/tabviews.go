package extensions

import (
	"encoding/json"
	"slices"
	"strings"

	"gioui.org/layout"

	"flint/internal/extensions/host"
	"flint/internal/extensions/manifest"
	"flint/nativeui/extviews"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Tab views: an extension's table, form or chart in an editor tab
// (window/openTab → extensions:openTab; store/editor.ts openContributed,
// DeclarativeView.tsx). One tab per view and key; opening it again shows it
// with the new title.

// ContribKind is the web UI's tab kind of contributed tabs.
const ContribKind = "contrib"

// ContribTabID is the id of the tab of a tab view's key
// (store/editor.ts contributedTabId).
func ContribTabID(view, key string) string { return "contrib:" + view + ":" + key }

type viewTab struct {
	a              *Area
	id             string
	ext, view, key string
	title          string
	data           json.RawMessage
	panel          *extviews.Panel // nil while the extension doesn't offer the view
	active         bool
	dirty          bool
	k              *controls.Kit
}

func (a *Area) registerTabKinds() {
	if _, err := a.s.RegisterTabKind(shell.TabKind{ID: ContribKind}); err != nil {
		a.s.Toast(err.Error(), shell.ToastError)
	}
	if _, err := a.s.RegisterTabKind(shell.TabKind{ID: ManageKind, Icon: "puzzle"}); err != nil {
		a.s.Toast(err.Error(), shell.ToastError)
	}
}

// tabView is the extension's contributed tab view of this id, if it offers
// it now.
func (a *Area) tabView(ext, view string) (host.Info, bool) {
	i, ok := a.info(ext)
	if !ok || !contributes(i) {
		return i, false
	}
	return i, slices.ContainsFunc(i.TabViews, func(t manifest.TabView) bool {
		return t.ID == view && isTabView(t.View)
	})
}

// openTab is extensions:openTab.
func (a *Area) openTab(e OpenTab) {
	id := ContribTabID(e.View, e.Key)
	if t := a.tabs[id]; t != nil {
		t.title, t.data = e.Title, e.Data
		a.s.SetTabTitle(id, e.Title)
		a.s.ActivateTab(id)
		return
	}
	if _, ok := a.tabView(e.Extension, e.View); !ok {
		return // Go checked it; the list here is older
	}
	t := &viewTab{a: a, id: id, ext: e.Extension, view: e.View, key: e.Key, title: e.Title, data: e.Data,
		k: controls.NewKit(a.s.Theme, a.s.UIShaper)}
	t.makePanel()
	a.tabs[id] = t
	a.s.OpenTab(shell.Tab{ID: id, Kind: ContribKind, Title: e.Title, Content: t})
}

func (t *viewTab) kind() string {
	i, _ := t.a.info(t.ext)
	for _, v := range i.TabViews {
		if v.ID == t.view {
			return v.View
		}
	}
	return ""
}

func (t *viewTab) makePanel() {
	t.panel = extviews.NewPanel(t.a.b.ViewHost(t.ext),
		extviews.Spec{Ext: t.ext, View: t.view, Title: t.title, Kind: t.kind(), Key: t.key, Data: t.data},
		extviews.Options{Invalidate: t.a.s.Invalidate})
	t.panel.SetActive(t.active)
}

// syncTabs follows the list: a tab of an installed extension that has no
// such tab view (any more) is closed (model.ts staleTabs); one whose
// extension is off or gone says it is not available until it is back.
func (a *Area) syncTabs() {
	for id, t := range a.tabs {
		i, installed := a.info(t.ext)
		_, offered := a.tabView(t.ext, t.view)
		switch {
		case installed && contributes(i) && !offered:
			a.s.CloseTab(id)
		case !offered && t.panel != nil:
			t.panel.Close()
			t.panel = nil
			a.s.SetTabDirty(id, false)
			t.dirty = false
		case offered && t.panel == nil:
			t.makePanel()
		}
	}
	a.s.Invalidate()
}

// TabViews are the open tab views' ids (tests).
func (a *Area) TabViews() []string {
	var ids []string
	for id := range a.tabs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// Layout draws the view; a title from the answer and the form's unsaved
// state go to the tab.
func (t *viewTab) Layout(gtx layout.Context) layout.Dimensions {
	shell.FillMax(gtx, t.a.s.Color("--bg-editor"))
	if t.panel == nil {
		return layout.UniformInset(24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return t.k.Text(gtx, t.title+" is not available.", controls.TextStyle{Size: 13, Color: t.a.s.Color("--fg-muted")})
		})
	}
	d := t.panel.Layout(gtx, t.a.look)
	t.follow()
	return layout.Dimensions{Size: gtx.Constraints.Max, Baseline: d.Baseline}
}

// follow copies the answer's title and the form's dirty state to the tab.
func (t *viewTab) follow() {
	if title := strings.TrimSpace(t.panel.Title()); title != "" && title != t.title {
		t.title = title
		t.a.s.SetTabTitle(t.id, title)
	}
	if d := t.panel.Dirty(); d != t.dirty {
		t.dirty = d
		t.a.s.SetTabDirty(t.id, d)
	}
}

// SetActive: view/visible follows the tab being shown.
func (t *viewTab) SetActive(on bool) {
	t.active = on
	if t.panel != nil {
		t.panel.SetActive(on)
	}
}

// Save is ⌘S / Ctrl+S: a form with "save" is submitted.
func (t *viewTab) Save(done func(error)) {
	if t.panel != nil {
		t.panel.Save()
	}
	done(nil)
}

// Dispose: the tab is gone.
func (t *viewTab) Dispose() {
	if t.panel != nil {
		t.panel.Close()
		t.panel = nil
	}
	delete(t.a.tabs, t.id)
}
