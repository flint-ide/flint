package lsp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCalls is the part of the fake server (runFakeServer) for call
// hierarchies: main calls run calls run, and everything calls "popular".
func fakeCalls(method string, params json.RawMessage) (any, error) {
	var p struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
		Position Position `json:"position"`
		Item     struct {
			Name string `json:"name"`
			URI  string `json:"uri"`
			Data string `json:"data"`
		} `json:"item"`
	}
	_ = json.Unmarshal(params, &p)
	item := func(name, uri string, line int) string {
		return fmt.Sprintf(`{"name":%q,"detail":"pkg","kind":12,"uri":%q,"data":"kept",
			"range":{"start":{"line":0,"character":0},"end":{"line":9,"character":0}},
			"selectionRange":{"start":{"line":%d,"character":5},"end":{"line":%d,"character":8}}}`, name, uri, line, line)
	}
	const once = `{"start":{"line":1,"character":1},"end":{"line":1,"character":4}}`
	if method == "textDocument/prepareCallHierarchy" {
		switch p.Position.Line {
		case 0:
			return json.RawMessage(`[` + item("run", p.TextDocument.URI, 0) + `]`), nil
		case 1:
			return json.RawMessage(`[` + item("popular", p.TextDocument.URI, 0) + `]`), nil
		}
		return nil, nil
	}
	if p.Item.Data != "kept" {
		return nil, fmt.Errorf("the item came back without its data")
	}
	other := strings.Replace(p.Item.URI, "main.go", "other.go", 1)
	switch {
	case p.Item.Name == "popular":
		calls := make([]string, maxCallItems+3)
		for i := range calls {
			calls[i] = `{"from":` + item(fmt.Sprint("caller", i), other, 0) + `,"fromRanges":[]}`
		}
		return json.RawMessage(`[` + strings.Join(calls, ",") + `]`), nil
	case method == "callHierarchy/outgoingCalls":
		return json.RawMessage(`[{"to":` + item("helper", other, 2) + `,"fromRanges":[` + once + `]}]`), nil
	}
	return json.RawMessage(`[
		{"from":` + item("main", other, 0) + `,"fromRanges":[` + once + `,` + once + `]},
		{"from":` + item("web", "https://example.com/x", 0) + `,"fromRanges":[]},
		{"from":{"name":"broken"}}]`), nil
}

func TestCallHierarchy(t *testing.T) {
	m, root, path := fakeManager(t, "full")
	ctx := testCtx(t)
	m.Change(path, "func run() {\n\thelper()\n}\n")
	other := filepath.Join(root, "other.go")
	if err := os.WriteFile(other, []byte("func main() {\n\trun()\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if roots, err := m.CallHierarchy(ctx, path, Position{Line: 5}); err != nil || roots == nil || len(roots) != 0 {
		t.Errorf("no function there: %+v, %v", roots, err)
	}
	roots, err := m.CallHierarchy(ctx, path, Position{Line: 0, Character: 6})
	if err != nil || len(roots) != 1 || roots[0].Name != "run" || roots[0].Detail != "pkg" || roots[0].Definition.Path != path {
		t.Fatalf("roots = %+v, %v", roots, err)
	}

	callers, err := m.Calls(ctx, path, roots[0].ID, false)
	if err != nil || callers.Total != 1 || len(callers.Items) != 1 {
		t.Fatalf("callers = %+v, %v", callers, err)
	}
	// The call is in the caller's file, and counts once though it was listed twice.
	if c := callers.Items[0]; c.Name != "main" || len(c.Sites) != 1 || c.Sites[0].Path != other || c.Sites[0].Preview != "run()" {
		t.Errorf("caller = %+v", c)
	}

	calls, err := m.Calls(ctx, path, roots[0].ID, true)
	if err != nil || len(calls.Items) != 1 {
		t.Fatalf("calls = %+v, %v", calls, err)
	}
	// The call is in the function asked about, the declaration in another file.
	if c := calls.Items[0]; c.Name != "helper" || c.Definition.Path != other || c.Sites[0].Path != path || c.Sites[0].Preview != "helper()" {
		t.Errorf("call = %+v", c)
	}

	// Functions of every level can be asked about, until another hierarchy starts.
	if _, err := m.Calls(ctx, path, callers.Items[0].ID, false); err != nil {
		t.Errorf("second level: %v", err)
	}
	if _, err := m.CallHierarchy(ctx, path, Position{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Calls(ctx, path, roots[0].ID, false); err == nil || !strings.Contains(err.Error(), "out of date") {
		t.Errorf("an earlier hierarchy: %v", err)
	}
}

func TestCallHierarchyIsBounded(t *testing.T) {
	m, _, path := fakeManager(t, "full")
	ctx := testCtx(t)
	roots, err := m.CallHierarchy(ctx, path, Position{Line: 1})
	if err != nil || len(roots) != 1 {
		t.Fatalf("roots = %+v, %v", roots, err)
	}
	for i := 0; ; i++ {
		list, err := m.Calls(ctx, path, roots[0].ID, false)
		if err != nil {
			if i < 2 || !strings.Contains(err.Error(), "5000") {
				t.Errorf("level %d: %v", i, err)
			}
			break
		}
		if len(list.Items) != maxCallItems || list.Total != maxCallItems+3 {
			t.Fatalf("%d of %d callers", len(list.Items), list.Total)
		}
		if i > maxKeptCalls/maxCallItems {
			t.Fatal("the hierarchy grows without a bound")
		}
	}
}

func TestCallHierarchyUnsupported(t *testing.T) {
	m, _, path := fakeManager(t, "bare")
	if _, err := m.CallHierarchy(testCtx(t), path, Position{}); err == nil || !strings.Contains(err.Error(), "can't show a call hierarchy") {
		t.Errorf("err = %v", err)
	}
}

func TestWithDataOf(t *testing.T) {
	for _, tt := range []struct{ item, parent, want string }{
		{`{"name":"a"}`, `{"data":{"id":"x"}}`, `{"data":{"id":"x"},"name":"a"}`},
		{`{"name":"a","data":1}`, `{"data":2}`, `{"name":"a","data":1}`},
		{`{"name":"a"}`, `{}`, `{"name":"a"}`},
	} {
		if got := string(withDataOf(json.RawMessage(tt.item), json.RawMessage(tt.parent))); got != tt.want {
			t.Errorf("withDataOf(%s, %s) = %s, want %s", tt.item, tt.parent, got, tt.want)
		}
	}
}
