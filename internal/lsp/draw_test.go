package lsp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Lines with a meaning to the fake server when a request's range starts there.
const (
	fakeSlowLine     = 90 // answers only after the request was cancelled
	fakeModifiedLine = 91 // says "content modified" to the first request
)

var fakeState struct {
	cancelled atomic.Int32
	modified  atomic.Bool
}

// fakeDrawing is the part of the fake server (runFakeServer) that answers
// what the editor draws by itself.
func fakeDrawing(c *conn, method string, params json.RawMessage) (any, error) {
	raw := func(s string) (any, error) { return json.RawMessage(s), nil }
	var p struct {
		Range Range `json:"range"`
	}
	_ = json.Unmarshal(params, &p)
	switch method {
	case "$/cancelRequest":
		fakeState.cancelled.Add(1)
	case "textDocument/inlayHint":
		switch p.Range.Start.Line {
		case fakeSlowLine:
			for fakeState.cancelled.Load() == 0 {
				time.Sleep(5 * time.Millisecond)
			}
		case fakeModifiedLine:
			if !fakeState.modified.Swap(true) {
				return nil, &RPCError{Code: codeContentModified, Message: "content modified"}
			}
		}
		return raw(`[
			{"position":{"line":0,"character":4},"label":"count:","paddingRight":true,"data":7},
			{"position":{"line":1,"character":2},"label":[{"value":": "},{"value":"Map<\n  K, V>","tooltip":"a map"}],"paddingLeft":true},
			{"position":{"line":1,"character":3},"label":"` + strings.Repeat("é", 60) + `"},
			{"position":{"line":1,"character":4},"label":""},
			{"label":"no position"}]`)
	case "inlayHint/resolve":
		return raw(`{"position":{"line":0,"character":4},"label":"count:","tooltip":{"kind":"markdown","value":"how many"}}`)
	}
	return nil, nil
}

// registerDynamically offers inlay hints only after the first document was
// opened, and takes them back when it changes.
func registerDynamically(c *conn, method string) {
	if method == "textDocument/didOpen" {
		_ = c.Call(context.Background(), "client/registerCapability", json.RawMessage(`{"registrations":[
			{"id":"other","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[]}},
			{"id":"hints","method":"textDocument/inlayHint","registerOptions":{"resolveProvider":true}}]}`), nil)
		return
	}
	_ = c.Call(context.Background(), "client/unregisterCapability", json.RawMessage(`{"unregisterations":[{"id":"hints","method":"textDocument/inlayHint"}]}`), nil)
}

