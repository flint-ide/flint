package lsp

// Helpers shared with editors whose language server is not this area's
// (the remote area's file tabs, features/remoteworkspace/remoteCode.ts on
// lib/lsp.ts): the same conversions lib/lsp.ts applies to every client.

import (
	ilsp "flint/internal/lsp"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
)

// CompletionItems converts a completion list (lib/lsp.ts complete).
func CompletionItems(list ilsp.CompletionList) []editor.CompletionItem { return completionItems(list) }

// CompletionFrom is where the completions at p replace from: the first
// item's edit, else the identifier before p (lib/lsp.ts complete).
func CompletionFrom(ed *editor.Editor, p buffer.Pos, list ilsp.CompletionList) buffer.Pos {
	if len(list.Items) > 0 && list.Items[0].Edit != nil {
		r := list.Items[0].Edit.Range
		return ed.PosFromUTF16(r.Start.Line, r.Start.Character)
	}
	return wordBefore(ed.Doc().Buffer().Line(p.Line), p)
}

// TextEdits converts a server's edits to the editor's.
func TextEdits(ed *editor.Editor, edits []ilsp.TextEdit) []buffer.Edit { return toEdits(ed, edits) }

// FormatOptions are the tab size and spaces-or-tabs of a text, as a
// formatting request sends them.
func FormatOptions(text, path string) (tabSize int, insertSpaces bool) {
	return formatOptions(text, path)
}

// SymbolAt is the word at p (lib/lsp.ts symbolAt).
func SymbolAt(ed *editor.Editor, p buffer.Pos) string {
	from, to, _ := wordAt(ed.Doc().Buffer().Line(p.Line), p)
	return ed.Doc().Buffer().Slice(from, to)
}

// EditorDiagnostics converts a server's diagnostics to the editor's, without
// actions (lib/lsp.ts applyDiagnostics for a client without code actions
// and without a local path).
func EditorDiagnostics(ed *editor.Editor, list []ilsp.Diagnostic) []editor.Diagnostic {
	out := make([]editor.Diagnostic, 0, len(list))
	for _, x := range list {
		from := ed.PosFromUTF16(x.Range.Start.Line, x.Range.Start.Character)
		to := ed.PosFromUTF16(x.Range.End.Line, x.Range.End.Character)
		if to.Less(from) {
			to = from
		}
		sev := editor.Severity(x.Severity)
		if x.Severity != 1 && x.Severity != 2 {
			sev = editor.SeverityInfo
		}
		out = append(out, editor.Diagnostic{From: from, To: to, Severity: sev, Message: x.Message, Source: x.Source})
	}
	return out
}
