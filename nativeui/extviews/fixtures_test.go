package extviews

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"sync"
	"testing"
	"time"

	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/internal/extensions/manifest"
	"flint/nativeui/theme"
)

// The fixtures are the examples of site/extensions/protocol.md, section
// "view/resolve" (tree, message) and its subsections "Table views", "Form
// views" and "Chart views". protocol.md describes what an extension sends
// (cells as an object by column id, chart points as [x, y]); the widgets draw
// what Flint's host makes of it (host.View: cells in column order, chart
// dates in milliseconds, form fields as schema properties). The tree and
// message examples are identical in both; the others were converted by hand
// following internal/extensions/host/richviews.go (cleanTable, cleanChart,
// cleanField), and the form's properties are made by manifest.ParseProperty,
// the parser the host uses.

// docTree is the tree of "view/resolve".
const docTree = `{ "kind": "tree", "items": [{
  "id": "ABC-1", "label": "Fix login", "description": "In progress", "tooltip": "ABC-1 · Fix login",
  "icon": "checkbox", "hasChildren": false,
  "actions": [{ "id": "open", "label": "Open in Browser" }],
  "command": { "id": "acme.jira.open", "args": { "key": "ABC-1" } }
}] }`

// docTreeRich is the tree of "view/resolve" in contract 2: severity, badge,
// expanded, tooltip with a line break, inline children and styled actions.
const docTreeRich = `{ "kind": "tree", "items": [{
  "id": "payments", "label": "payments", "description": "3 workloads", "tooltip": "payments\nCrashLoopBackOff: api-7d9f",
  "severity": "error", "badge": "1 problem", "expanded": true,
  "actions": [{ "id": "logs", "label": "Logs", "inline": true }, { "id": "restart", "label": "Restart", "separator": true, "danger": true }],
  "children": [
    { "id": "payments/api", "label": "api", "icon": "ship", "severity": "warning", "badge": "1/2", "hasChildren": true },
    { "id": "payments/worker", "label": "worker", "icon": "ship", "severity": "ok", "badge": "2/2",
      "command": { "id": "acme.kube.describe", "args": { "name": "worker" } } }
  ]
}] }`

// docToolbar is the toolbar example of "Toolbar" with its tree's items.
const docToolbar = `{ "kind": "tree",
  "toolbar": [
    { "id": "context", "type": "select", "label": "Context", "value": "prod",
      "options": [{ "value": "prod", "label": "prod (1234)", "description": "current · aws:prod" }, { "value": "kind-dev", "label": "kind-dev" }] },
    { "id": "view", "type": "choice", "label": "View", "value": "apps",
      "options": [{ "value": "apps", "label": "Apps" }, { "value": "resources", "label": "Resources" }] },
    { "id": "namespace", "type": "text", "label": "Namespace", "value": "default", "maxLength": 63 },
    { "id": "terminal", "type": "button", "label": "Terminal in this context", "icon": "terminal" },
    { "id": "filter", "type": "filter", "label": "Filter" }
  ],
  "banners": [
    { "severity": "error", "text": "You must be logged in to the server (Unauthorized)", "actions": [{ "id": "aws-refresh", "label": "Refresh AWS credentials" }] },
    { "severity": "info", "text": "Loading pods…", "busy": true }
  ],
  "items": [{ "id": "api", "label": "api" }, { "id": "worker", "label": "worker" }, { "id": "db", "label": "database" }] }`

// docMessage is the message of "view/resolve".
const docMessage = `{ "kind": "message", "text": "Sign in to Jira first.", "actions": [{ "id": "signin", "label": "Sign In" }] }`

// docTable is "Table views"' example as the host answers it: its four
// columns and its row, with the cells in the columns' order, and a second row
// with missing values.
const docTable = `{ "kind": "table",
  "table": {
    "columns": [{ "id": "key", "title": "Key", "type": "text", "align": "start" },
                { "id": "points", "title": "Points", "type": "number", "align": "end" },
                { "id": "updated", "title": "Updated", "type": "date", "align": "start" },
                { "id": "status", "title": "Status", "type": "badge", "align": "start", "badges": { "Done": "ok", "Blocked": "error" } }],
    "rows": [{ "id": "ABC-1", "cells": ["ABC-1", 3, "2026-11-01T09:30:00Z", "Done"],
               "command": { "id": "acme.jira.open", "args": { "key": "ABC-1" } },
               "actions": [{ "id": "close", "label": "Close Issue" }] },
             { "id": "ABC-10", "cells": ["ABC-10", null, null, "Blocked"] }],
    "sort": { "column": "updated", "descending": true },
    "actions": [{ "id": "assign", "label": "Assign to Me" }] } }`

