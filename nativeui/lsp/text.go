package lsp

// Pure helpers ported from the web UI's lib/lspText.ts, lib/indent.ts,
// lib/ghostText.ts and lib/editorContext.ts: converting language-server
// answers for the editor, naming symbol kinds, filtering an outline,
// ordering code actions, the formatter's indentation and the text an inline
// suggestion or the agents' editor snapshot gets.

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	ilsp "flint/internal/lsp"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
)

// toEdits converts LSP text edits to editor edits (lib/lspText.ts
// editsToChanges; ApplyEdits drops the ones that change nothing).
func toEdits(ed *editor.Editor, edits []ilsp.TextEdit) []buffer.Edit {
	out := make([]buffer.Edit, 0, len(edits))
	for _, e := range edits {
		from := ed.PosFromUTF16(e.Range.Start.Line, e.Range.Start.Character)
		to := ed.PosFromUTF16(e.Range.End.Line, e.Range.End.Character)
		if to.Less(from) {
			to = from
		}
		out = append(out, buffer.Edit{From: from, To: to, Text: e.NewText})
	}
	return out
}

// editSummary is lib/lspText.ts editSummary: "3 edits in 2 files".
func editSummary(files []ilsp.FileEdit) string {
	paths := map[string]bool{}
	n := 0
	for _, f := range files {
		paths[f.Path] = true
		n += len(f.Edits)
	}
	return plural(n, "edit", "edits") + " in " + plural(len(paths), "file", "files")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// symbolKinds is lib/lspText.ts SYMBOL_KINDS (LSP SymbolKind).
var symbolKinds = map[int]string{
	1: "file", 2: "module", 3: "namespace", 4: "package", 5: "class", 6: "method", 7: "property", 8: "field",
	9: "constructor", 10: "enum", 11: "interface", 12: "function", 13: "variable", 14: "constant", 15: "string",
	16: "number", 17: "boolean", 18: "array", 19: "object", 20: "key", 21: "null", 22: "enum member", 23: "struct",
	24: "event", 25: "operator", 26: "type parameter",
}

func symbolKindName(kind int) string {
	if s, ok := symbolKinds[kind]; ok {
		return s
	}
	return "symbol"
}

// filterSymbols is lib/lspText.ts filterSymbols: every character of the
// query in order in the name, case-insensitive, in document order.
func filterSymbols(symbols []ilsp.Symbol, query string) []ilsp.Symbol {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return slices.Clone(symbols)
	}
	var out []ilsp.Symbol
	for _, s := range symbols {
		if subsequence(strings.ToLower(s.Name), q) {
			out = append(out, s)
		}
	}
	return out
}

func subsequence(text, query string) bool {
	q := []rune(query)
	i := 0
	for _, r := range text {
		if r == q[i] {
			i++
		}
		if i == len(q) {
			return true
		}
	}
	return false
}

// sortCodeActions is lib/lspText.ts sortCodeActions: preferred first, then
// quick fixes, refactorings, source actions; stable otherwise.
func sortCodeActions(actions []ilsp.CodeAction) []ilsp.CodeAction {
	rank := func(a ilsp.CodeAction) int {
		switch {
		case a.Preferred:
			return 0
		case strings.HasPrefix(a.Kind, "quickfix"):
			return 1
		case strings.HasPrefix(a.Kind, "refactor"):
			return 2
		case strings.HasPrefix(a.Kind, "source"):
			return 3
		}
		return 2
	}
	out := slices.Clone(actions)
	slices.SortStableFunc(out, func(a, b ilsp.CodeAction) int { return rank(a) - rank(b) })
	return out
}

// kindTypes is lib/lsp.ts KIND_TYPES: LSP CompletionItemKind → the
// completion type that picks the icon.
var kindTypes = map[int]string{
	1: "text", 2: "method", 3: "function", 4: "function", 5: "property", 6: "variable", 7: "class",
	8: "interface", 9: "namespace", 10: "property", 11: "constant", 12: "constant", 13: "enum",
	14: "keyword", 15: "text", 16: "constant", 17: "text", 18: "text", 19: "namespace", 20: "constant",
	21: "constant", 22: "class", 23: "keyword", 24: "keyword", 25: "type",
}

// completionItems converts a completion list (lib/lsp.ts complete): the
// server's order is kept among equal matches (boost -i/10, at most 99).
func completionItems(list ilsp.CompletionList) []editor.CompletionItem {
	out := make([]editor.CompletionItem, len(list.Items))
	for i, it := range list.Items {
		typ, ok := kindTypes[it.Kind]
		if !ok {
			typ = "text"
		}
		apply := it.InsertText
		if it.Edit != nil {
			apply = it.Edit.NewText
		}
		out[i] = editor.CompletionItem{Label: it.Label, Detail: it.Detail, Info: it.Documentation, Type: typ,
			Apply: apply, Boost: -min(99, float64(i)/10)}
	}
	return out
}

// wordBefore is the start of the [\w$]* run before p (lib/lsp.ts
// matchBefore(/[\w$]*/), as the editor finds it).
func wordBefore(line string, p buffer.Pos) buffer.Pos {
	i := min(p.Col, len(line))
	for i > 0 && isIdentByte(line[i-1]) {
		i--
	}
	return buffer.Pos{Line: p.Line, Col: i}
}

