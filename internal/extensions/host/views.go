package host

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"flint/internal/extensions/manifest"
	"flint/internal/jsonrpc"
)

// View models (view/resolve's result), as the frontend draws them. What an
// extension sends is untrusted: it is decoded into these types, cut to the
// limits below and stripped of control characters, and anything that would
// reach another extension's or Flint's ids is dropped. Text is always plain
// text.

// Limits on a view model.
const (
	maxItems       = 5000
	maxLabel       = 2000
	maxItemID      = 256
	maxItemActions = 10
	maxArgs        = 16 << 10
	// maxDepth is the number of levels of a tree answer, the top one
	// included: deeper inline children are dropped.
	maxDepth = 8
	// maxBadge is an item's badge, in characters.
	maxBadge = 40
	// maxInlineActions are the actions shown as buttons on one row.
	maxInlineActions = 2
	// maxTabTitle is a tab's title from its view model.
	maxTabTitle = 100
)

// Events for tab views.
const (
	// EventOpenTab carries an OpenTabEvent.
	EventOpenTab = "extensions:openTab"
)

// Limits on tabs.
const (
	maxTabKey  = 256
	maxTabData = 64 << 10
)

// ViewFeatures are the additions to declarative views of contract 2 this
// Flint draws (initialize's capabilities.viewFeatures): one name for each,
// so a later Flint can announce more.
var ViewFeatures = []string{"toolbar", "banners", "treeChildren", "itemBadges", "actionStyles", "actionValues", "tabTitle", "formSave"}

// View is a panel's or a tab's content: items of a tree or list, a table, a
// form or a chart (richviews.go), or a message; any of them but a message
// may have a toolbar and banners above it (toolbar.go).
type View struct {
	// Kind is "tree", "list", "table", "form", "chart" or "message".
	Kind  string `json:"kind"`
	Items []Item `json:"items"`
	// Table, Form and Chart are the content of a view of that kind.
	Table *Table `json:"table,omitempty"`
	Form  *Form  `json:"form,omitempty"`
	Chart *Chart `json:"chart,omitempty"`
	// Text and Actions are a message's.
	Text    string   `json:"text,omitempty"`
	Actions []Action `json:"actions,omitempty"`
	// Toolbar are the controls above the content, Banners the notices
	// between them and the content (toolbar.go).
	Toolbar []Control `json:"toolbar,omitempty"`
	Banners []Banner  `json:"banners,omitempty"`
	// Title is a tab's title (a tab view only; "" keeps the tab's).
	Title string `json:"title,omitempty"`
	// Truncated: the extension sent more than maxItems items or rows, or
	// more series or points than a chart holds.
	Truncated bool `json:"truncated,omitempty"`
	// Cut says, in words, what else Flint left out of the answer because it
	// broke a rule (too many controls or banners, children too deep, a
	// repeated id, …). flint-extcheck fails on it.
	Cut []string `json:"cut,omitempty"`
}

// Item is a row of a tree or list.
type Item struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	// Tooltip is plain text; line breaks are kept.
	Tooltip string `json:"tooltip,omitempty"`
	// Icon is a name from Flint's icon set; unknown names show none.
	Icon string `json:"icon,omitempty"`
	// HasChildren: a tree node the user can expand. Without Children its
	// children come from view/resolve with parent; with them, never.
	HasChildren bool `json:"hasChildren,omitempty"`
	// Children are a tree node's children, sent inline with it.
	Children []Item `json:"children,omitempty"`
	// Expanded: a tree node is open the first time Flint sees its id.
	Expanded bool `json:"expanded,omitempty"`
	// Severity (info, ok, warning, error) colors the icon and the badge.
	Severity string `json:"severity,omitempty"`
	// Badge is a short text drawn as a pill at the end of the row.
	Badge string `json:"badge,omitempty"`
	// Actions are the item's context menu.
	Actions []Action `json:"actions,omitempty"`
	// Command runs on click: one of the extension's own commands.
	Command *CommandRef `json:"command,omitempty"`
}

// Action is a button or context menu entry; choosing it sends view/action.
type Action struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Separator draws a line before the entry in a menu.
	Separator bool `json:"separator,omitempty"`
	// Danger draws the entry as destructive; Flint asks nothing.
	Danger bool `json:"danger,omitempty"`
	// Inline also shows the entry as a button on its row.
	Inline bool `json:"inline,omitempty"`
}

// CommandRef names a command of the extension and its arguments.
type CommandRef struct {
	ID   string          `json:"id"`
	Args json.RawMessage `json:"args,omitempty"`
}

// OpenTabEvent is EventOpenTab's data: open or focus the tab of view and key.
type OpenTabEvent struct {
	Extension string          `json:"extension"`
	View      string          `json:"view"`
	Key       string          `json:"key"`
	Title     string          `json:"title"`
	Data      json.RawMessage `json:"data,omitempty"`
}

var iconName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

