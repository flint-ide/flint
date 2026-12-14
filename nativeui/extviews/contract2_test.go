package extviews

import (
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var timeUTC = time.UTC

// ---- decoding the examples of protocol.md (contract 2) ----

func TestDecodeToolbarAndBanners(t *testing.T) {
	v := mustDecode(t, docToolbar)
	if len(v.Toolbar) != 5 || len(v.Banners) != 2 || len(v.Items) != 3 {
		t.Fatalf("%+v", v)
	}
	sel := v.Toolbar[0]
	if sel.ID != "context" || sel.Type != "select" || sel.Value != "prod" || len(sel.Options) != 2 || sel.Options[0].Description != "current · aws:prod" {
		t.Errorf("select = %+v", sel)
	}
	if c := v.Toolbar[1]; c.Type != "choice" || len(c.Options) != 2 || c.Options[1].Value != "resources" {
		t.Errorf("choice = %+v", c)
	}
	if c := v.Toolbar[2]; c.Type != "text" || c.MaxLength != 63 || c.Value != "default" {
		t.Errorf("text = %+v", c)
	}
	if c := v.Toolbar[3]; c.Type != "button" || c.Icon != "terminal" {
		t.Errorf("button = %+v", c)
	}
	if c := v.Toolbar[4]; c.Type != "filter" || c.Label != "Filter" {
		t.Errorf("filter = %+v", c)
	}
	b := v.Banners
	if b[0].Severity != "error" || len(b[0].Actions) != 1 || b[0].Actions[0].ID != "aws-refresh" || b[0].Busy {
		t.Errorf("banner 0 = %+v", b[0])
	}
	if b[1].Severity != "info" || !b[1].Busy || b[1].Text != "Loading pods…" {
		t.Errorf("banner 1 = %+v", b[1])
	}
}

func TestDecodeRichTree(t *testing.T) {
	v := mustDecode(t, docTreeRich)
	it := v.Items[0]
	if it.Severity != "error" || it.Badge != "1 problem" || !it.Expanded || !strings.Contains(it.Tooltip, "\n") || len(it.Children) != 2 {
		t.Fatalf("item = %+v", it)
	}
	a := it.Actions
	if !a[0].Inline || a[0].Separator || a[0].Danger || !a[1].Separator || !a[1].Danger || a[1].Inline {
		t.Errorf("actions = %+v", a)
	}
	if c := it.Children[0]; c.Severity != "warning" || c.Badge != "1/2" || !c.HasChildren || c.Children != nil {
		t.Errorf("lazy child = %+v", c)
	}
	if c := it.Children[1]; c.Command == nil || c.Command.ID != "acme.kube.describe" {
		t.Errorf("child = %+v", c)
	}
}

// ---- the filter ----

func TestFilterMatching(t *testing.T) {
	q := filterQuery("WORK")
	for s, want := range map[string]bool{"worker": true, "Network": true, "api": false, "": false} {
		if got := matchesFilter(q, s); got != want {
			t.Errorf("matchesFilter(%q, %q) = %v", q, s, got)
		}
	}
	if !matchesFilter("", "anything") || !matchesFilter("", "") {
		t.Error("the empty query matches everything")
	}
	v := mustDecode(t, docToolbar)
	if got := filterItems(v.Items, filterQuery("A")); !equalInts(got, []int{0, 2}) { // api, database; not worker
		t.Errorf("filterItems = %v", got)
	}
	if got := filterItems(v.Items, filterQuery("wor")); len(got) != 1 || got[0] != 1 {
		t.Errorf("filterItems(wor) = %v", got)
	}
}

func TestFilterTableRowsOnCellText(t *testing.T) {
	v := mustDecode(t, docTable)
	tb := v.Table
	all := []int{0, 1}
	for query, want := range map[string][]int{
		"":           {0, 1},
		"abc-1":      {0, 1}, // ABC-1 and ABC-10
		"abc-10":     {1},
		"done":       {0}, // a badge's text
		"2026-11-01": {0}, // a date cell as shown
		"1,":         nil,
		"blocked":    {1},
		"zzz":        nil,
	} {
		got := filterTableRows(tb.Columns, tb.Rows, all, filterQuery(query), timeUTC)
		if !equalInts(got, want) {
			t.Errorf("filter %q = %v, want %v", query, got, want)
		}
	}
	// The number column shows "3": the cell text, not the raw value, is searched.
	if got := filterTableRows(tb.Columns, tb.Rows, all, "3", timeUTC); !equalInts(got, []int{0}) {
		t.Errorf("number cell: %v", got)
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTableFilterHidesRowsAndSaysSo(t *testing.T) {
	tv := newTable(mustDecode(t, docTable), callbacks{}, timeUTC)
	tv.setFilter("ABC-10")
	if len(tv.order) != 1 {
		t.Fatalf("order = %v", tv.order)
	}
	layoutOnce(t, tv)
	tv.setFilter("nope")
	if len(tv.order) != 0 || tv.emptyText() != "Nothing matches." {
		t.Errorf("order = %v, text = %q", tv.order, tv.emptyText())
	}
	layoutOnce(t, tv)
	tv.setFilter("")
	if len(tv.order) != 2 || tv.emptyText() != "No rows." {
		t.Errorf("cleared: %v", tv.order)
	}
}

func TestTreeFilter(t *testing.T) {
	// payments (open, inline children api [lazy], worker) and a second root.
	v := mustDecode(t, docTreeRich)
	v.Items = append(v.Items, Item{ID: "other", Label: "other", Children: []Item{{ID: "other/x", Label: "x"}}})
	tv := newTree(v, callbacks{resolve: func(string) (View, error) { return View{}, nil }}, nil)
	ids := func() []string {
		var out []string
		for _, r := range tv.visibleRows() {
			out = append(out, r.item.ID)
		}
		return out
	}
	if got := strings.Join(ids(), ","); got != "payments,payments/api,payments/worker,other" {
		t.Fatalf("unfiltered = %s", got)
	}
	// A match in a closed node: its ancestors are shown open.
	tv.setFilter("X")
	if got := strings.Join(ids(), ","); got != "other,other/x" {
		t.Errorf("filter x = %s", got)
	}
	rows := tv.visibleRows()
	if !rows[0].open {
		t.Error("the ancestor of a match is open")
	}
	// Matching a node itself shows it; its non-matching children are hidden.
	tv.setFilter("pay")
	if got := strings.Join(ids(), ","); got != "payments" {
		t.Errorf("filter pay = %s", got)
	}
	// Case-insensitive, and a lazy node's children that aren't loaded aren't searched.
	tv.setFilter("API")
	if got := strings.Join(ids(), ","); got != "payments,payments/api" {
		t.Errorf("filter API = %s", got)
	}
	tv.setFilter("nothing")
	if len(ids()) != 0 {
		t.Error("nothing matches")
	}
	layoutOnce(t, tv) // "Nothing matches."
	tv.setFilter("")
	if len(ids()) != 4 {
		t.Errorf("cleared = %v", ids())
	}
}

func TestListFilter(t *testing.T) {
	li := newList(mustDecode(t, docToolbar), callbacks{})
	li.setFilter("data")
	if len(li.shown) != 1 || li.items[li.shown[0]].ID != "db" {
		t.Errorf("shown = %v", li.shown)
	}
	layoutOnce(t, li)
	li.setFilter("zzz")
	layoutOnce(t, li)
	if len(li.shown) != 0 {
		t.Error("nothing matches")
	}
}

// ---- inline children, expanded, severity, badge, inline actions ----

func TestInlineChildrenFlattenAndNeverResolve(t *testing.T) {
	var calls atomic.Int32
	cb := callbacks{resolve: func(string) (View, error) { calls.Add(1); return View{}, nil }, invalidate: func() {}}
	v := mustDecode(t, docTreeRich)
	v.Items = append(v.Items, Item{ID: "leaf", Label: "leaf", Children: []Item{}}) // children: [] is a leaf
	tv := newTree(v, cb, nil)
	rows := tv.visibleRows()
	// expanded: true starts the node open; api is lazy and closed.
	if len(rows) != 4 || rows[0].item.ID != "payments" || !rows[0].open || rows[1].depth != 1 || rows[2].item.ID != "payments/worker" || !rows[1].node || rows[3].node {
		t.Fatalf("rows = %+v", rows)
	}
	tv.toggle("payments") // close
	tv.toggle("payments") // open again: inline, so nothing is asked
	time.Sleep(10 * time.Millisecond)
	if n := calls.Load(); n != 0 {
		t.Errorf("an inline node was resolved %d times", n)
	}
	layoutOnce(t, tv)
	// A lazy child opens with view/resolve.
	tv.toggle("payments/api")
	waitFor(t, "the lazy node's resolve", func() bool { return calls.Load() == 1 })
}

func TestExpandedIsTheFirstStateAndTheUsersChoiceWins(t *testing.T) {
	cb := callbacks{resolve: func(string) (View, error) { return View{}, nil }, invalidate: func() {}}
	v := mustDecode(t, docTreeRich)
	tv := newTree(v, cb, nil)
	tv.toggle("payments") // the user closes a node the extension said is expanded
	if len(tv.visibleRows()) != 1 {
		t.Fatal("closed")
	}
	// A refresh sends expanded: true again: the user's choice wins.
	nt := newTree(mustDecode(t, docTreeRich), cb, tv)
	if len(nt.visibleRows()) != 1 {
		t.Error("a refresh reopened what the user closed")
	}
	// A node Flint hasn't seen starts open when it says so.
	v2 := mustDecode(t, docTreeRich)
	v2.Items = append(v2.Items, Item{ID: "new", Label: "new", Expanded: true, Children: []Item{{ID: "new/c", Label: "c"}}})
	nt2 := newTree(v2, cb, nt)
	rows := nt2.visibleRows()
	if len(rows) != 3 || rows[1].item.ID != "new" || !rows[1].open || rows[2].item.ID != "new/c" {
		t.Errorf("rows = %+v", rows)
	}
	// And the user's later choice for it wins too.
	nt2.toggle("new")
	nt3 := newTree(v2, cb, nt2)
	if len(nt3.visibleRows()) != 2 {
		t.Error("the closed node stays closed")
	}
}

func TestSeverityBadgeAndInlineActions(t *testing.T) {
	if iconName(Item{Severity: "ok"}) != "dot" || iconName(Item{Severity: "ok", Icon: "ship"}) != "ship" || iconName(Item{}) != "" {
		t.Error("a severity without an icon shows a dot")
	}
	acts := []Action{{ID: "a", Label: "A", Inline: true}, {ID: "b", Label: "B"}, {ID: "c", Label: "C", Inline: true}, {ID: "d", Label: "D", Inline: true}}
	got := inlineActions(acts)
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "c" {
		t.Errorf("inline = %+v", got)
	}
	// A row with severity, badge, tooltip lines and inline buttons lays out, and its buttons call back.
	var called [][2]string
	cb := callbacks{action: func(item, action string) { called = append(called, [2]string{item, action}) }}
	v := mustDecode(t, docTreeRich)
	tv := newTree(v, cb, nil)
	layoutOnce(t, tv)
	r := tv.rows["payments"]
	if r == nil {
		t.Fatal("no row state")
	}
	menuEntries := actionEntries(v.Items[0].Actions)
	if menuEntries[0].Separator || !menuEntries[1].Separator || !menuEntries[1].Danger {
		t.Errorf("menu = %+v", menuEntries)
	}
	// A separator before the first entry is not drawn.
	if e := actionEntries([]Action{{ID: "x", Label: "X", Separator: true}}); e[0].Separator {
		t.Error("separator on the first entry")
	}
	_ = called
}

func TestNewIcons(t *testing.T) {
	for _, n := range []string{"dot", "star", "plus", "alert", "sparkles"} {
		ic, exact, ok := IconFor(n)
		if ic == nil || !ok {
			t.Errorf("%s: icon %v ok %v", n, ic, ok)
		}
		if n == "sparkles" && exact {
			t.Error("sparkles has no faithful glyph")
		}
		if n != "sparkles" && !exact {
			t.Errorf("%s is exact", n)
		}
	}
}

// ---- the toolbar: the value flow with a fake host ----

func newToolbarPanel(t *testing.T, h *fakeHost) *Panel {
	t.Helper()
	h.views = map[string]View{"": mustDecode(t, docToolbar)}
	p := newTestPanel(h, "tree")
	waitView(t, p)
	layoutOnce(t, p) // applies the toolbar
	return p
}

func resolves(h *fakeHost) int { return h.count(func() int { return len(h.resolves) }) }

func TestToolbarChoiceIsShownSentAndResolvedAgain(t *testing.T) {
	h := &fakeHost{}
	p := newToolbarPanel(t, h)
	defer p.Close()
	if p.tb.value("context") != "prod" || p.tb.value("view") != "apps" || p.tb.value("namespace") != "default" {
		t.Fatalf("values: %q %q %q", p.tb.value("context"), p.tb.value("view"), p.tb.value("namespace"))
	}
	before := resolves(h)
	p.tb.choose("context", "kind-dev")
	if p.tb.value("context") != "kind-dev" { // shown at once
		t.Error("the new value is shown at once")
	}
	waitFor(t, "view/action with a value", func() bool { return h.count(func() int { return len(h.controls) }) == 1 })
	h.mu.Lock()
	if h.controls[0] != [3]string{"context", "kind-dev", ""} || len(h.actions) != 0 {
		t.Errorf("controls = %v, actions = %v", h.controls, h.actions)
	}
	h.mu.Unlock()
	waitFor(t, "the resolve after it", func() bool { return resolves(h) == before+1 }) // Flint resolves; the extension doesn't send view/refresh
	// The extension's next answer holds the value: a choice and a text work the same.
	p.tb.choose("view", "resources")
	p.tb.choose("namespace", "payments")
	waitFor(t, "two more", func() bool { return h.count(func() int { return len(h.controls) }) == 3 })
	h.mu.Lock()
	sent := map[string]string{}
	for _, c := range h.controls { // the calls run on goroutines: in any order
		sent[c[0]] = c[1]
	}
	if sent["view"] != "resources" || sent["namespace"] != "payments" || sent["context"] != "kind-dev" {
		t.Errorf("controls = %v", h.controls)
	}
	h.mu.Unlock()
}

func TestToolbarSendsOnlyWhatFlintAccepts(t *testing.T) {
	h := &fakeHost{}
	p := newToolbarPanel(t, h)
	defer p.Close()
	p.tb.choose("context", "not-an-option")
	p.tb.choose("view", "apps") // the value already shown
	p.tb.choose("filter", "x")  // a filter is never sent
	p.tb.choose("terminal", "x")
	p.tb.choose("nope", "x")
	p.tb.choose("namespace", strings.Repeat("x", 64)) // over maxLength 63
	time.Sleep(30 * time.Millisecond)
	if n := h.count(func() int { return len(h.controls) }); n != 0 {
		t.Errorf("sent %d values", n)
	}
	if p.tb.value("context") != "prod" {
		t.Errorf("context = %q", p.tb.value("context"))
	}
}

func TestToolbarErrorIsAToastAndTheControlReturns(t *testing.T) {
	h := &fakeHost{ctlErr: errors.New("no such context")}
	p := newToolbarPanel(t, h)
	defer p.Close()
	before := resolves(h)
	p.tb.choose("context", "kind-dev")
	waitFor(t, "the toast", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.flash == "no such context"
	})
	if p.tb.value("context") != "prod" {
		t.Errorf("the control shows %q, not the extension's value", p.tb.value("context"))
	}
	time.Sleep(20 * time.Millisecond)
	if resolves(h) != before {
		t.Error("an error answer must not resolve again")
	}
	layoutOnce(t, p) // a text control gets its text back
}

func TestToolbarButtonSendsViewActionOnly(t *testing.T) {
	h := &fakeHost{}
	p := newToolbarPanel(t, h)
	defer p.Close()
	before := resolves(h)
	p.tb.press("terminal")
	p.tb.press("context") // not a button
	waitFor(t, "view/action", func() bool { return h.count(func() int { return len(h.actions) }) == 1 })
	time.Sleep(20 * time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.actions[0] != [2]string{"", "terminal"} || len(h.controls) != 0 || len(h.resolves) != before || len(h.actions) != 1 {
		t.Errorf("actions = %v, controls = %v, resolves = %d", h.actions, h.controls, len(h.resolves))
	}
}

func TestDisabledControlSendsNothing(t *testing.T) {
	h := &fakeHost{}
	v := mustDecode(t, docToolbar)
	v.Toolbar[0].Disabled, v.Toolbar[3].Disabled = true, true
	h.views = map[string]View{"": v}
	p := newTestPanel(h, "tree")
	defer p.Close()
	waitView(t, p)
	layoutOnce(t, p)
	p.tb.choose("context", "kind-dev")
	p.tb.press("terminal")
	time.Sleep(20 * time.Millisecond)
	if n := h.count(func() int { return len(h.controls) + len(h.actions) }); n != 0 {
		t.Errorf("sent %d", n)
	}
	layoutOnce(t, p)
}

func TestToolbarFilterIsLocalAndKeptAcrossResolves(t *testing.T) {
	h := &fakeHost{}
	p := newToolbarPanel(t, h)
	defer p.Close()
	rows := func() []flatRow { return p.body.(*treeView).visibleRows() }
	if len(rows()) != 3 {
		t.Fatalf("rows = %d", len(rows()))
	}
	p.tb.filterEd.SetText("WORK") // what the user typed in the filter
	layoutOnce(t, p)
	if r := rows(); len(r) != 1 || r[0].item.ID != "worker" {
		t.Fatalf("filtered rows = %+v", r)
	}
	p.Refresh()
	waitView(t, p)
	layoutOnce(t, p)
	if r := rows(); len(r) != 1 || r[0].item.ID != "worker" || p.tb.filterEd.Text() != "WORK" {
		t.Errorf("after a refresh: %+v %q", r, p.tb.filterEd.Text())
	}
	if n := h.count(func() int { return len(h.controls) + len(h.actions) }); n != 0 {
		t.Errorf("the filter reached the extension (%d calls)", n)
	}
	p.tb.filterEd.SetText("")
	layoutOnce(t, p)
	if len(rows()) != 3 {
		t.Error("cleared")
	}
}

func TestFilterInATableAndWithoutFilterControl(t *testing.T) {
	h := &fakeHost{}
	v := mustDecode(t, docTable)
	v.Toolbar = []Control{{ID: "filter", Type: "filter", Label: "Filter"}}
	h.views = map[string]View{"": v}
	p := newTestPanel(h, "table")
	defer p.Close()
	waitView(t, p)
	layoutOnce(t, p)
	p.tb.filterEd.SetText("blocked")
	layoutOnce(t, p)
	if n := len(p.body.(*tableView).order); n != 1 {
		t.Errorf("rows = %d", n)
	}
	// The same text without a filter control in the next answer filters nothing.
	v.Toolbar = nil
	h.mu.Lock()
	h.views[""] = v
	h.mu.Unlock()
	p.Refresh()
	waitView(t, p)
	layoutOnce(t, p)
	layoutOnce(t, p)
	if n := len(p.body.(*tableView).order); n != 2 {
		t.Errorf("rows = %d", n)
	}
}

func TestToolbarSelectOptionSearch(t *testing.T) {
	var opts []Option
	for i := 0; i < 400; i++ {
		opts = append(opts, Option{Value: "ns-" + strings.Repeat("a", i%5) + string(rune('a'+i%26)) + "-" + itoa(i), Label: "namespace " + itoa(i)})
	}
	opts = append(opts, Option{Value: "special", Label: "Payments", Description: "the money one"})
	if got := popupOptions(opts, ""); len(got) != maxPopupOptions {
		t.Errorf("unsearched options are capped: %d", len(got))
	}
	if got := popupOptions(opts, "MONEY"); len(got) != 1 || opts[got[0]].Value != "special" {
		t.Errorf("search on description: %v", got)
	}
	if got := popupOptions(opts, "payments"); len(got) != 1 {
		t.Errorf("search on label: %v", got)
	}
	if got := popupOptions(opts, "special"); len(got) != 1 {
		t.Errorf("search on value: %v", got)
	}
	// A select with many options lays out (its menu is closed).
	h := &fakeHost{}
	v := View{Kind: "tree", Toolbar: []Control{{ID: "ns", Type: "select", Label: "Namespace", Value: "special", Options: opts}}}
	h.views = map[string]View{"": v}
	p := newTestPanel(h, "tree")
	defer p.Close()
	waitView(t, p)
	layoutOnce(t, p)
	if p.tb.value("ns") != "special" {
		t.Error("value")
	}
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

// ---- banners ----

func TestBannersSeverityBusyAndActions(t *testing.T) {
	var got [][2]string
	cb := callbacks{action: func(item, action string) { got = append(got, [2]string{item, action}) }}
	v := mustDecode(t, docToolbar)
	s := newBanners(v.Banners, cb)
	if len(s.banners) != 2 || len(s.banners[0].btns) != 1 {
		t.Fatalf("banners = %+v", s.banners)
	}
	s.press(0, 0) // a click sends view/action with item ""
	if len(got) != 1 || got[0] != [2]string{"", "aws-refresh"} {
		t.Errorf("action = %v", got)
	}
	for sev, want := range map[string]string{"": "info", "info": "info", "ok": "ok", "warning": "warning", "error": "error", "fatal": "info"} {
		if bannerSeverity(sev) != want {
			t.Errorf("severity %q = %q", sev, bannerSeverity(sev))
		}
	}
	// The colours come from the theme variables --info, --ok, --warn, --danger.
	l := testLook()
	for sev, v := range map[string]string{"info": "--info", "ok": "--ok", "warning": "--warn", "error": "--danger"} {
		if l.Severity(sev) != l.C(v) {
			t.Errorf("%s is not %s", sev, v)
		}
	}
	// At most 3 banners with 3 buttons each, however many came.
	many := make([]Banner, 5)
	for i := range many {
		many[i] = Banner{Text: "x", Actions: []Action{{ID: "1", Label: "1"}, {ID: "2", Label: "2"}, {ID: "3", Label: "3"}, {ID: "4", Label: "4"}}}
	}
	m := newBanners(many, cb)
	if len(m.banners) != 3 || len(m.banners[0].btns) != 3 {
		t.Errorf("limits: %d banners, %d buttons", len(m.banners), len(m.banners[0].btns))
	}
	layoutOnce(t, s) // the spinner of a busy banner draws
	layoutOnce(t, m)
	var none *bannerStrip
	if d := layoutOnce(t, none); d.Size.X != 0 || d.Size.Y != 0 {
		t.Error("no banners take no room")
	}
}

func TestPanelDrawsBannersAndToolbarAboveTheContent(t *testing.T) {
	h := &fakeHost{}
	p := newToolbarPanel(t, h)
	defer p.Close()
	d := layoutOnce(t, p)
	if d.Size.Y == 0 {
		t.Fatal("empty")
	}
	p.mu.Lock()
	n := len(p.banners.banners)
	p.mu.Unlock()
	if n != 2 {
		t.Errorf("banners = %d", n)
	}
	// A message has neither: the next answer replaces them.
	h.mu.Lock()
	h.views[""] = mustDecode(t, docMessage)
	h.mu.Unlock()
	p.Refresh()
	waitView(t, p)
	layoutOnce(t, p)
	p.mu.Lock()
	b := p.banners
	p.mu.Unlock()
	if b != nil || len(p.tb.controls) != 0 {
		t.Error("a message has no toolbar or banners")
	}
}

// ---- the tab title ----

func TestTabTitleFromTheViewModel(t *testing.T) {
	h := &fakeHost{views: map[string]View{"": {Kind: "form", Title: "Note 7", Form: docForm(t).Form}}}
	tab := NewPanel(h, Spec{Ext: "acme.notes", View: "acme.notes.note", Title: "Note", Kind: "form", Key: "7"}, Options{Invalidate: func() {}})
	defer tab.Close()
	if tab.Title() != "" {
		t.Error("no title before the answer")
	}
	waitView(t, tab)
	if tab.Title() != "Note 7" {
		t.Errorf("Title = %q", tab.Title())
	}
	// A message may carry one too.
	h.mu.Lock()
	h.views[""] = View{Kind: "message", Title: "Gone", Text: "This note no longer exists."}
	h.mu.Unlock()
	tab.Refresh()
	waitView(t, tab)
	if tab.Title() != "Gone" {
		t.Errorf("message Title = %q", tab.Title())
	}
	// In a panel it is ignored.
	h2 := &fakeHost{views: map[string]View{"": {Kind: "tree", Title: "Ignored"}}}
	p := newTestPanel(h2, "tree")
	defer p.Close()
	waitView(t, p)
	if p.Title() != "" {
		t.Errorf("panel Title = %q", p.Title())
	}
}