func TestInlayHints(t *testing.T) {
	m, _, path := fakeManager(t, "full")
	ctx := testCtx(t)
	hints, ok, err := m.InlayHints(ctx, path, r(0, 0, 2, 0))
	if err != nil || !ok || len(hints) != 3 {
		t.Fatalf("hints = %+v, %v, %v", hints, ok, err)
	}
	if h := hints[0]; h.ID == 0 || h.Label != "count:" || !h.PadRight || h.PadLeft || h.Position.Character != 4 {
		t.Errorf("hint to resolve = %+v", h)
	}
	// Label parts become one line, and a tooltip that is there needs no request.
	if h := hints[1]; h.ID != 0 || h.Label != ": Map< K, V>" || h.Tooltip != "a map" || !h.PadLeft {
		t.Errorf("hint of parts = %+v", h)
	}
	if h := hints[2]; h.Label != strings.Repeat("é", maxHintLabel-1)+"…" || h.Tooltip != strings.Repeat("é", 60) || h.ID != 0 {
		t.Errorf("long hint = %+v", h)
	}

	if tip, err := m.InlayHintTooltip(ctx, path, hints[0].ID); err != nil || tip != "how many" {
		t.Errorf("tooltip = %q, %v", tip, err)
	}
	if _, _, err := m.InlayHints(ctx, path, r(0, 0, 2, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InlayHintTooltip(ctx, path, hints[0].ID); err == nil {
		t.Error("a hint of the list before resolved")
	}
	// Hints and code actions keep their objects apart.
	actions, err := m.CodeActions(ctx, path, r(0, 0, 0, 0), nil)
	if err != nil || len(actions) == 0 {
		t.Fatalf("actions = %+v, %v", actions, err)
	}
	if _, err := m.InlayHintTooltip(ctx, path, actions[0].ID); err == nil {
		t.Error("a code action's id resolved as a hint")
	}
}

// A server that drops a request because its content just changed is asked again.
func TestDrawAsksAgainAfterContentModified(t *testing.T) {
	m, _, path := fakeManager(t, "full")
	hints, ok, err := m.InlayHints(testCtx(t), path, r(fakeModifiedLine, 0, 99, 0))
	if err != nil || !ok || len(hints) != 3 {
		t.Fatalf("hints = %+v, %v, %v", hints, ok, err)
	}
}

// What the editor draws is asked for all the time: a request whose answer
// nobody wants any more must not keep the server (or the caller) busy.
func TestDrawIsCancelled(t *testing.T) {
	for name, stop := range map[string]func(m *Manager, path string){
		"by an edit":         func(m *Manager, path string) { m.Change(path, "newer text\n") },
		"by closing":         func(m *Manager, path string) { m.Close(path) },
		"by opening again":   func(m *Manager, path string) { m.Open("/", path, "again\n") },
		"by a newer request": func(m *Manager, path string) { _, _, _ = m.InlayHints(context.Background(), path, r(0, 0, 1, 0)) },
	} {
		t.Run(name, func(t *testing.T) {
			m, _, path := fakeManager(t, "full")
			ctx := testCtx(t)
			if _, _, err := m.InlayHints(ctx, path, r(0, 0, 1, 0)); err != nil { // the server is up
				t.Fatal(err)
			}
			type answer struct {
				ok  bool
				err error
			}
			done := make(chan answer, 1)
			go func() {
				_, ok, err := m.InlayHints(ctx, path, r(fakeSlowLine, 0, 99, 0))
				done <- answer{ok, err}
			}()
			waitFor(t, func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				return m.docs[path] != nil && m.docs[path].drawing[KindInlayHints] != nil
			})
			stop(m, path)
			select {
			case a := <-done:
				if a.ok || a.err != nil {
					t.Errorf("cancelled request = %+v", a)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("still waiting for the server")
			}
		})
	}
}

// No server, or one without the feature, is nothing to report on every scroll.
func TestDrawWithoutAnswer(t *testing.T) {
	ctx := testCtx(t)
	m, _, path := fakeManager(t, "bare")
	if _, ok, err := m.InlayHints(ctx, path, r(0, 0, 1, 0)); ok || err != nil {
		t.Errorf("a server without hints: %v, %v", ok, err)
	}
	if _, ok, err := m.InlayHints(ctx, "/not/open.go", r(0, 0, 1, 0)); ok || err != nil {
		t.Errorf("a closed file: %v, %v", ok, err)
	}
	m.lookPath = func(string) (string, error) { return "", errNotFound }
	m.Open("/other", "/other/main.go", "package main\n")
	if _, ok, err := m.InlayHints(ctx, "/other/main.go", r(0, 0, 1, 0)); ok || err != nil {
		t.Errorf("no server installed: %v, %v", ok, err)
	}
}

func TestDynamicRegistration(t *testing.T) {
	var mu sync.Mutex
	var got []Refresh
	m, root, path := fakeManager(t, "dynamic", func(m *Manager) {
		m.OnRefresh = func(r Refresh) { mu.Lock(); got = append(got, r); mu.Unlock() }
	})
	ctx := testCtx(t)
	refreshes := func(n int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == n }
	}

	waitFor(t, refreshes(1))
	if want := (Refresh{Language: "go", Root: root, Kind: KindInlayHints}); got[0] != want {
		t.Errorf("refresh = %+v, want %+v", got[0], want)
	}
	hints, ok, err := m.InlayHints(ctx, path, r(0, 0, 1, 0))
	if err != nil || !ok || hints[0].ID == 0 {
		t.Fatalf("registered hints = %+v, %v, %v", hints, ok, err)
	}
	m.Change(path, "changed\n") // the fake takes the capability back
	waitFor(t, refreshes(2))
	if _, ok, err := m.InlayHints(ctx, path, r(0, 0, 1, 0)); ok || err != nil {
		t.Errorf("after unregistering: %v, %v", ok, err)
	}
}

func TestCapabilities(t *testing.T) {
	s := &server{
		caps: map[string]json.RawMessage{
			"a": json.RawMessage(`true`), "b": json.RawMessage(`false`), "c": json.RawMessage(`null`), "d": json.RawMessage(`{}`),
			"e": json.RawMessage(`{"yes":true,"no":false,"options":{"delta":true},"none":null}`),
		},
		registered: map[string]registration{"1": {capability: "b", options: json.RawMessage(`{"yes":true}`)}},
	}
	for name, want := range map[string]bool{"a": true, "b": true, "c": false, "d": true, "e": true, "missing": false} {
		if s.can(name) != want {
			t.Errorf("can(%s) = %v", name, !want)
		}
	}
	for field, want := range map[string]bool{"yes": true, "no": false, "options": true, "none": false, "missing": false} {
		if s.canSub("e", field) != want {
			t.Errorf("canSub(e, %s) = %v", field, !want)
		}
	}
	if !s.canSub("b", "yes") || s.canSub("a", "yes") {
		t.Error("options of a registered capability")
	}
}

func TestServerSettings(t *testing.T) {
	for _, tt := range []struct {
		language, section string
		want              any
	}{
		{"go", "gopls", goSettings["gopls"]},
		{"typescript", "", map[string]any{"typescript": tsSettings, "javascript": tsSettings}},
		{"typescript", "typescript.inlayHints.parameterTypes.enabled", true},
		{"typescript", "formattingOptions", nil},
		{"typescript", "typescript.inlayHints.parameterTypes.enabled.more", nil},
		{"python", "python.analysis", nil},
		{"python", "", nil},
	} {
		s := &server{language: tt.language}
		answer, err := s.handle("workspace/configuration", mustJSON(map[string]any{"items": []map[string]any{{"section": tt.section}}}))
		if err != nil {
			t.Fatal(err)
		}
		if got := answer.([]any); len(got) != 1 || !reflect.DeepEqual(got[0], tt.want) {
			t.Errorf("%s %q = %v, want %v", tt.language, tt.section, got, tt.want)
		}
	}
}