// cleanView makes v safe to draw as the content of a view of kind want
// ("tree" or "list", or a message for any kind); tab: the view is a tab's.
func cleanView(v View, want string, tab bool, m *manifest.Manifest) View {
	out := View{Kind: v.Kind, Items: []Item{}}
	if tab {
		out.Title = cleanText(v.Title, maxTabTitle)
	}
	if v.Kind == "message" {
		out.Text = cleanText(v.Text, maxLabel)
		out.Actions = cleanActions(v.Actions, false)
		return out
	}
	if v.Kind != want {
		return View{Kind: "message", Items: []Item{}, Text: "The extension sent a " + cleanText(v.Kind, 20) + " view for a " + want + " panel."}
	}
	c := itemCleaner{tree: want == "tree", m: m, seen: map[string]bool{}}
	out.Items = c.items(v.Items, 1)
	out.Truncated = c.truncated
	if c.deep {
		out.Cut = append(out.Cut, "children deeper than 8 levels")
	}
	cleanChrome(&out, v.Toolbar, v.Banners, want)
	return out
}

// itemCleaner cleans the items of one answer, children included: ids are
// unique across the whole answer and all levels count towards maxItems.
type itemCleaner struct {
	tree      bool
	m         *manifest.Manifest
	seen      map[string]bool
	count     int
	truncated bool
	deep      bool
}

func (c *itemCleaner) items(list []Item, depth int) []Item {
	out := []Item{}
	for _, it := range list {
		if c.count == maxItems {
			c.truncated = true
			break
		}
		it.ID = cleanText(it.ID, maxItemID)
		if it.ID == "" || c.seen[it.ID] {
			continue
		}
		c.seen[it.ID] = true
		c.count++
		it.Label = cleanText(it.Label, maxLabel)
		it.Description = cleanText(it.Description, maxLabel)
		it.Tooltip = cleanMultiline(it.Tooltip, maxLabel)
		if !iconName.MatchString(it.Icon) {
			it.Icon = ""
		}
		if !validSeverity(it.Severity) {
			it.Severity = ""
		}
		if it.Severity != "" && it.Icon == "" {
			it.Icon = "dot"
		}
		it.Badge = cleanText(it.Badge, maxBadge)
		it.Actions = cleanActions(it.Actions, true)
		it.Command = cleanCommand(it.Command, c.m)
		children := it.Children
		it.Children = nil
		switch {
		case !c.tree:
			it.HasChildren, it.Expanded = false, false
		case children != nil && depth == maxDepth:
			c.deep = c.deep || len(children) > 0
			it.HasChildren = false
		case children != nil:
			// Inline: never resolved with parent, even when empty.
			it.Children = c.items(children, depth+1)
			it.HasChildren = len(it.Children) > 0
			if !it.HasChildren {
				it.Children = nil
			}
		}
		it.Expanded = it.Expanded && it.HasChildren
		out = append(out, it)
	}
	return out
}

func validSeverity(s string) bool {
	for _, v := range severities {
		if s == v {
			return true
		}
	}
	return false
}

// cleanActions keeps up to maxItemActions entries with an id and a label.
// styled keeps separator, danger and inline (a row's actions); a message's
// buttons and a banner's have none of them.
func cleanActions(list []Action, styled bool) []Action {
	var out []Action
	inline := 0
	for _, a := range list {
		if len(out) == maxItemActions {
			break
		}
		a.ID, a.Label = cleanText(a.ID, 64), cleanText(a.Label, 60)
		if a.ID == "" || a.Label == "" {
			continue
		}
		if !styled {
			a.Separator, a.Danger, a.Inline = false, false, false
		}
		if a.Inline {
			if inline == maxInlineActions {
				a.Inline = false
			} else {
				inline++
			}
		}
		out = append(out, a)
	}
	return out
}

// cleanCommand keeps a reference to one of the extension's own commands.
func cleanCommand(c *CommandRef, m *manifest.Manifest) *CommandRef {
	if c == nil {
		return nil
	}
	if _, ok := m.Command(c.ID); !ok || len(c.Args) > maxArgs {
		return nil
	}
	return &CommandRef{ID: c.ID, Args: c.Args}
}

// cleanText drops control characters (a tab becomes a space) and invalid
// UTF-8, and cuts the text at limit runes.
func cleanText(s string, limit int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n':
			return ' '
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || (r >= '‪' && r <= '‮') || (r >= '⁦' && r <= '⁩'):
			return -1
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit-1]) + "…"
	}
	return s
}

// openTab opens one of the extension's tab views (window/openTab).
func (e *ext) openTab(params json.RawMessage) error {
	var p OpenTabEvent
	if err := decode(params, &p); err != nil {
		return err
	}
	if _, ok := e.m.TabView(p.View); !ok {
		return jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "no tab view %q in the manifest", p.View)
	}
	key := cleanText(p.Key, maxTabKey)
	if key == "" {
		return invalid("a tab needs a key")
	}
	if len(p.Data) > maxTabData {
		return invalid("tab data is larger than %d KiB", maxTabData>>10)
	}
	title := cleanText(p.Title, 100)
	if title == "" {
		tv, _ := e.m.TabView(p.View)
		title = tv.Title
	}
	e.h.o.App.Emit(EventOpenTab, OpenTabEvent{Extension: e.id, View: p.View, Key: key, Title: title, Data: p.Data})
	return nil
}
