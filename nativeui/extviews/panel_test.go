package extviews

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/op"
)

func layoutOnce(t *testing.T, b interface{ Layout(C, *Look) D }) D {
	t.Helper()
	var ops op.Ops
	return b.Layout(testGtx(&ops), testLook())
}

func newTestPanel(h Host, kind string) *Panel {
	return NewPanel(h, Spec{Ext: "acme.jira", View: "acme.jira.issues", Title: "Issues", Kind: kind}, Options{Invalidate: func() {}, Location: time.UTC})
}

// waitView lays the panel out until its answer arrived.
func waitView(t *testing.T, p *Panel) {
	t.Helper()
	waitFor(t, "the answer", func() bool {
		layoutOnce(t, p)
		p.mu.Lock()
		defer p.mu.Unlock()
		return !p.loading
	})
}

func TestEveryKindLaysOut(t *testing.T) {
	cases := map[string]struct {
		kind string
		view View
	}{
		"tree":    {"tree", mustDecode(t, docTree)},
		"list":    {"list", func() View { v := mustDecode(t, docTree); v.Kind = "list"; return v }()},
		"message": {"tree", mustDecode(t, docMessage)},
		"table":   {"table", mustDecode(t, docTable)},
		"form":    {"form", docForm(t)},
		"chart":   {"chart", mustDecode(t, docChart)},
		"empty":   {"tree", View{Kind: "tree"}},
		"unknown": {"tree", View{Kind: "cards"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := &fakeHost{views: map[string]View{"": c.view}}
			p := newTestPanel(h, c.kind)
			defer p.Close()
			waitView(t, p)
			if d := layoutOnce(t, p); d.Size.X == 0 || d.Size.Y == 0 {
				t.Errorf("empty layout %v", d.Size)
			}
			// A second frame, and a tab (a key) draws too.
			layoutOnce(t, p)
		})
	}
}

func TestPanelLifecycle(t *testing.T) {
	h := &fakeHost{views: map[string]View{"": mustDecode(t, docTree)}}
	p := newTestPanel(h, "tree")
	if n := h.count(func() int { return len(h.resolves) }); n != 0 {
		t.Fatalf("nothing is asked before the panel is shown: %d", n)
	}
	waitView(t, p)
	waitFor(t, "view/visible", func() bool { return h.count(func() int { return len(h.visible) }) == 1 })
	p.SetActive(false)
	waitFor(t, "view/visible false", func() bool { return h.count(func() int { return len(h.visible) }) == 2 })
	h.mu.Lock()
	if !h.visible[0] || h.visible[1] {
		t.Errorf("visible = %v", h.visible)
	}
	h.mu.Unlock()
	p.Close()
}

func TestPanelErrorAndTryAgain(t *testing.T) {
	h := &fakeHost{err: errors.New("extension is not responding"), views: map[string]View{"": mustDecode(t, docTree)}}
	p := newTestPanel(h, "tree")
	defer p.Close()
	waitView(t, p)
	p.mu.Lock()
	msg := p.err
	eb := p.errBody
	p.mu.Unlock()
	if msg != "extension is not responding" || eb == nil {
		t.Fatalf("err = %q", msg)
	}
	h.mu.Lock()
	h.err = nil
	h.mu.Unlock()
	eb.(*notice).buttons[0].do() // "Try again"
	waitFor(t, "a good answer", func() bool {
		layoutOnce(t, p)
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.err == "" && p.body != nil
	})
}

// Contract 2 has no webviews: a "webview" kind is the unknown-kind message and
// the extension is never asked.
func TestWebviewKindIsTheUnknownKindMessage(t *testing.T) {
	h := &fakeHost{}
	p := NewPanel(h, Spec{Ext: "acme.kube", View: "acme.kube.pods", Title: "Pods", Kind: "webview"}, Options{})
	d := layoutOnce(t, p)
	p.Refresh()
	p.SetActive(false)
	p.Close()
	if d.Size.X == 0 {
		t.Error("the message is drawn")
	}
	time.Sleep(20 * time.Millisecond)
	if n := h.count(func() int { return len(h.resolves) + len(h.visible) }); n != 0 {
		t.Errorf("host calls: %d", n)
	}
	n := newUnknown("webview").(*notice)
	if !strings.Contains(n.text, "webview") || !strings.Contains(n.text, "can't draw") {
		t.Errorf("message = %+v", n)
	}
}

