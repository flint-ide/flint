package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

var fakeResolves atomic.Int32

// fakeLenses is the part of the fake server (runFakeServer) for code lenses.
func fakeLenses(method string, params json.RawMessage) (any, error) {
	lens := func(line int, rest string) string {
		return fmt.Sprintf(`{"range":{"start":{"line":%d,"character":5},"end":{"line":%d,"character":8}},%s}`, line, line, rest)
	}
	if method == "codeLens/resolve" {
		n := fakeResolves.Add(1)
		var p struct {
			Data json.RawMessage `json:"data"`
		}
		_ = json.Unmarshal(params, &p)
		if string(p.Data) == `"broken"` {
			return nil, fmt.Errorf("can't resolve")
		}
		return json.RawMessage(lens(3, fmt.Sprintf(`"command":{"title":"resolved %d","command":""}`, n))), nil
	}
	var p struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	_ = json.Unmarshal(params, &p)
	command := func(title, name, args string) string {
		return fmt.Sprintf(`"command":{"title":%q,"command":%q,"arguments":%s}`, title, name, args)
	}
	here := `"` + p.TextDocument.URI + `"`
	at := `{"line":0,"character":0}`
	place := `{"uri":` + here + `,"range":{"start":{"line":0,"character":1},"end":{"line":0,"character":3}}}`
	return json.RawMessage(`[` + strings.Join([]string{
		lens(0, command("run\n it", "fake.edit", `[`+here+`]`)),
		lens(0, command("later", "fake.later", `[]`)),
		lens(1, command("fail", "fake.fail", `[]`)),
		lens(1, command("▶ Run", "editor.runSingle", `[]`)),
		lens(2, command("1 reference", "editor.action.showReferences", `[`+here+`,`+at+`,[`+place+`]]`)),
		lens(2, command("0 references", "editor.action.showReferences", `[`+here+`,`+at+`,[]]`)),
		lens(2, command(strings.Repeat("é", 100), "", `null`)),
		lens(3, `"data":"broken"`),
		lens(3, `"data":1`),
		lens(50, `"data":2`),
		`{"command":{"title":"nowhere","command":""}}`,
	}, ",") + `]`), nil
}

// fakeLensCommand runs the commands above that are not an edit (runFakeServer
// has that one).
func fakeLensCommand(c *conn, params json.RawMessage) (done bool, err error) {
	var p struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(params, &p)
	say := func(kind int, text string) {
		_ = c.Notify("window/showMessage", map[string]any{"type": kind, "message": text})
	}
	switch p.Command {
	case "fake.later":
		go func() {
			// After the answer: a request of its own makes sure of the order.
			_ = c.Call(context.Background(), "workspace/workspaceFolders", nil, nil)
			say(4, "a log line")
			say(3, "completed")
			say(3, "news of its own")
		}()
		return true, nil
	case "fake.fail":
		say(1, "failed")
		return true, fmt.Errorf("exit status 1")
	}
	return false, nil
}

