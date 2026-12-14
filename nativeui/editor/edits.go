package editor

// Edits from outside the editor: a language server's workspace edit for
// this file (store/lspEdits.ts → lib/lsp.ts applyEditsToView), a formatter,
// organize imports, or an AI edit. They are applied at once, as one undo
// step, and the cursors stay where they were in the text around them (as
// CodeMirror maps the selection through a change).

import (
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"flint/nativeui/editor/buffer"
)

// ApplyEdits applies edits whose positions all refer to the document as it
// is now, as one undoable step. Line breaks in the text may be "\r\n";
// edits that change nothing are dropped (lib/lspText.ts editsToChanges:
// a formatter that returns the whole file must not make a clean buffer
// dirty). It returns the number of edits applied.
func (e *Editor) ApplyEdits(edits []buffer.Edit) int {
	if e.ReadOnly {
		return 0
	}
	buf := e.doc.Buffer()
	var out []buffer.Edit
	for _, ed := range edits {
		ed.From, ed.To = buf.Clamp(ed.From), buf.Clamp(ed.To)
		if ed.To.Less(ed.From) {
			ed.To = ed.From
		}
		ed.Text = strings.ReplaceAll(strings.ReplaceAll(ed.Text, "\r\n", "\n"), "\r", "\n")
		if buf.Slice(ed.From, ed.To) == ed.Text {
			continue
		}
		out = append(out, ed)
	}
	if len(out) == 0 {
		return 0
	}
	slices.SortStableFunc(out, func(a, b buffer.Edit) int {
		if a.From.Less(b.From) {
			return -1
		}
		if b.From.Less(a.From) {
			return 1
		}
		return 0
	})
	cs := slices.Clone(e.doc.Cursors())
	prim := e.doc.Primary()
	for i := range cs {
		cs[i].Anchor = mapPos(cs[i].Anchor, out)
		cs[i].Head = mapPos(cs[i].Head, out)
		cs[i].Goal = -1
	}
	e.doc.Seal()
	if !e.apply(out, buffer.EditOther) {
		return 0
	}
	e.doc.SetCursors(cs, prim)
	e.doc.Seal()
	e.reveal = false
	return len(out)
}

// mapPos maps p through edits (sorted, in the coordinates before them): a
// position inside a replaced range goes to its start.
func mapPos(p buffer.Pos, edits []buffer.Edit) buffer.Pos {
	for i := len(edits) - 1; i >= 0; i-- {
		ed := edits[i]
		switch {
		case !ed.From.Less(p):
			continue // p at or before the edit
		case p.Less(ed.To):
			p = ed.From
		default:
			nl := strings.Count(ed.Text, "\n")
			lastLen := len(ed.Text) - strings.LastIndexByte(ed.Text, '\n') - 1
			if p.Line == ed.To.Line {
				if nl == 0 {
					p = buffer.Pos{Line: ed.From.Line, Col: ed.From.Col + len(ed.Text) + p.Col - ed.To.Col}
				} else {
					p = buffer.Pos{Line: ed.From.Line + nl, Col: lastLen + p.Col - ed.To.Col}
				}
			} else {
				p.Line += nl - (ed.To.Line - ed.From.Line)
			}
		}
	}
	return p
}

// PosFromUTF16 converts an LSP position (0-based line, UTF-16 character)
// to a position, clamped to the document (lib/lspText.ts fromLsp).
func (e *Editor) PosFromUTF16(line, char int) buffer.Pos {
	buf := e.doc.Buffer()
	if line >= buf.LineCount() {
		return buf.End()
	}
	line = max(line, 0)
	s := buf.Line(line)
	n := 0
	for i, r := range s {
		if n >= char {
			return buffer.Pos{Line: line, Col: i}
		}
		n += utf16.RuneLen(r)
		if n > char { // inside a surrogate pair: after it
			return buffer.Pos{Line: line, Col: i + utf8.RuneLen(r)}
		}
	}
	return buffer.Pos{Line: line, Col: len(s)}
}

// UTF16Pos converts a position to an LSP one (lib/lspText.ts toLsp).
func (e *Editor) UTF16Pos(p buffer.Pos) (line, char int) {
	p = e.doc.Buffer().Clamp(p)
	n := 0
	for _, r := range e.lineText(p.Line)[:p.Col] {
		n += utf16.RuneLen(r)
	}
	return p.Line, n
}