func TestMessageButtonSendsViewActionWithEmptyItem(t *testing.T) {
	h := &fakeHost{}
	p := newTestPanel(h, "tree")
	defer p.Close()
	b := newMessage(mustDecode(t, docMessage), p.callbacks()).(*notice)
	b.buttons[0].do()
	waitFor(t, "view/action", func() bool { return h.count(func() int { return len(h.actions) }) == 1 })
	if h.actions[0] != [2]string{"", "signin"} {
		t.Errorf("action = %v", h.actions[0])
	}
}

func TestFailedActionIsShown(t *testing.T) {
	p := newTestPanel(&fakeHost{}, "tree")
	defer p.Close()
	p.report(errors.New("boom"))
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.flash != "boom" {
		t.Errorf("flash = %q", p.flash)
	}
}

func TestTreeResolvesLazilyAndRefreshKeepsExpanded(t *testing.T) {
	root := View{Kind: "tree", Items: []Item{{ID: "r", Label: "root", HasChildren: true}, {ID: "leaf", Label: "leaf"}}}
	h := &fakeHost{views: map[string]View{"": root, "r": {Kind: "tree", Items: []Item{{ID: "r/c", Label: "child"}}}}}
	p := newTestPanel(h, "tree")
	defer p.Close()
	waitView(t, p)
	tr := p.body.(*treeView)
	if rows := tr.visibleRows(); len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	tr.toggle("r")
	waitFor(t, "children", func() bool { r := tr.visibleRows(); return len(r) == 3 && r[1].note == "" })
	if rows := tr.visibleRows(); rows[1].item.ID != "r/c" || rows[1].depth != 1 {
		t.Errorf("rows = %+v", rows)
	}
	tr.toggle("r") // closed
	if len(tr.visibleRows()) != 2 {
		t.Error("closing hides the children")
	}
	tr.toggle("r") // open again: asked again (ExtensionPanel.tsx loads on every open)
	waitFor(t, "children again", func() bool { r := tr.visibleRows(); return len(r) == 3 && r[1].note == "" })

	// A refresh builds a new tree that keeps the node open and asks for its children again.
	before := h.count(func() int { return len(h.resolves) })
	p.Refresh()
	waitFor(t, "the refresh", func() bool { return h.count(func() int { return len(h.resolves) }) >= before+2 })
	waitFor(t, "a new tree with children", func() bool {
		p.mu.Lock()
		nt, _ := p.body.(*treeView)
		p.mu.Unlock()
		if nt == nil || nt == tr {
			return false
		}
		r := nt.visibleRows()
		return len(r) == 3 && r[1].note == ""
	})
}

func TestTreeShowsLoadingAndErrors(t *testing.T) {
	tr := newTree(View{Kind: "tree", Items: []Item{{ID: "r", Label: "root", HasChildren: true}}}, callbacks{
		resolve: func(string) (View, error) { return View{}, errors.New("no access") },
	}, nil)
	tr.mu.Lock()
	tr.expanded["r"] = true
	tr.children["r"] = childState{loading: true}
	tr.mu.Unlock()
	if rows := tr.visibleRows(); len(rows) != 2 || rows[1].note != "Loading…" {
		t.Errorf("loading: %+v", rows)
	}
	tr.loadChildren("r")
	waitFor(t, "the error", func() bool { r := tr.visibleRows(); return len(r) == 2 && r[1].isError })
	if r := tr.visibleRows(); r[1].note != "no access" {
		t.Errorf("error row = %+v", r[1])
	}
	layoutOnce(t, tr)
}

