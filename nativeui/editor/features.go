package editor

// The editor features that live inside the web editor's CodeMirror view
// (frontend/src/lib/editorSetup.ts and the extensions FileView.tsx adds):
// search, Vim, diagnostics, completion, hover, signature help, gutters,
// folding, bracket matching and inline suggestions. The editor makes no
// backend calls: language servers, git, the debugger and AI models are the
// host's, which asks through Hooks and answers through the editor's methods
// (SetDiagnostics, ShowCompletions, ShowHover, …).
//
// Key bindings follow the web editor's keymaps, which are cited where each
// is handled. Key precedence is CodeMirror's: the completion and AI keymaps
// (Prec.highest) come first, then Vim (first in baseExtensions), then the
// base keymap (defaultKeymap, searchKeymap, foldKeymap), then the language
// server's (lib/lsp.ts, added after the base extensions in FileView.tsx).

import (
	"strings"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"

	"flint/nativeui/editor/buffer"
)

// Hooks are the editor's requests to the host. Every field is optional; a
// nil hook turns its key binding off (as lib/lsp.ts binds a key only when
// the server has the feature). Positions are the primary cursor's unless
// said otherwise; points are in the editor's own coordinates (pixels from
// its top-left corner).
type Hooks struct {
	// Definition: Ctrl+click (Cmd+click on macOS) at the clicked position,
	// Mod-b and F12 at the cursor (lib/lsp.ts: IntelliJ ⌘B / F12).
	Definition func(p buffer.Pos)
	// FindUsages: Alt-F7, Shift-F12 (lib/lsp.ts).
	FindUsages func(p buffer.Pos)
	// Implementation: Mod-Alt-b (lib/lsp.ts).
	Implementation func(p buffer.Pos)
	// TypeDefinition: Mod-Shift-b (lib/lsp.ts).
	TypeDefinition func(p buffer.Pos)
	// Rename: Shift-F6, F2 (lib/lsp.ts). The web editor's rename prompt is
	// the host's to show.
	Rename func(p buffer.Pos)
	// CodeActions opens the quick-fix menu for [from, to) (the selection,
	// or the cursor) with its top-left corner at `at`: Alt-Enter, Mod-.
	// (lib/lsp.ts), and a diagnostic's "Quick fix…" action.
	CodeActions func(from, to buffer.Pos, at f32.Point)
	// Format: Mod-Alt-l, Shift-Alt-f (lib/lsp.ts).
	Format func()
	// OrganizeImports: Shift-Alt-o (lib/lsp.ts).
	OrganizeImports func()
	// Outline: Mod-F12 (lib/lsp.ts).
	Outline func()
	// ProblemsPanel: Mod-Shift-m (@codemirror/lint lintKeymap).
	ProblemsPanel func()
	// FixProblemsWithAgent: Mod-Alt-Shift-l (lib/lsp.ts).
	FixProblemsWithAgent func()

	// Complete asks for completions at p; the host answers with
	// ShowCompletions. explicit is true for Ctrl-Space (completionKeymap)
	// and false when typing a word character or one of . : > " ' /
	// (lib/lsp.ts complete()).
	Complete func(p buffer.Pos, explicit bool)
	// Hover asks for the hover text at p after the pointer rested there
	// 350 ms (lib/lsp.ts hoverTime); the host answers with ShowHover.
	Hover func(p buffer.Pos)
	// Signature asks for signature help at p after a trigger character was
	// typed, while it is open and the cursor moves, and on Mod-Shift-Space
	// (explicit). The host answers with ShowSignature (nil closes it).
	Signature func(p buffer.Pos, explicit bool)
	// InlineSuggest asks the code model for a suggestion at p after typing
	// (lib/inlineCompletion.ts; the host debounces, settings
	// completions.debounceMs). The host answers with ShowSuggestion.
	InlineSuggest func(p buffer.Pos)

	// ToggleBreakpoint: a press in the breakpoint column (lib/breakpointGutter.ts).
	ToggleBreakpoint func(line int)
	// BlameClick: a click on a blame entry (lib/blameGutter.ts).
	BlameClick func(line int)
	// GutterMenu: a secondary click in the gutter (components/editor/useBlame.ts).
	GutterMenu func(line int, at f32.Point)

	// FoldRange gives the language's fold range starting at line (its last
	// line); nil uses bracket blocks (fold.go).
	FoldRange func(line int) (end int, ok bool)
	// BreakpointsMoved: edits moved the breakpoints to these lines
	// (lib/breakpointGutter.ts hooks.moved).
	BreakpointsMoved func(lines []int)

	// VimCommand runs one of the ex commands Flint defines (lib/vim.ts):
	// "write", "quit", "wq" or "xit".
	VimCommand func(name string)
	// VimMode reports the Vim mode label after it changed (store/vimStatus.ts).
	VimMode func(label string)
}

// isMac reports whether Gio maps the shortcut modifier to Command.
func isMac() bool { return key.ModShortcut == key.ModCommand }

