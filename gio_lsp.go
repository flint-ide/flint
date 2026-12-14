//go:build gio && !headless

package main

import (
	"context"
	"errors"

	"flint/internal/completions"
	"flint/internal/lsp"
	"flint/internal/mcptools"
	"flint/internal/settings"
	nativelsp "flint/nativeui/lsp"
)

// The language-server and editor-features area (nativeui/lsp): language
// servers, inline suggestions and the agents' editor snapshot in the file
// editors, on LSPAPI, CompletionsAPI, EditorContextAPI and SettingsAPI.

func init() {
	registerGioArea(gioArea{name: "lsp", order: 15, install: func(env *gioAreaEnv) func() {
		l, ok := gioService[*LSPAPI](env)
		if !ok {
			return nil
		}
		g := gioLSP{lsp: l}
		g.editor, _ = gioService[*EditorContextAPI](env)
		g.completions, _ = gioService[*CompletionsAPI](env)
		g.settings, _ = gioService[*SettingsAPI](env)
		a := nativelsp.Install(env.shell, g)
		return a.Start
	}})
	gioEvent(eventLSPDiagnostics, func(d LSPDiagnostics) any {
		return nativelsp.Diagnostics{Path: d.Path, Diagnostics: d.Diagnostics}
	})
	gioEvent(eventLSPStatus, func(s lsp.Status) any { return nativelsp.StatusChanged{Status: s} })
	gioEvent(eventLSPApplyEdit, func(e lsp.WorkspaceEdit) any { return nativelsp.ApplyEdit{Edit: e} })
}

// gioLSP is nativelsp.Backend on the bound APIs.
type gioLSP struct {
	lsp         *LSPAPI
	editor      *EditorContextAPI
	completions *CompletionsAPI
	settings    *SettingsAPI
}

func (g gioLSP) FileTypes() []lsp.FileType      { return g.lsp.FileTypes() }
func (g gioLSP) Explain(path string) lsp.Status { return g.lsp.Explain(path) }
func (g gioLSP) Open(root, path, text string) lsp.Status {
	return g.lsp.Open(root, path, text)
}
func (g gioLSP) Change(path, text string) { g.lsp.Change(path, text) }
func (g gioLSP) Saved(path string)        { g.lsp.Saved(path) }
func (g gioLSP) Close(path string)        { g.lsp.Close(path) }
func (g gioLSP) Completion(path string, line, character int) (lsp.CompletionList, error) {
	return g.lsp.Completion(path, line, character)
}
func (g gioLSP) Hover(path string, line, character int) (string, error) {
	return g.lsp.Hover(path, line, character)
}
func (g gioLSP) Definition(path string, line, character int) ([]lsp.Location, error) {
	return g.lsp.Definition(path, line, character)
}
func (g gioLSP) References(path string, line, character int) ([]lsp.Location, error) {
	return g.lsp.References(path, line, character)
}
func (g gioLSP) Implementation(path string, line, character int) ([]lsp.Location, error) {
	return g.lsp.Implementation(path, line, character)
}
func (g gioLSP) TypeDefinition(path string, line, character int) ([]lsp.Location, error) {
	return g.lsp.TypeDefinition(path, line, character)
}
func (g gioLSP) PrepareRename(path string, line, character int) (lsp.RenameTarget, error) {
	return g.lsp.PrepareRename(path, line, character)
}
func (g gioLSP) Rename(path string, line, character int, newName string) (lsp.WorkspaceEdit, error) {
	return g.lsp.Rename(path, line, character, newName)
}
func (g gioLSP) Format(path string, tabSize int, insertSpaces bool) ([]lsp.TextEdit, error) {
	return g.lsp.Format(path, tabSize, insertSpaces)
}
func (g gioLSP) CodeActions(path string, rng lsp.Range, only []string) ([]lsp.CodeAction, error) {
	return g.lsp.CodeActions(path, rng, only)
}
func (g gioLSP) ApplyCodeAction(path string, id int) (lsp.WorkspaceEdit, error) {
	return g.lsp.ApplyCodeAction(path, id)
}
func (g gioLSP) OrganizeImports(path string) (lsp.WorkspaceEdit, error) {
	return g.lsp.OrganizeImports(path)
}
func (g gioLSP) DocumentSymbols(path string) ([]lsp.Symbol, error) {
	return g.lsp.DocumentSymbols(path)
}
func (g gioLSP) WorkspaceSymbols(query string) ([]lsp.WorkspaceSymbol, error) {
	return g.lsp.WorkspaceSymbols(query)
}
func (g gioLSP) SignatureHelp(path string, line, character int) (lsp.SignatureHelp, error) {
	return g.lsp.SignatureHelp(path, line, character)
}
func (g gioLSP) SignatureTriggers(path string) []string { return g.lsp.SignatureTriggers(path) }
func (g gioLSP) ApplyToDisk(path string, edits []lsp.TextEdit) error {
	return g.lsp.ApplyToDisk(path, edits)
}

var errGioNoCompletions = errors.New("inline completions are not available")

func (g gioLSP) UpdateEditorContext(s mcptools.EditorSnapshot) error {
	if g.editor == nil {
		return nil
	}
	return g.editor.Update(s)
}

func (g gioLSP) Complete(ctx context.Context, editor string, req completions.Request) (string, error) {
	if g.completions == nil {
		return "", errGioNoCompletions
	}
	return g.completions.Complete(ctx, editor, req)
}

func (g gioLSP) Settings() settings.Settings {
	if g.settings == nil {
		return settings.Default()
	}
	return g.settings.Get()
}

var _ nativelsp.Backend = gioLSP{}