func TestTreeClickRunsCommandElseOpens(t *testing.T) {
	var ran []string
	cb := callbacks{command: func(c CommandRef) { ran = append(ran, c.ID+" "+string(c.Args)) }, resolve: func(string) (View, error) { return View{}, nil }}
	cmd := &CommandRef{ID: "acme.open", Args: json.RawMessage(`{"k":1}`)}
	if !runCommand(cb, cmd) || len(ran) != 1 || ran[0] != `acme.open {"k":1}` {
		t.Errorf("ran = %v", ran)
	}
	if runCommand(cb, nil) {
		t.Error("no command, nothing runs")
	}
}

func TestFormSubmitFlow(t *testing.T) {
	h := &fakeHost{views: map[string]View{"": docForm(t)}}
	p := newTestPanel(h, "form")
	defer p.Close()
	waitView(t, p)
	f := p.body.(*formView)

	// Empty required comment: refused here, nothing sent.
	if bad := f.press(); bad["comment"] != "is required" {
		t.Fatalf("bad = %v", bad)
	}
	if n := h.count(func() int { return len(h.submits) }); n != 0 {
		t.Fatalf("sent %d submits", n)
	}
	layoutOnce(t, p)
	if f.fields[0].err != "Is required" {
		t.Errorf("shown error = %q", f.fields[0].err)
	}

	// The extension refuses the value: its reason is shown under the field until the text changes.
	h.mu.Lock()
	h.result = FormResult{Errors: map[string]string{"comment": "mentions a user who can't see this issue"}, Error: "The issue is locked."}
	h.mu.Unlock()
	f.fields[0].ed.SetText("hi @bob")
	if bad := f.press(); len(bad) != 0 {
		t.Fatalf("bad = %v", bad)
	}
	waitFor(t, "the submit", func() bool { return h.count(func() int { return len(h.submits) }) == 1 })
	h.mu.Lock()
	got := h.submits[0]
	h.mu.Unlock()
	if got["comment"] != "hi @bob" || got["notify"] != true || got["priority"] != "normal" || got["token"] != "" || len(got) != 4 {
		t.Errorf("values = %#v", got)
	}
	waitFor(t, "the answer", func() bool {
		layoutOnce(t, p)
		return f.fields[0].err != "" && f.problemText() != ""
	})
	if f.fields[0].err != "Mentions a user who can't see this issue" || f.problemText() != "The issue is locked." {
		t.Errorf("err = %q, problem = %q", f.fields[0].err, f.problemText())
	}
	f.fields[0].ed.SetText("hi bob")
	layoutOnce(t, p)
	if f.fields[0].err != "" {
		t.Errorf("the extension's reason goes away when the value changes: %q", f.fields[0].err)
	}

	// Accepted: a confirmation, the secret is cleared and the view is loaded again.
	h.mu.Lock()
	h.result = FormResult{Message: "Saved."}
	h.mu.Unlock()
	f.fields[3].ed.SetText("s3cret")
	before := h.count(func() int { return len(h.resolves) })
	f.press()
	waitFor(t, "accepted", func() bool { return h.count(func() int { return len(h.resolves) }) > before })
	layoutOnce(t, p)
	waitFor(t, "the secret to be cleared", func() bool {
		layoutOnce(t, p)
		return f.fields[3].ed.Text() == ""
	})
	f.mu.Lock()
	note := f.note
	f.mu.Unlock()
	if note != "Saved." {
		t.Errorf("note = %q", note)
	}
	h.mu.Lock()
	secret := h.submits[len(h.submits)-1]["token"]
	h.mu.Unlock()
	if secret != "s3cret" {
		t.Errorf("a secret is sent with the submit only: %v", secret)
	}
	// The same form came back: what was typed stays (the Panel kept the widget).
	waitView(t, p)
	if p.body.(*formView) != f || f.fields[0].ed.Text() != "hi bob" {
		t.Error("an unchanged form keeps its widget and what was typed")
	}
}

func (f *formView) problemText() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.problem
}

