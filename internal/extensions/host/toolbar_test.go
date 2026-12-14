//go:build unix

package host

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The additions of contract 2 to declarative views: inline tree children and
// item styles, action styles, toolbars, banners, a tab's title, form save and
// long multiline fields, and view/action's value.

func TestCleanTreeAdditions(t *testing.T) {
	m := viewManifest(t)
	v, _ := cleanResolved(json.RawMessage(`{"kind":"tree","items":[
  {"id":"app","label":"payments","severity":"error","badge":"2 problems, and far too long a text for a badge","expanded":true,
   "tooltip":"line one\nline two\u0007\r\nline three","children":[
     {"id":"pod-1","label":"pod-1","severity":"ok","icon":"ship","badge":"Running"},
     {"id":"pod-2","label":"pod-2","severity":"purple","expanded":true},
     {"id":"app","label":"repeats its parent's id"}]},
  {"id":"lazy","label":"lazy","hasChildren":true,"expanded":true},
  {"id":"empty","label":"inline, none","hasChildren":true,"children":[]},
  {"id":"acts","label":"actions","actions":[
     {"id":"logs","label":"Logs","inline":true},{"id":"shell","label":"Shell","inline":true},
     {"id":"describe","label":"Describe","inline":true,"separator":true},{"id":"delete","label":"Delete","danger":true,"separator":true}]}]}`), "tree", false, m)
	if v.Kind != "tree" || len(v.Items) != 4 || len(v.Cut) != 0 || v.Title != "" {
		t.Fatalf("view = %+v", v)
	}
	app := v.Items[0]
	if !app.HasChildren || !app.Expanded || app.Icon != "dot" || app.Severity != "error" || len([]rune(app.Badge)) != maxBadge {
		t.Errorf("app = %+v", app)
	}
	if app.Tooltip != "line one\nline two\nline three" {
		t.Errorf("tooltip = %q", app.Tooltip)
	}
	if len(app.Children) != 2 || app.Children[0].Icon != "ship" || app.Children[0].Badge != "Running" || app.Children[1].Severity != "" || app.Children[1].Expanded {
		t.Errorf("children = %+v", app.Children)
	}
	if lazy := v.Items[1]; !lazy.HasChildren || lazy.Children != nil || !lazy.Expanded {
		t.Errorf("lazy = %+v", lazy)
	}
	if empty := v.Items[2]; empty.HasChildren || empty.Children != nil {
		t.Errorf("inline without children = %+v", empty)
	}
	want := []Action{{ID: "logs", Label: "Logs", Inline: true}, {ID: "shell", Label: "Shell", Inline: true},
		{ID: "describe", Label: "Describe", Separator: true}, {ID: "delete", Label: "Delete", Separator: true, Danger: true}}
	if got := v.Items[3].Actions; !reflect.DeepEqual(got, want) {
		t.Errorf("actions = %+v", got)
	}

	// A list has no children and no open state; its items keep the styles.
	l, _ := cleanResolved(json.RawMessage(`{"kind":"list","items":[{"id":"a","label":"A","severity":"warning","badge":"x","expanded":true,"hasChildren":true,"children":[{"id":"b","label":"B"}]}]}`), "list", false, m)
	if it := l.Items[0]; len(l.Items) != 1 || it.Children != nil || it.HasChildren || it.Expanded || it.Severity != "warning" || it.Badge != "x" {
		t.Errorf("list item = %+v", l.Items)
	}

	// A message's buttons have no styles.
	msg, _ := cleanResolved(json.RawMessage(`{"kind":"message","text":"x","actions":[{"id":"a","label":"A","danger":true,"inline":true}]}`), "tree", false, m)
	if a := msg.Actions; len(a) != 1 || a[0].Danger || a[0].Inline {
		t.Errorf("message actions = %+v", a)
	}
}

