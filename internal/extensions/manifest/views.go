package manifest

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Declarative views (docs/design/extensions.md, "Component catalog"): what a
// panel or a tab view shows is data the extension answers view/resolve with,
// drawn by Flint's own components. Since extension contract 2 there is no
// other kind: webviews (an extension's own HTML in a frame) were removed
// (docs/design/extension-views-without-webviews.md).

// PanelViews are the kinds of view a panel may declare.
var PanelViews = []string{"tree", "list", "table", "form", "chart"}

// TabViewKinds are the kinds of view a tab view may declare.
var TabViewKinds = []string{"table", "form", "chart"}

const maxTabViews = 50

// TabView is a kind of editor tab the extension opens (window/openTab).
type TabView struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Icon is a name from Flint's icon set; empty shows the title only.
	Icon string `json:"icon,omitempty"`
	// View is a declarative kind (TabViewKinds: "table", "form", "chart").
	View string `json:"view"`
	// Restore: open tabs of this view are saved with the session.
	Restore bool `json:"restore,omitempty"`
}

// TabView returns the contributed tab view id, if there is one.
func (m *Manifest) TabView(id string) (TabView, bool) {
	i := slices.IndexFunc(m.Contributes.TabViews, func(t TabView) bool { return t.ID == id })
	if i < 0 {
		return TabView{}, false
	}
	return m.Contributes.TabViews[i], true
}

// ViewKind returns the declared kind of the panel or tab view id ("tree",
// "table", …) and whether it is a tab view.
func (m *Manifest) ViewKind(id string) (kind string, tab, ok bool) {
	for _, p := range m.Contributes.Panels {
		if p.ID == id {
			return p.View, false, true
		}
	}
	if t, found := m.TabView(id); found {
		return t.View, true, true
	}
	return "", false, false
}

// webviewsRemoved is the reason a manifest with a webview is refused.
const webviewsRemoved = `webviews are not part of extension contract 2: draw it with a declarative view`

// checkDeclarative: the view of a panel or tab view is one this Flint draws there.
func checkDeclarative(what, id, view string, kinds []string) error {
	if view == "webview" {
		return fmt.Errorf(`%s %s: view "webview": %s (%s)`, what, id, webviewsRemoved, quotedList(kinds))
	}
	if !slices.Contains(kinds, view) {
		return fmt.Errorf(`%s %s: view %q is not supported (this Flint draws %s)`, what, id, view, quotedList(kinds))
	}
	return nil
}

// refuseWebviewKey refuses a panel or tab view that still names its HTML
// file ("webview": { "html": … }), which contract 1 had and 2 doesn't.
// list is contributes.panels or contributes.tabViews as written.
func refuseWebviewKey(what string, list json.RawMessage) error {
	var entries []map[string]json.RawMessage
	if json.Unmarshal(list, &entries) != nil {
		return nil // the typed decoding reports the shape
	}
	for _, e := range entries {
		if _, ok := e["webview"]; ok {
			var id string
			_ = json.Unmarshal(e["id"], &id)
			return fmt.Errorf(`%s %s: "webview": %s`, what, truncate(id, 80), webviewsRemoved)
		}
	}
	return nil
}

func (m *Manifest) checkTabViews(own func(kind, id string) error) error {
	if len(m.Contributes.TabViews) > maxTabViews {
		return fmt.Errorf("contributes.tabViews: at most %d", maxTabViews)
	}
	for _, t := range m.Contributes.TabViews {
		if err := own("tab view", t.ID); err != nil {
			return err
		}
		if err := checkText("tab view title", t.Title, 60, true); err != nil {
			return err
		}
		if t.Icon != "" && !iconPattern.MatchString(t.Icon) {
			return fmt.Errorf("tab view %s: icon %q is not a name from Flint's icon set", t.ID, t.Icon)
		}
		if err := checkDeclarative("tab view", t.ID, t.View, TabViewKinds); err != nil {
			return err
		}
	}
	return nil
}

func quotedList(list []string) string {
	out := ""
	for i, s := range list {
		if i > 0 {
			out += ", "
		}
		out += `"` + s + `"`
	}
	return out
}

// ParseProperty reads one property of the settings schema subset (schema.go)
// outside a manifest: a form view's field uses the same keywords and the same
// checks as a setting.
func ParseProperty(key string, data []byte) (Property, error) {
	if !keyPattern.MatchString(key) {
		return Property{}, fmt.Errorf("%q: use letters, digits, dashes and underscores", truncate(key, 40))
	}
	return parseProperty(key, data)
}