func TestFormFieldSetup(t *testing.T) {
	f := newForm(docForm(t), callbacks{})
	if f.fields[0].ed.SingleLine || f.fields[0].ed.MaxLen != 4000 {
		t.Errorf("comment: multiline, maxLength 4000 enforced while typing: %+v", f.fields[0].ed)
	}
	if f.fields[3].ed.Mask == 0 {
		t.Error("secret field must be masked")
	}
	if !f.fields[1].chk.Value || f.fields[2].choice != "normal" {
		t.Error("boolean default and enum value")
	}
	n := newForm(View{Kind: "form", Form: &Form{Fields: []FormField{field(t, "n", `{"type":"integer"}`, nil)}}}, callbacks{})
	if n.fields[0].ed.Filter == "" || !n.fields[0].ed.SingleLine || n.fields[0].ed.MaxLen != maxFieldLength {
		t.Errorf("number field: %+v", n.fields[0].ed)
	}
}

func TestTableInteractions(t *testing.T) {
	v := mustDecode(t, docTable)
	var acts [][2]string
	var cmds []string
	cb := callbacks{
		action:  func(item, a string) { acts = append(acts, [2]string{item, a}) },
		command: func(c CommandRef) { cmds = append(cmds, c.ID) },
	}
	tb := newTable(v, cb, time.UTC)
	if ids(tb.t.Rows, tb.order) != "ABC-1,ABC-10" || tb.sort == nil || !tb.sort.Descending {
		t.Fatalf("initial order: %v %+v", tb.order, tb.sort)
	}
	layoutOnce(t, tb)
	// A row's own actions replace the table's (protocol.md).
	if got := tb.rowActions(0); len(got) != 1 || got[0].ID != "close" {
		t.Errorf("row 0 actions = %+v", got)
	}
	if got := tb.rowActions(1); len(got) != 1 || got[0].ID != "assign" {
		t.Errorf("row 1 falls back to the table's = %+v", got)
	}
	if got := tb.rowActions(5); got != nil {
		t.Errorf("no such row: %+v", got)
	}
	runCommand(cb, tb.t.Rows[0].Command)
	if !slices.Equal(cmds, []string{"acme.jira.open"}) {
		t.Errorf("cmds = %v", cmds)
	}
	_ = acts
	// An empty table says so.
	empty := newTable(View{Kind: "table", Table: &Table{Columns: []Column{{ID: "a", Title: "A", Type: "text"}}}}, cb, nil)
	if d := layoutOnce(t, empty); d.Size.X == 0 {
		t.Error("empty table lays out")
	}
}

func TestChartWidgetToggleValues(t *testing.T) {
	c := newChart(mustDecode(t, docChart), false, time.UTC)
	layoutOnce(t, c)
	c.showData = true
	c.table = &chartTable{Header: []string{"x", "a"}, Rows: [][]string{{"1", "2"}}, More: 3}
	if d := layoutOnce(t, c); d.Size.X == 0 {
		t.Error("values lay out")
	}
}

func TestIconFor(t *testing.T) {
	for _, n := range []string{"files", "search", "branch", "fork", "updown", "database", "pencil", "checkbox", "ship", "cloud", "helm", "terminal", "sum", "puzzle"} {
		if ic, _, ok := IconFor(n); ic == nil || !ok {
			t.Errorf("%s: no icon", n)
		}
	}
	if _, exact, _ := IconFor("helm"); exact {
		t.Error("helm is an approximation")
	}
	if ic, exact, ok := IconFor("nonsense"); ic == nil || ok || exact {
		t.Error("an unknown name shows the puzzle, flagged")
	}
}

func TestLookColorsComeFromTheTheme(t *testing.T) {
	l := testLook()
	if l.Severity("ok") != l.C("--ok") || l.Severity("error") != l.C("--danger") || l.Severity("warning") != l.C("--warn") || l.Severity("info") != l.C("--info") || l.Severity("") != l.C("--fg-muted") {
		t.Error("severity colours")
	}
	if l.SeriesColor(0) != l.C("--accent") || l.SeriesColor(10) != l.C("--accent") || l.SeriesColor(9) != l.C("--syn-function") {
		t.Error("series colours")
	}
}

// A table with no columns (a view answering an empty table) draws without
// asking for a column width that isn't there.
func TestTableWithoutColumnsLaysOut(t *testing.T) {
	tb := newTable(View{Table: &Table{}}, callbacks{}, time.UTC)
	layoutOnce(t, tb)
}