func TestCleanTreeBounds(t *testing.T) {
	m := viewManifest(t)
	// Nine levels: the eighth keeps its place but loses the ninth.
	nested := `{"id":"l9","label":"9"}`
	for i := 8; i >= 1; i-- {
		nested = fmt.Sprintf(`{"id":"l%d","label":"%d","children":[%s]}`, i, i, nested)
	}
	v, _ := cleanResolved(json.RawMessage(`{"kind":"tree","items":[`+nested+`]}`), "tree", false, m)
	depth, it := 1, v.Items[0]
	for len(it.Children) > 0 {
		depth, it = depth+1, it.Children[0]
	}
	if depth != maxDepth || it.ID != "l8" || it.HasChildren || !slices.Contains(v.Cut, "children deeper than 8 levels") {
		t.Errorf("depth %d, last %+v, cut %v", depth, it, v.Cut)
	}

	// Items at every level count towards the 5,000.
	var kids []string
	for i := 0; i < maxItems; i++ {
		kids = append(kids, fmt.Sprintf(`{"id":"k%d","label":"k"}`, i))
	}
	v, _ = cleanResolved(json.RawMessage(`{"kind":"tree","items":[{"id":"p","label":"p","children":[`+strings.Join(kids, ",")+`]},{"id":"after","label":"a"}]}`), "tree", false, m)
	if len(v.Items) != 1 || len(v.Items[0].Children) != maxItems-1 || !v.Truncated {
		t.Errorf("%d items, %d children, truncated %v", len(v.Items), len(v.Items[0].Children), v.Truncated)
	}
}