// featureKeyFilters lists the keys the features handle (on top of
// keyFilters).
func (e *Editor) featureKeyFilters() []event.Filter {
	mod := key.ModShortcut
	f := func(name key.Name, req, opt key.Modifiers) event.Filter {
		return key.Filter{Focus: e, Name: name, Required: req, Optional: opt}
	}
	fs := []event.Filter{
		// searchKeymap
		f("F", mod, 0), f(key.NameF3, 0, key.ModShift), f("G", mod, key.ModShift|key.ModAlt),
		f("L", mod|key.ModShift, key.ModAlt), f("D", mod, 0),
		// completionKeymap: Ctrl-Space (macOS also Alt-` and Alt-i)
		f(key.NameSpace, key.ModCtrl, 0),
		// lib/lsp.ts
		f(key.NameF2, 0, 0), f(key.NameF6, key.ModShift, 0), f(key.NameReturn, key.ModAlt, 0),
		f(".", mod, 0), f("L", mod|key.ModAlt, key.ModShift), f("F", key.ModShift|key.ModAlt, 0),
		f("O", key.ModShift|key.ModAlt, 0), f("B", mod, key.ModAlt|key.ModShift), f(key.NameF12, 0, mod|key.ModShift),
		f(key.NameSpace, mod|key.ModShift, 0), f(key.NameF7, key.ModAlt, 0),
		// lintKeymap
		f("M", mod|key.ModShift, 0), f(key.NameF8, 0, 0),
		// foldKeymap: Ctrl-Shift-[ / ] (Cmd-Alt-[ / ] on macOS), Ctrl-Alt-[ / ]
		f("[", key.ModCtrl, key.ModShift|key.ModAlt|key.ModCommand), f("]", key.ModCtrl, key.ModShift|key.ModAlt|key.ModCommand),
		f("{", key.ModCtrl|key.ModShift, 0), f("}", key.ModCtrl|key.ModShift, 0),
		// defaultKeymap: Shift-Mod-\\ cursorMatchingBracket
		f("\\", mod|key.ModShift, 0), f("|", mod|key.ModShift, 0),
	}
	if isMac() {
		fs = append(fs, f("`", key.ModAlt, 0), f("I", key.ModAlt, 0),
			f("[", key.ModCommand|key.ModAlt, 0), f("]", key.ModCommand|key.ModAlt, 0))
	}
	if e.vim.on {
		fs = append(fs, e.vimKeyFilters()...)
	}
	return fs
}

// featureKey offers a key to the features in CodeMirror's precedence
// order; it reports whether one took it.
func (e *Editor) featureKey(gtx layout.Context, k key.Event) bool {
	if e.completionKey(k) || e.ghostKey(k) || e.vimKey(gtx, k) {
		return true
	}
	if e.searchKey(gtx, k) || e.foldKey(k) || e.lspKey(k) {
		return true
	}
	// defaultKeymap: Shift-Mod-\\ cursorMatchingBracket.
	if (k.Name == "\\" || k.Name == "|") && k.Modifiers == key.ModShortcut|key.ModShift {
		e.CursorMatchingBracket()
		return true
	}
	return false
}

// escape runs Escape after the higher-precedence keymaps declined it:
// defaultKeymap's simplifySelection, then searchKeymap's closeSearchPanel,
// then lib/lsp.ts's (close signature help).
func (e *Editor) escape(gtx layout.Context) {
	if e.simplifySelection() {
		return
	}
	if e.search.open {
		e.CloseSearch()
		return
	}
	if e.sig.help != nil {
		e.ShowSignature(nil)
		return
	}
}

// simplifySelection is @codemirror/commands' simplifySelection: several
// cursors become the primary one, a selection becomes its head.
func (e *Editor) simplifySelection() bool {
	cs := e.doc.Cursors()
	p := e.doc.PrimaryCursor()
	switch {
	case len(cs) > 1:
		e.doc.SetCursors([]buffer.Cursor{p}, 0)
	case !p.Empty():
		e.doc.SetCursors([]buffer.Cursor{buffer.Caret(p.Head)}, 0)
	default:
		return false
	}
	e.doc.Seal()
	return true
}

// edited updates the features after an edit (typing, undo, ApplyEdits);
// edits is nil for undo and redo.
func (e *Editor) edited(changes []buffer.Change, edits []buffer.Edit) {
	e.folds.edited(changes)
	e.diags.edited(changes)
	e.deco.edited(changes)
	if e.gut.edited(changes) && e.Hooks.BreakpointsMoved != nil {
		e.Hooks.BreakpointsMoved(e.Breakpoints())
	}
	e.closeHover()
	if !e.ghost.typing {
		e.ghost.clear()
	}
	e.search.dirty = true
	e.match.valid = false
}

// typed runs after text was typed at the cursors (not pasted): it may open
// completion, signature help and an inline suggestion.
func (e *Editor) typed(s string) {
	if s == "" || e.ReadOnly {
		return
	}
	e.typedCompletion(s)
	e.typedSignature(s)
	e.typedSuggestion(s)
}

// afterInput runs once a frame after the input was handled: timers and
// requests that follow cursor movement.
func (e *Editor) afterInput(gtx layout.Context) {
	e.hoverTick(gtx)
	e.sigFollow()
	e.ghostFollow()
	e.completionFollow()
	e.vimFollow()
}

// textAt returns the text of the line around p and p's column.
func (e *Editor) lineText(l int) string { return e.doc.Buffer().Line(l) }

// wordBefore returns the start of the [\w$]* run before p (lib/lsp.ts
// matchBefore(/[\w$]*/)).
func (e *Editor) wordBefore(p buffer.Pos) buffer.Pos {
	s := e.lineText(p.Line)
	i := p.Col
	for i > 0 && isIdentByte(s[i-1]) {
		i--
	}
	return buffer.Pos{Line: p.Line, Col: i}
}

func isIdentByte(b byte) bool {
	return b == '_' || b == '$' || b >= 0x80 || ('0' <= b && b <= '9') || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

// expandTabs replaces tabs for popup text, which is drawn without tab stops.
func expandTabs(s string, w int) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	return strings.ReplaceAll(s, "\t", strings.Repeat(" ", w))
}
