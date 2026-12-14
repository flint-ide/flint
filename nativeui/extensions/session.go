package extensions

import (
	"encoding/json"
	"slices"
	"strings"

	"flint/internal/extensions/manifest"
	"flint/nativeui/session"
	"flint/nativeui/shell"
)

// The tab views' part of the session (store/session.ts captureTab and
// apply, kind "contrib"): a tab of a view whose manifest asks for it
// (restore: true) is saved with its key, title and data (data only up to
// session.MaxTabData). A restored tab shows "not available" until its
// extension offers the view (syncTabs), as in the web UI.

func (a *Area) publishSession() {
	a.s.Bus.Publish(session.Kind{Saved: "contrib", Tab: ContribKind, Save: a.saveTab, Restore: a.restoreTab})
}

func (a *Area) saveTab(t *shell.Tab, _ session.Folders) func() any {
	vt := a.tabs[t.ID]
	if vt == nil || vt.key == "" || !a.restores(vt.ext, vt.view) {
		return nil
	}
	v := session.ContribTab{Kind: "contrib", View: vt.view, Key: vt.key, Title: vt.title}
	data := vt.data
	if len(data) == 0 {
		data = json.RawMessage("null")
	}
	if len(data) <= session.MaxTabData {
		v.Data = slices.Clone(data)
	}
	return func() any { return v }
}

// restores reports whether the extension offers the tab view and asks for
// its tabs to be saved (tabKind(view)?.restore).
func (a *Area) restores(ext, view string) bool {
	i, ok := a.tabView(ext, view)
	return ok && slices.ContainsFunc(i.TabViews, func(t manifest.TabView) bool { return t.ID == view && t.Restore })
}

// extensionOf is the extension of a view id: every contributed id starts
// with "<publisher>.<name>.".
func extensionOf(view string) string {
	parts := strings.SplitN(view, ".", 3)
	if len(parts) < 3 || !manifest.ValidID(parts[0]+"."+parts[1]) {
		return ""
	}
	return parts[0] + "." + parts[1]
}

func (a *Area) restoreTab(raw json.RawMessage, _ any, _ session.Folders) string {
	var t session.ContribTab
	if !session.Decode(raw, &t) {
		return ""
	}
	ext := extensionOf(t.View)
	if ext == "" || t.Key == "" {
		return ""
	}
	id := ContribTabID(t.View, t.Key)
	if a.tabs[id] != nil {
		return id
	}
	vt := &viewTab{a: a, id: id, ext: ext, view: t.View, key: t.Key, title: t.Title, data: t.Data, k: a.kit()}
	if _, ok := a.tabView(ext, t.View); ok {
		vt.makePanel()
	}
	a.tabs[id] = vt
	tab := shell.Tab{ID: id, Kind: ContribKind, Title: t.Title, Content: vt}
	a.s.AddTab(tab)
	return id
}