func TestCleanToolbarAndBanners(t *testing.T) {
	m := viewManifest(t)
	var options, controls []string
	for i := 0; i < maxSelectOptions+5; i++ {
		options = append(options, fmt.Sprintf(`{"value":"o%d"}`, i))
	}
	for i := 0; i < maxControls+2; i++ {
		controls = append(controls, fmt.Sprintf(`{"id":"b%d","type":"button","label":"B"}`, i))
	}
	raw := `{"kind":"tree","items":[],"title":"Ignored in a panel",
  "toolbar":[
    {"id":"ctx","type":"select","label":"Context","value":"prod","options":[{"value":"prod","label":"prod (1234)","description":"current · aws:prod"},{"value":"kind-dev"},{"value":""},{"value":"kind-dev","label":"twice"}]},
    {"id":"many","type":"select","label":"Many","options":[` + strings.Join(options, ",") + `]},
    {"id":"view","type":"choice","label":"View","value":"apps","options":[{"value":"apps","label":"Apps"},{"value":"resources","label":"Resources"}],"maxLength":3,"icon":"star"},
    {"id":"one","type":"choice","label":"Only one","options":[{"value":"x"}]},
    {"id":"ns","type":"text","label":"Namespace","value":"default\u0007","maxLength":9999,"options":[{"value":"x"}]},
    {"id":"star","type":"button","label":"Make current","icon":"star","value":"v","disabled":true},
    {"id":"f","type":"filter","label":"Filter","value":"preset"},
    {"id":"f2","type":"filter","label":"Second filter"},
    {"id":"","type":"button","label":"No id"},
    {"id":"x","type":"button","label":""},
    {"id":"ctx","type":"button","label":"Repeated"}
  ],
  "banners":[
    {"severity":"error","text":"Unauthorized\nRefresh your credentials.","actions":[{"id":"refresh","label":"Refresh","danger":true},{"id":"login","label":"Log In"},{"id":"ctx","label":"Repeats a control"},{"id":"d","label":"D"}]},
    {"text":"Refreshing…","busy":true,"severity":"weird"},
    {"text":"\u0007"},
    {"severity":"ok","text":"third"},
    {"severity":"ok","text":"fourth"}
  ]}`
	v, _ := cleanResolved(json.RawMessage(raw), "tree", false, m)
	tb := v.Toolbar
	ids := []string{}
	for _, c := range tb {
		ids = append(ids, c.ID)
	}
	if !reflect.DeepEqual(ids, []string{"ctx", "many", "view", "ns", "star", "f"}) {
		t.Fatalf("controls = %v", ids)
	}
	if c := tb[0]; c.Value != "prod" || len(c.Options) != 2 || c.Options[0].Description != "current · aws:prod" || c.Options[1].Label != "kind-dev" {
		t.Errorf("select = %+v", c)
	}
	if len(tb[1].Options) != maxSelectOptions || tb[1].Value != "" {
		t.Errorf("a long select has %d options, value %q", len(tb[1].Options), tb[1].Value)
	}
	if c := tb[2]; c.Value != "apps" || c.MaxLength != 0 || c.Icon != "" {
		t.Errorf("choice = %+v", c)
	}
	if c := tb[3]; c.Value != "default" || c.MaxLength != maxControlValue || c.Options != nil {
		t.Errorf("text = %+v", c)
	}
	if c := tb[4]; c.Icon != "star" || c.Value != "" || !c.Disabled {
		t.Errorf("button = %+v", c)
	}
	if c := tb[5]; c.Value != "" {
		t.Errorf("a filter's text is the extension's: %+v", c)
	}
	if v.Title != "" {
		t.Errorf("a panel has a title: %q", v.Title)
	}
	if len(v.Banners) != 3 {
		t.Fatalf("banners = %+v", v.Banners)
	}
	b := v.Banners[0]
	if b.Severity != "error" || b.Text != "Unauthorized\nRefresh your credentials." || len(b.Actions) != 2 || b.Actions[0].Danger || b.Actions[1].ID != "login" {
		t.Errorf("banner = %+v", b)
	}
	if b := v.Banners[1]; b.Severity != "info" || !b.Busy {
		t.Errorf("banner 2 = %+v", b)
	}
	for _, want := range []string{"options after the first 1000 of a select (5 of a choice)", "options without a value or with a repeated one",
		"choices with fewer than 2 options", "a filter in a form or a chart, or a second filter", "toolbar controls without an id or a label",
		"toolbar controls and banner actions with a repeated id", "banner actions after the first 3", "banners without text", "banners after the first 3"} {
		if !slices.Contains(v.Cut, want) {
			t.Errorf("cut lacks %q: %v", want, v.Cut)
		}
	}

	// More than 8 controls; a filter in a form; a message has no toolbar;
	// a tab has a title.
	v, _ = cleanResolved(json.RawMessage(`{"kind":"list","items":[],"toolbar":[`+strings.Join(controls, ",")+`]}`), "list", false, m)
	if len(v.Toolbar) != maxControls || !slices.Contains(v.Cut, "toolbar controls after the first 8") {
		t.Errorf("%d controls, cut %v", len(v.Toolbar), v.Cut)
	}
	v, _ = cleanResolved(json.RawMessage(`{"kind":"form","fields":[],"toolbar":[{"id":"f","type":"filter","label":"F"},{"id":"b","type":"button","label":"B"}]}`), "form", false, m)
	if len(v.Toolbar) != 1 || v.Toolbar[0].ID != "b" {
		t.Errorf("form toolbar = %+v", v.Toolbar)
	}
	v, _ = cleanResolved(json.RawMessage(`{"kind":"message","text":"x","title":"`+strings.Repeat("t", 200)+`","toolbar":[{"id":"b","type":"button","label":"B"}],"banners":[{"text":"x"}]}`), "table", true, m)
	if v.Kind != "message" || v.Toolbar != nil || v.Banners != nil || len([]rune(v.Title)) != maxTabTitle {
		t.Errorf("message = %+v", v)
	}
	v, _ = cleanResolved(json.RawMessage(`{"kind":"table","columns":[{"id":"a"}],"rows":[],"toolbar":{"bad":1}}`), "table", false, m)
	if v.Kind != "message" || !strings.Contains(v.Text, "toolbar, banners or title") {
		t.Errorf("a malformed toolbar = %+v", v)
	}
}

func TestCheckControlValue(t *testing.T) {
	sel := Control{Type: "select", Options: []Option{{Value: "a"}, {Value: "b"}}}
	text := Control{Type: "text", MaxLength: 5}
	for _, tc := range []struct {
		c     Control
		value string
		ok    bool
	}{
		{sel, "a", true}, {sel, "c", false}, {sel, "", false},
		{text, "abcde", true}, {text, "", true}, {text, "abcdef", false}, {text, "a\nb", false}, {text, "\xff", false},
		{Control{Type: "button"}, "", false}, {Control{Type: "filter"}, "x", false},
		{Control{Type: "choice", Options: []Option{{Value: "a"}}, Disabled: true}, "a", false},
	} {
		if why := checkControlValue(tc.c, tc.value); (why == "") != tc.ok {
			t.Errorf("%s %q: %q", tc.c.Type, tc.value, why)
		}
	}
}

