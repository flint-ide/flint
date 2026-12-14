//go:build gio && !headless

package main

import (
	"context"
	"testing"

	"flint/internal/completions"
	"flint/internal/lsp"
	"flint/internal/mcptools"
	nativelsp "flint/nativeui/lsp"
)

func init() {
	diag := lsp.Diagnostic{Range: lsp.Range{End: lsp.Position{Character: 3}}, Severity: 1, Message: "bad", Source: "vet"}
	edit := lsp.WorkspaceEdit{Files: []lsp.FileEdit{{Path: "/p/a.go", Edits: []lsp.TextEdit{{NewText: "x"}}}}}
	gioEventCases = append(gioEventCases,
		gioEventCase{eventLSPDiagnostics, []any{LSPDiagnostics{Path: "/p/a.go", Diagnostics: []lsp.Diagnostic{diag}}},
			nativelsp.Diagnostics{Path: "/p/a.go", Diagnostics: []lsp.Diagnostic{diag}}},
		gioEventCase{eventLSPDiagnostics, []any{&LSPDiagnostics{Path: "/p/b.go"}}, nativelsp.Diagnostics{Path: "/p/b.go"}},
		gioEventCase{eventLSPStatus, []any{lsp.Status{Language: "go", State: "ready"}},
			nativelsp.StatusChanged{Status: lsp.Status{Language: "go", State: "ready"}}},
		gioEventCase{eventLSPApplyEdit, []any{edit}, nativelsp.ApplyEdit{Edit: edit}},
	)
	gioWantAreas = append(gioWantAreas, "lsp")
}

func TestGioLSPLeavesBadPayloads(t *testing.T) {
	for _, e := range []struct {
		name string
		data []any
	}{
		{eventLSPDiagnostics, []any{"/p/a.go"}},
		{eventLSPStatus, nil},
		{eventLSPApplyEdit, []any{lsp.Status{}}},
	} {
		if v, ok := decodeGioEvent(e.name, e.data); ok {
			t.Errorf("%s %v: decoded to %#v", e.name, e.data, v)
		}
	}
}

func TestGioLSPWithoutOptionalAPIs(t *testing.T) {
	g := gioLSP{lsp: &LSPAPI{app: &App{}}}
	if err := g.UpdateEditorContext(mcptools.EditorSnapshot{}); err != nil {
		t.Errorf("editor context without its API: %v", err)
	}
	if _, err := g.Complete(context.Background(), "e", completions.Request{}); err == nil {
		t.Error("completions without their API answered")
	}
	if s := g.Settings(); s.Completions.Enabled {
		t.Error("default settings turn completions on")
	}
}
