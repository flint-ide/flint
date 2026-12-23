package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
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
	tokens    atomic.Int32 // answers for whole documents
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
	case "textDocument/semanticTokens/range":
		// f(function) on line 0; x(variable), T(type) on line 2; an unknown type on line 3.
		return raw(`{"data":[0,3,1,0,0, 2,1,1,1,0, 0,4,1,2,0, 1,0,5,9,0]}`)
	case "textDocument/semanticTokens/full":
		fakeState.tokens.Add(1)
		return raw(`{"resultId":"` + itoa(int(fakeState.tokens.Load())) + `","data":[0,3,1,0,0, 2,0,1,2,0]}`)
	case "textDocument/semanticTokens/full/delta":
		var d struct {
			PreviousResultID string `json:"previousResultId"`
		}
		_ = json.Unmarshal(params, &d)
		n := fakeState.tokens.Add(1)
		switch {
		case d.PreviousResultID != itoa(int(n-1)):
			return nil, errors.New("unknown result " + d.PreviousResultID)
		case n == 3:
			return raw(`{"resultId":"3","edits":[{"start":400,"deleteCount":1}]}`) // nonsense
		}
		// A token more on line 0, and the last one becomes longer.
		return raw(`{"resultId":"` + itoa(int(n)) + `","edits":[{"start":7,"deleteCount":1,"data":[6]},{"start":0,"deleteCount":0,"data":[0,1,2,2,0]}]}`)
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

func TestSemanticTokensOfARange(t *testing.T) {
	m, _, path := fakeManager(t, "full")
	got, ok, err := m.SemanticTokens(testCtx(t), path, r(0, 0, 9, 0))
	if err != nil || !ok {
		t.Fatalf("tokens = %+v, %v, %v", got, ok, err)
	}
	if want := styled(0, 3, 1, "function", 2, 5, 1, "type"); !reflect.DeepEqual(got.Data, want) {
		t.Errorf("tokens = %v, want %v", got.Data, want)
	}
}

// styled are the numbers of SemanticTokens.Data, with the styles by name.
func styled(tokens ...any) []int {
	out := []int{}
	for _, v := range tokens {
		if name, ok := v.(string); ok {
			out = append(out, slices.Index(tokenStyles, name))
		} else {
			out = append(out, v.(int))
		}
	}
	return out
}

// A server that only answers for whole documents is asked once per text,
// then for the difference.
func TestSemanticTokensOfTheDocument(t *testing.T) {
	m, root, path := fakeManager(t, "delta")
	ctx := testCtx(t)
	ask := func(rng Range) []int {
		t.Helper()
		got, ok, err := m.SemanticTokens(ctx, path, rng)
		if err != nil || !ok {
			t.Fatalf("tokens = %+v, %v, %v", got, ok, err)
		}
		return got.Data
	}
	expect := func(what, resultID string, got, want []int) {
		t.Helper()
		m.mu.Lock()
		id := m.docs[path].tokens.resultID
		m.mu.Unlock()
		if !reflect.DeepEqual(got, want) || id != resultID {
			t.Errorf("%s: tokens = %v (answer %s), want %v (answer %s)", what, got, id, want, resultID)
		}
	}
	expect("first", "1", ask(r(0, 0, 9, 0)), styled(0, 3, 1, "function", 2, 0, 1, "type"))
	expect("scrolled", "1", ask(r(1, 0, 9, 0)), styled(2, 0, 1, "type"))
	expect("above it", "1", ask(r(0, 0, 1, 0)), styled(0, 3, 1, "function"))

	m.Change(path, "newer\n\nT\n")
	expect("edited", "2", ask(r(0, 0, 9, 0)), styled(0, 1, 2, "type", 0, 4, 1, "function", 2, 0, 6, "type"))

	// Nonsense drops what is kept, so the next request starts afresh.
	m.refresh(key{root: root, language: "go"}, KindSemanticTokens)
	if _, ok, err := m.SemanticTokens(ctx, path, r(0, 0, 9, 0)); ok || err == nil {
		t.Errorf("an edit outside the tokens: %v, %v", ok, err)
	}
	expect("afresh", "4", ask(r(0, 0, 9, 0)), styled(0, 3, 1, "function", 2, 0, 1, "type"))
}

func TestEditTokens(t *testing.T) {
	data := []uint32{1, 2, 3, 4, 5}
	for _, tt := range []struct {
		name  string
		edits []tokenEdit
		want  []uint32 // nil: refused
	}{
		{"no edits", []tokenEdit{}, data},
		{"replace", []tokenEdit{{1, 2, []uint32{9}}}, []uint32{1, 9, 4, 5}},
		{"several, in any order", []tokenEdit{{4, 1, nil}, {0, 0, []uint32{7, 8}}}, []uint32{7, 8, 1, 2, 3, 4}},
		{"append", []tokenEdit{{5, 0, []uint32{6}}}, []uint32{1, 2, 3, 4, 5, 6}},
		{"past the end", []tokenEdit{{4, 2, nil}}, nil},
		{"negative", []tokenEdit{{-1, 1, nil}}, nil},
		{"negative count", []tokenEdit{{1, -1, nil}}, nil},
		{"overlapping", []tokenEdit{{0, 3, nil}, {2, 1, nil}}, nil},
	} {
		got, err := editTokens(data, tt.edits)
		if (err != nil) != (tt.want == nil) || (err == nil && !slices.Equal(got, tt.want)) {
			t.Errorf("%s: %v, %v", tt.name, got, err)
		}
	}
}

// Every type Flint gives a color has one of the styles the editor draws.
func TestTokenStyles(t *testing.T) {
	for name, style := range tokenTypeStyle {
		if !slices.Contains(tokenStyles, style) {
			t.Errorf("%s has the unknown style %q", name, style)
		}
	}
	var data []uint32
	for range maxTokens + 5 {
		data = append(data, 0, 1, 1, 0, 0)
	}
	if n := len(decodeTokens(data, []string{"type"}, r(0, 0, 1, 0))); n != 4*maxTokens {
		t.Errorf("%d numbers for too many tokens", n)
	}
	if got := decodeTokens([]uint32{0, 1, 1}, []string{"type"}, r(0, 0, 1, 0)); len(got) != 0 {
		t.Errorf("half a token = %v", got)
	}
}

func TestOutline(t *testing.T) {
	m, _, path := fakeManager(t, "full")
	symbols, ok, err := m.Outline(testCtx(t), path)
	if err != nil || !ok || len(symbols) != 3 || symbols[1].Container != "T" {
		t.Errorf("outline = %+v, %v, %v", symbols, ok, err)
	}

	// No server for the document, or one without outlines, is nothing to report.
	if symbols, ok, err := m.Outline(testCtx(t), "/elsewhere/main.go"); ok || err != nil {
		t.Errorf("a file that is not open: %+v, %v, %v", symbols, ok, err)
	}
	m, _, path = fakeManager(t, "bare")
	if symbols, ok, err := m.Outline(testCtx(t), path); ok || err != nil {
		t.Errorf("a server without outlines: %+v, %v, %v", symbols, ok, err)
	}
}
