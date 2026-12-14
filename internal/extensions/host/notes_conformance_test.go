//go:build unix

package host

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The conformance test of the declarative views example
// (examples/extensions/notes): built from source, installed like a user
// would, and driven through what contract 2 added to views: a list with a
// toolbar (a button and a filter) and styled actions, a form tab with a
// title, save and a 256 KiB text field, view/refresh and window/openTab.

func buildNotesExample(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	src, err := filepath.Abs("../../../examples/extensions/notes")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmd := exec.Command("go", "build", "-o", filepath.Join(dir, "notes"), ".")
	cmd.Dir = src
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the example: %v\n%s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(src, "flint-extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "flint-extension.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestNotesExampleExtension(t *testing.T) {
	src := buildNotesExample(t)
	app := &fakeApp{trusted: map[string]bool{}, confirm: true, disabled: map[string]bool{}, settings: map[string]json.RawMessage{}}
	h := New(Options{Dir: filepath.Join(t.TempDir(), "extensions"), App: app, Environ: MinimalEnv, StopTimeout: time.Second})
	defer h.Close()
	info, err := h.Install(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Panels) != 1 || info.Panels[0].View != "list" || len(info.TabViews) != 1 || info.TabViews[0].View != "form" || !info.TabViews[0].Restore {
		t.Fatalf("installed: %+v", info)
	}
	const id, list, note = "example.notes", "example.notes.list", "example.notes.note"
	ctx := context.Background()

	// The list: a New button and a filter above one item per note; a click
	// runs the open command, Delete is a danger entry after a separator.
	v, err := h.ResolveView(ctx, id, list, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind != "list" || len(v.Items) != 1 || v.Items[0].Label != "Welcome" || len(v.Cut) != 0 || v.Truncated {
		t.Fatalf("list = %+v", v)
	}
	if tb := v.Toolbar; len(tb) != 2 || tb[0].ID != "new" || tb[0].Type != "button" || tb[0].Icon != "plus" || tb[1].Type != "filter" {
		t.Errorf("toolbar = %+v", tb)
	}
	it := v.Items[0]
	if it.Command == nil || it.Command.ID != "example.notes.open" || !strings.Contains(it.Tooltip, "\n") {
		t.Errorf("item = %+v", it)
	}
	if a := it.Actions; len(a) != 2 || !a[1].Danger || !a[1].Separator || a[0].Danger {
		t.Errorf("actions = %+v", a)
	}

	// The toolbar's button: a new note's tab opens and the list is told to refresh.
	if err := h.ViewAction(ctx, id, list, "", "", "new"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the new note's tab", func() bool { return len(app.eventsLike(EventOpenTab)) > 0 })
	if tab := app.eventsLike(EventOpenTab)[0]; !strings.Contains(tab, `"view":"example.notes.note"`) || !strings.Contains(tab, `"key":"2"`) {
		t.Errorf("open tab = %s", tab)
	}
	waitFor(t, "the list's refresh", func() bool { return len(app.eventsLike(EventRefresh)) > 0 })
	// A button has no value: Flint refuses to send one.
	if err := h.ViewControl(ctx, id, list, "", "new", "x"); err == nil || !strings.Contains(err.Error(), "has no value") {
		t.Errorf("a value for a button: %v", err)
	}

	// The note's tab: a form with the note's title as the tab's, Save on
	// the shortcut, and a text field longer than a setting holds.
	f, err := h.ResolveView(ctx, id, note, "1", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if f.Kind != "form" || f.Form == nil || f.Title != "Welcome" || !f.Form.Save || len(f.Form.Fields) != 2 {
		t.Fatalf("note = %+v", f)
	}
	if text := f.Form.Fields[1]; !text.Multiline || text.Property.MaxLength != maxMultilineLength {
		t.Errorf("text field = %+v", text)
	}
	long := strings.Repeat("x", 100_000) + "\nend"
	values, _ := json.Marshal(map[string]string{"title": "Renamed", "text": long})
	res, err := h.SubmitForm(ctx, id, note, "1", values)
	if err != nil || len(res.Errors) != 0 || res.Error != "" || res.Message != "Saved." {
		t.Fatalf("save = %+v, %v", res, err)
	}
	f, _ = h.ResolveView(ctx, id, note, "1", nil, "")
	if f.Title != "Renamed" || f.Form.Fields[1].Value != long {
		t.Errorf("after the save: title %q, %d characters", f.Title, len(f.Form.Fields[1].Value.(string)))
	}
	// Flint's own check of the 256 KiB: a longer text never reaches the extension.
	tooLong, _ := json.Marshal(map[string]string{"title": "T", "text": strings.Repeat("y", maxMultilineLength+1)})
	if res, err := h.SubmitForm(ctx, id, note, "1", tooLong); err != nil || res.Errors["text"] == "" {
		t.Errorf("a text over the limit: %+v, %v", res, err)
	}

	// A tab of a note that is gone (a restored tab after a restart) is a message.
	gone, err := h.ResolveView(ctx, id, note, "99", nil, "")
	if err != nil || gone.Kind != "message" {
		t.Errorf("a gone note = %+v, %v", gone, err)
	}

	// Delete asks first (this fake app answers Cancel): the note stays.
	if err := h.ViewAction(ctx, id, list, "", "1", "delete"); err != nil {
		t.Fatal(err)
	}
	if v, _ := h.ResolveView(ctx, id, list, "", nil, ""); len(v.Items) != 2 || v.Items[0].Label != "Renamed" {
		t.Errorf("list after a cancelled delete = %+v", v.Items)
	}

	// The palette command without a note says what to do; with one it opens it.
	if err := h.Execute(ctx, id, "example.notes.open", nil); err == nil || !strings.Contains(err.Error(), "Notes panel") {
		t.Errorf("open without a note: %v", err)
	}
	if err := h.Execute(ctx, id, "example.notes.open", json.RawMessage(`{"id":"1"}`)); err != nil {
		t.Fatal(err)
	}

	// Showing a tab is reported to the process (and keeps it from idling).
	if err := h.SetViewVisible(id, note, "2", true); err != nil {
		t.Error(err)
	}
	if err := h.SetViewVisible(id, "example.notes.nope", "", true); err == nil {
		t.Error("visibility of an undeclared view accepted")
	}
}
