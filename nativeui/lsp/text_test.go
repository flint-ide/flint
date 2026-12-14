package lsp

import (
	"slices"
	"testing"

	ilsp "flint/internal/lsp"
	"flint/nativeui/editor/buffer"
)

func TestDetectIndent(t *testing.T) {
	for _, c := range []struct{ text, path, want string }{
		{"  a\n", "/p/x.go", "\t"},
		{"a\n", "/p/Makefile", "\t"},
		{"a\n\tb\n\tc\n  d\n", "/p/x.py", "\t"},
		{"a\n    b\n        c\n    d\n", "/p/x.py", "    "},
		{"a\n  b\n    c\n", "/p/x.ts", "  "},
		{"a\nb\n", "/p/x.ts", "  "},
	} {
		if got := detectIndent(c.text, c.path, "  "); got != c.want {
			t.Errorf("detectIndent(%q, %s) = %q, want %q", c.text, c.path, got, c.want)
		}
	}
	if n, spaces := formatOptions("a\n    b\n", "/p/x.py"); n != 4 || !spaces {
		t.Errorf("formatOptions = %d %v", n, spaces)
	}
}

func TestSortCodeActionsAndSummary(t *testing.T) {
	got := sortCodeActions([]ilsp.CodeAction{
		{ID: 1, Kind: "source.fixAll"}, {ID: 2, Kind: "refactor"}, {ID: 3, Kind: "quickfix"},
		{ID: 4, Kind: "other"}, {ID: 5, Kind: "source", Preferred: true},
	})
	var ids []int
	for _, a := range got {
		ids = append(ids, a.ID)
	}
	if !slices.Equal(ids, []int{5, 3, 2, 4, 1}) {
		t.Errorf("order %v", ids)
	}
	if s := editSummary([]ilsp.FileEdit{{Path: "a", Edits: make([]ilsp.TextEdit, 1)}}); s != "1 edit in 1 file" {
		t.Errorf("summary %q", s)
	}
}

func TestFilterSymbols(t *testing.T) {
	syms := []ilsp.Symbol{{Name: "NewServer"}, {Name: "serve"}, {Name: "Close"}}
	var names []string
	for _, s := range filterSymbols(syms, " NSR ") {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"NewServer"}) {
		t.Errorf("filtered %q", names)
	}
	if len(filterSymbols(syms, "")) != 3 {
		t.Error("empty query dropped symbols")
	}
	if symbolKindName(12) != "function" || symbolKindName(99) != "symbol" {
		t.Error("symbol kinds")
	}
}

func TestUTF16Helpers(t *testing.T) {
	if utf16ToByte("é😀x", 3) != 6 || utf16ToByte("ab", 9) != 2 {
		t.Error("utf16ToByte")
	}
	if firstUTF16("a😀b", 2) != "a" || firstUTF16("a😀b", 3) != "a😀" || lastUTF16("a😀b", 2) != "b" || lastUTF16("a😀b", 3) != "😀b" {
		t.Error("UTF-16 cuts")
	}
	buf := buffer.New("1\n2\n3\n4\n5\n")
	pre, suf := completionContext(buf, buffer.Pos{Line: 2, Col: 1}, 1)
	if pre != "2\n3" || suf != "\n4" {
		t.Errorf("context %q %q", pre, suf)
	}
	if f, to, ok := wordAt("a := foo_1+b", buffer.Pos{Col: 7}); !ok || f.Col != 5 || to.Col != 10 {
		t.Errorf("wordAt %v %v %v", f, to, ok)
	}
	if _, _, ok := wordAt("a  b", buffer.Pos{Col: 2}); ok {
		t.Error("wordAt between spaces")
	}
}

func TestCompletionItems(t *testing.T) {
	items := completionItems(ilsp.CompletionList{Items: []ilsp.CompletionItem{
		{Label: "a", Kind: 2, InsertText: "a()"},
		{Label: "b", Kind: 77, Edit: &ilsp.TextEdit{NewText: "bb"}, Documentation: "doc"},
	}})
	if items[0].Type != "method" || items[0].Apply != "a()" || items[0].Boost != 0 ||
		items[1].Type != "text" || items[1].Apply != "bb" || items[1].Info != "doc" || items[1].Boost != -0.1 {
		t.Errorf("items %+v", items)
	}
	h := signatureHelp(ilsp.SignatureHelp{Signatures: []ilsp.Signature{{Label: "f(é)", Parameters: []ilsp.Parameter{{Start: 2, End: 3}}}}})
	if p := h.Signatures[0].Parameters[0]; p.Start != 2 || p.End != 4 {
		t.Errorf("param %+v", p)
	}
	if signatureHelp(ilsp.SignatureHelp{}) != nil {
		t.Error("empty signature help")
	}
}