func TestCleanFormAdditions(t *testing.T) {
	m := viewManifest(t)
	raw := json.RawMessage(`{"kind":"form","save":true,"title":"Note","fields":[
  {"id":"text","type":"string","multiline":true,"maxLength":300000},
  {"id":"short","type":"string","multiline":true,"maxLength":5000},
  {"id":"line","type":"string","maxLength":300000},
  {"id":"plain","type":"string","multiline":true}]}`)
	tab, _ := cleanResolved(raw, "form", true, m)
	if tab.Form == nil || !tab.Form.Save || tab.Title != "Note" {
		t.Fatalf("tab = %+v", tab)
	}
	for i, want := range []int{maxMultilineLength, 5000, maxFieldLength, 0} {
		if got := tab.Form.Fields[i].Property.MaxLength; got != want {
			t.Errorf("field %s: maxLength %d, want %d", tab.Form.Fields[i].Property.Key, got, want)
		}
	}
	if panel, _ := cleanResolved(raw, "form", false, m); panel.Form.Save || panel.Title != "" {
		t.Errorf("a panel's form saves on the shortcut or has a title: %+v", panel)
	}
}

func TestViewControlOfAnExtension(t *testing.T) {
	f := setup(t, nil)
	ctx := context.Background()
	control := func(key, id, value string) error {
		view := "test.ext.table"
		if key != "" {
			view = "test.ext.tab"
		}
		return f.h.ViewControl(ctx, "test.ext", view, key, id, value)
	}

	// Nothing drawn yet: nothing to check a value against.
	if err := control("", "scope", "a"); err == nil || !strings.Contains(err.Error(), "refresh") {
		t.Errorf("a value before the toolbar was drawn: %v", err)
	}
	v, err := f.h.ResolveView(ctx, "test.ext", "test.ext.table", "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Toolbar) != 5 || v.Toolbar[1].Value != "" || v.Toolbar[2].Value != "abcd…" || v.Toolbar[3].Icon != "" || v.Title != "" {
		t.Errorf("toolbar %+v, title %q", v.Toolbar, v.Title)
	}
	if len(v.Banners) != 1 || v.Banners[0].Severity != "info" || v.Banners[0].Text != "Signed out.\nSign in again." || len(v.Banners[0].Actions) != 1 {
		t.Errorf("banners = %+v", v.Banners)
	}
	if len(v.Cut) == 0 {
		t.Error("nothing reported cut")
	}

	// Values Flint refuses never reach the extension.
	for _, bad := range [][2]string{{"scope", "c"}, {"mode", "z"}, {"q", "too long"}, {"go", ""}, {"filter", "x"}, {"nope", "a"}} {
		if err := control("", bad[0], bad[1]); err == nil {
			t.Errorf("%s = %q accepted", bad[0], bad[1])
		}
	}
	if strings.Contains(f.log(t), `"value"`) {
		t.Errorf("a refused value was sent:\n%s", f.log(t))
	}
	if err := control("", "scope", "a"); err != nil {
		t.Fatal(err)
	}
	if err := control("", "q", "ok"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "view/action with values", func() bool {
		log := f.log(t)
		return strings.Contains(log, `view/action {"action":"scope","item":"","value":"a","view":"test.ext.table"}`) &&
			strings.Contains(log, `view/action {"action":"q","item":"","value":"ok","view":"test.ext.table"}`)
	})

	// A tab: its own toolbar, its title from the answer.
	tab, err := f.h.ResolveView(ctx, "test.ext", "test.ext.tab", "board", nil, "")
	if err != nil || tab.Title != "Tab board[31m" {
		t.Fatalf("tab = %+v, %v", tab, err)
	}
	if err := control("board", "mode", "y"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the tab's value", func() bool {
		return strings.Contains(f.log(t), `view/action {"action":"mode","item":"","key":"board","value":"y","view":"test.ext.tab"}`)
	})
	if err := control("other", "mode", "y"); err == nil {
		t.Error("a value for a tab that was never drawn")
	}
}