func TestCodeLenses(t *testing.T) {
	m, _, path := fakeManager(t, "full")
	ctx := testCtx(t)
	ask := func(rng Range) []CodeLens {
		t.Helper()
		got, ok, err := m.CodeLenses(ctx, path, rng)
		if err != nil || !ok {
			t.Fatalf("lenses = %+v, %v, %v", got, ok, err)
		}
		return got
	}
	type shown struct {
		line          int
		title, action string
		id            bool
	}
	var got []shown
	for _, l := range ask(r(0, 0, 3, 0)) {
		got = append(got, shown{l.Position.Line, l.Title, l.Action, l.ID != 0})
	}
	// The editor's own "Run" command is left out, and so is what can't be resolved.
	want := []shown{
		{0, "run it", LensRun, true}, {0, "later", LensRun, true}, {1, "fail", LensRun, true},
		{2, "1 reference", LensUsages, true}, {2, "0 references", "", false},
		{2, strings.Repeat("é", maxLensTitle-1) + "…", "", false}, {3, "resolved 2", "", false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lenses = %+v\nwant %+v", got, want)
	}
	// Resolved once per text: the line that wasn't visible now, the others not again.
	if got := ask(r(3, 0, 50, 0)); len(got) != 2 || got[0].Title != "resolved 2" || got[1].Title != "resolved 3" {
		t.Errorf("scrolled = %+v", got)
	}
	m.Change(path, "newer\n")
	if got := ask(r(50, 0, 50, 0)); len(got) != 1 || got[0].Title != "resolved 4" {
		t.Errorf("edited = %+v", got)
	}
}

// lensTitled asks for the lenses and returns the id of one.
func lensTitled(t *testing.T, m *Manager, path, title string) int {
	t.Helper()
	lenses, _, err := m.CodeLenses(testCtx(t), path, r(0, 0, 2, 0))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lenses {
		if l.Title == title {
			return l.ID
		}
	}
	t.Fatalf("no lens %q in %+v", title, lenses)
	return 0
}

func TestRunCodeLens(t *testing.T) {
	var mu sync.Mutex
	var messages []Message
	m, _, path := fakeManager(t, "full", func(m *Manager) {
		m.OnMessage = func(msg Message) { mu.Lock(); messages = append(messages, msg); mu.Unlock() }
		m.OnApplyEdit = func(WorkspaceEdit) { t.Error("an edit of a lens was pushed to the UI") }
	})
	ctx := testCtx(t)

	edited, err := m.RunCodeLens(ctx, path, lensTitled(t, m, path, "run it"))
	if err != nil || edited.Running || len(edited.Edit.Files) != 1 || edited.Edit.Files[0].Edits[0].NewText != "cmd" {
		t.Errorf("edit = %+v, %v", edited, err)
	}

	// The error of the request says it, not the message before it.
	if _, err := m.RunCodeLens(ctx, path, lensTitled(t, m, path, "fail")); err == nil || !strings.Contains(err.Error(), "fail: exit status 1") {
		t.Errorf("err = %v", err)
	}

	if _, err := m.RunCodeLens(ctx, path, lensTitled(t, m, path, "later")); err != nil {
		t.Fatal(err)
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(messages) }
	waitFor(t, func() bool { return count() > 0 })
	if _, err := m.Hover(ctx, path, Position{}); err != nil { // everything before it has arrived
		t.Fatal(err)
	}
	mu.Lock()
	if want := []Message{{Title: "later", Text: "completed"}}; !reflect.DeepEqual(messages, want) {
		t.Errorf("messages = %+v, want %+v", messages, want)
	}
	mu.Unlock()

	id := lensTitled(t, m, path, "run it")
	lensTitled(t, m, path, "run it")
	if _, err := m.RunCodeLens(ctx, path, id); err == nil || !strings.Contains(err.Error(), "out of date") {
		t.Errorf("a lens of the list before: %v", err)
	}
}

// A message can come before the request's answer or after it.
func TestLensMessages(t *testing.T) {
	var got []Message
	s := &server{hooks: serverHooks{message: func(m Message) { got = append(got, m) }}}
	say := func(text string) { s.message(mustJSON(map[string]any{"type": 1, "message": text})) }

	say("nobody asked")
	finish := s.startLens("one")
	say("early")
	if said, running := finish(false); said == nil || said.Text != "early" || !said.Error || running || len(got) != 0 {
		t.Errorf("early: %+v, %v, %+v", said, running, got)
	}
	say("too late")
	if said, running := s.startLens("two")(false); said != nil || !running {
		t.Errorf("no message yet: %+v, %v", said, running)
	}
	say(strings.Repeat("x", 2*maxMessageText))
	say("more")
	if len(got) != 1 || got[0].Title != "two" || len(got[0].Text) != maxMessageText {
		t.Errorf("messages = %+v", got)
	}
	if _, running := s.startLens("three")(true); running {
		t.Error("an answer that said it all still waits for a message")
	}
	say("more")
	if len(got) != 1 {
		t.Errorf("messages = %+v", got)
	}
}

func TestCodeLensUsages(t *testing.T) {
	m, _, path := fakeManager(t, "full")
	m.Change(path, "func used()\n")
	places, err := m.CodeLensUsages(path, lensTitled(t, m, path, "1 reference"))
	if err != nil || len(places) != 1 || places[0].Path != path || places[0].Preview != "func used()" {
		t.Errorf("places = %+v, %v", places, err)
	}
	if places, err := m.CodeLensUsages(path, 0); err == nil || places == nil {
		t.Errorf("no such lens: %+v, %v", places, err)
	}
}

// Restricted Mode: a lens is shown, but its command can run the project's code.
func TestRunCodeLensNeedsTrust(t *testing.T) {
	var untrusted atomic.Value // the folder that isn't trusted
	untrusted.Store("")
	m, root, path := fakeManager(t, "full", func(m *Manager) {
		m.Trusted = func(root string) bool { return root != untrusted.Load() }
	})
	id := lensTitled(t, m, path, "run it")
	untrusted.Store(root)
	res, err := m.RunCodeLens(testCtx(t), path, id)
	if err == nil || !strings.Contains(err.Error(), "Restricted Mode") || len(res.Edit.Files) != 0 {
		t.Errorf("ran in an untrusted folder: %+v, %v", res, err)
	}
	untrusted.Store("")
	if _, err := m.RunCodeLens(testCtx(t), path, id); err != nil {
		t.Errorf("trusted: %v", err)
	}
}