// docChart is "Chart views"' example as the host answers it: the dates
// "2026-10-01" and "2026-10-08" are milliseconds since 1970 UTC.
const docChart = `{ "kind": "chart", "chart": { "type": "line", "title": "Open issues",
  "x": { "type": "date", "label": "Week" }, "y": { "label": "Issues", "min": 0 },
  "series": [{ "id": "open", "label": "Open", "points": [{"x": 1790812800000, "y": 14}, {"x": 1791417600000, "y": 11}] },
             { "id": "blocked", "label": "Blocked", "points": [{"x": 1790812800000, "y": 2}, {"x": 1791417600000, "y": 3}] }] } }`

// docFormFields are the fields of "Form views"' example: the settings-schema
// keywords go to manifest.ParseProperty, the rest are the form's own.
var docFormFields = []struct {
	id, schema                  string
	multiline, secret, required bool
	value                       any
}{
	{id: "comment", schema: `{"type":"string","title":"Comment","maxLength":4000}`, multiline: true, required: true},
	{id: "notify", schema: `{"type":"boolean","title":"Notify watchers","default":true}`},
	{id: "priority", schema: `{"type":"string","enum":["low","normal","high"]}`, value: "normal"},
	{id: "token", schema: `{"type":"string","title":"API token"}`, secret: true},
}

// docForm builds the example form.
func docForm(t testing.TB) View {
	t.Helper()
	f := &Form{ID: "comment", Description: "Add a comment to ABC-1.", Submit: "Add Comment"}
	for _, d := range docFormFields {
		p, err := manifest.ParseProperty(d.id, []byte(d.schema))
		if err != nil {
			t.Fatalf("%s: %v", d.id, err)
		}
		fd := FormField{Property: p, Value: p.Default, Multiline: d.multiline, Secret: d.secret, Required: d.required}
		if d.value != nil {
			fd.Value = d.value
		}
		f.Fields = append(f.Fields, fd)
	}
	return View{Kind: "form", Form: f}
}

func mustDecode(t testing.TB, s string) View {
	t.Helper()
	v, err := Decode([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// ---- a fake host ----

type fakeHost struct {
	mu       sync.Mutex
	views    map[string]View // by parent; "" is the root
	err      error           // the root's error, when set
	resolves []string
	actions  [][2]string
	controls [][3]string // control, value (view, key are the panel's)
	ctlErr   error
	commands []string
	submits  []map[string]any
	result   FormResult
	visible  []bool
}

func (h *fakeHost) ResolveView(ctx context.Context, view, key string, data json.RawMessage, parent string) (View, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.resolves = append(h.resolves, parent)
	if parent == "" && h.err != nil {
		return View{}, h.err
	}
	return h.views[parent], nil
}

func (h *fakeHost) ViewAction(ctx context.Context, view, key, item, action string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.actions = append(h.actions, [2]string{item, action})
	return nil
}

func (h *fakeHost) ViewControl(ctx context.Context, view, key, control, value string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.controls = append(h.controls, [3]string{control, value, key})
	return h.ctlErr
}

func (h *fakeHost) Execute(ctx context.Context, command string, args json.RawMessage) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.commands = append(h.commands, command+" "+string(args))
	return nil
}

func (h *fakeHost) SubmitForm(ctx context.Context, view, key string, values map[string]any) (FormResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.submits = append(h.submits, values)
	return h.result, nil
}

func (h *fakeHost) SetViewVisible(view, key string, visible bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.visible = append(h.visible, visible)
	return nil
}

func (h *fakeHost) count(f func() int) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return f()
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// ---- a window-less layout context ----

// testTheme is a theme built from a literal (the theme package's palettes
// are not used here).
func testTheme() *theme.Theme {
	vars := map[string]color.NRGBA{}
	for i, n := range []string{"--bg", "--bg-sidebar", "--bg-editor", "--bg-raised", "--bg-hover", "--bg-active", "--border",
		"--fg", "--fg-muted", "--fg-faint", "--accent", "--accent-dim", "--accent-fg", "--danger", "--warn", "--info", "--ok",
		"--selection", "--syn-keyword", "--syn-string", "--syn-number", "--syn-type", "--syn-function"} {
		vars[n] = color.NRGBA{R: uint8(20 + i*9), G: uint8(30 + i*7), B: uint8(40 + i*5), A: 255}
	}
	return &theme.Theme{Dark: true, Vars: vars, UISize: 13}
}

func testLook() *Look {
	return NewLook(testTheme(), text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection())))
}

func testGtx(ops *op.Ops) layout.Context {
	return layout.Context{
		Ops:         ops,
		Now:         time.Now(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Source:      input.Source{},
		Constraints: layout.Exact(image.Pt(900, 600)),
	}
}