// wordAt is CodeMirror's state.wordAt: the run of word characters (letters,
// digits, _) around p; false when there is none on either side.
func wordAt(line string, p buffer.Pos) (from, to buffer.Pos, ok bool) {
	i, j := min(p.Col, len(line)), min(p.Col, len(line))
	for i > 0 {
		r, n := utf8.DecodeLastRuneInString(line[:i])
		if !isWordRune(r) {
			break
		}
		i -= n
	}
	for j < len(line) {
		r, n := utf8.DecodeRuneInString(line[j:])
		if !isWordRune(r) {
			break
		}
		j += n
	}
	return buffer.Pos{Line: p.Line, Col: i}, buffer.Pos{Line: p.Line, Col: j}, i < j
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func isIdentByte(b byte) bool {
	return b == '_' || b == '$' || b >= 0x80 || ('0' <= b && b <= '9') || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

// utf16ToByte converts a UTF-16 offset into s to a byte offset (clamped).
func utf16ToByte(s string, n int) int {
	u := 0
	for i, r := range s {
		if u >= n {
			return i
		}
		u += utf16.RuneLen(r)
	}
	return len(s)
}

// signatureHelp converts the server's signature help; parameter offsets
// become byte offsets into the label (the editor's SignatureParam).
func signatureHelp(h ilsp.SignatureHelp) *editor.SignatureHelp {
	if len(h.Signatures) == 0 {
		return nil
	}
	out := &editor.SignatureHelp{ActiveSignature: h.ActiveSignature, ActiveParameter: h.ActiveParameter}
	for _, s := range h.Signatures {
		sig := editor.Signature{Label: s.Label, Documentation: s.Documentation}
		for _, p := range s.Parameters {
			sig.Parameters = append(sig.Parameters, editor.SignatureParam{
				Start: utf16ToByte(s.Label, p.Start), End: utf16ToByte(s.Label, p.End), Documentation: p.Documentation})
		}
		out.Signatures = append(out.Signatures, sig)
	}
	return out
}

// detectIndent is lib/indent.ts detectIndent: the file's indentation unit,
// "\t" or a run of spaces, for the formatter's options.
func detectIndent(text, path, fallback string) string {
	base := path[strings.LastIndexByte(path, '/')+1:]
	ext := ""
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		ext = strings.ToLower(base[i+1:])
	}
	switch {
	case ext == "go" || ext == "mod" || ext == "work", base == "Makefile" || base == "makefile" || base == "GNUmakefile":
		return "\t"
	}
	const sampleLines = 2000
	tabs, spaceLines, prev := 0, 0, 0
	steps := map[int]int{}
	for i, line := range strings.Split(text, "\n") {
		if i >= sampleLines {
			break
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line[0] == '\t' {
			tabs++
			continue
		}
		width := len(line) - len(strings.TrimLeft(line, " \t\n\r\v\f"))
		if width > 0 {
			spaceLines++
		}
		step := width - prev
		if step < 0 {
			step = -step
		}
		if step >= 2 && step <= 8 {
			steps[step]++
		}
		prev = width
	}
	if tabs > spaceLines {
		return "\t"
	}
	if spaceLines == 0 {
		return fallback
	}
	best, bestCount := 0, 0
	for step, count := range steps {
		if count > bestCount || (count == bestCount && step < best) {
			best, bestCount = step, count
		}
	}
	if best == 0 {
		return fallback
	}
	return strings.Repeat(" ", best)
}

// formatOptions is what lib/indent.ts indentationFor gives the formatter:
// tab size 4 for tabs, else the unit's width.
func formatOptions(text, path string) (tabSize int, insertSpaces bool) {
	unit := detectIndent(text, path, "  ")
	if unit == "\t" {
		return 4, false
	}
	return len(unit), true
}

// maxContextChars is lib/ghostText.ts MAX_CONTEXT_CHARS (UTF-16 units).
const maxContextChars = 20_000

// completionContext is lib/ghostText.ts completionContext: up to lines
// lines before the cursor (with its line's start) and after it, each cut to
// maxContextChars keeping what is nearest the cursor.
func completionContext(buf *buffer.Buffer, pos buffer.Pos, lines int) (prefix, suffix string) {
	start := buffer.Pos{Line: max(0, pos.Line-lines)}
	endLine := min(buf.LineCount()-1, pos.Line+lines)
	end := buffer.Pos{Line: endLine, Col: len(buf.Line(endLine))}
	prefix = lastUTF16(buf.Slice(start, pos), maxContextChars)
	suffix = firstUTF16(buf.Slice(pos, end), maxContextChars)
	return prefix, suffix
}

// firstUTF16 is s cut to its first n UTF-16 units (JS slice(0, n), never
// splitting a rune).
func firstUTF16(s string, n int) string {
	u := 0
	for i, r := range s {
		u += utf16.RuneLen(r)
		if u > n {
			return s[:i]
		}
	}
	return s
}

// lastUTF16 is s cut to its last n UTF-16 units.
func lastUTF16(s string, n int) string {
	u := 0
	for i := len(s); i > 0; {
		r, size := utf8.DecodeLastRuneInString(s[:i])
		u += utf16.RuneLen(r)
		if u > n {
			return s[i:]
		}
		i -= size
	}
	return s
}

// firstLine is store/editorAi.ts firstLine: an error's first line.
func firstLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}
