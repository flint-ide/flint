package lsp

// The area's commands (commands/appCommands.ts, the Navigate and Editor
// language-server commands), its status bar items (StatusBar.tsx:
// VimModeWidget, CompletionsWidget, LspWidget), inline suggestions
// (lib/inlineCompletion.ts with store/editorAi.ts) and the editor snapshot
// for the agents (store/editorContext.ts).

import (
	"context"
	"reflect"
	"time"

	"flint/internal/completions"
	ilsp "flint/internal/lsp"
	"flint/internal/mcptools"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// activeDoc is the editor of the active file tab.
func (a *Area) activeDoc() *doc {
	t, ok := a.s.Tab(a.s.ActiveTab())
	if !ok || t.Kind != files.TabKind {
		return nil
	}
	return a.docs[t.Path]
}

// commands registers the web UI's commands that press the language
// server's keys in the editor (pressInEditor): here they call the hook.
func (a *Area) commands() {
	hasEditor := func() bool { return a.activeDoc() != nil }
	at := func(fn func(d *doc, p buffer.Pos)) func() {
		return func() {
			if d := a.activeDoc(); d != nil && d.on {
				fn(d, d.ed.Doc().PrimaryCursor().Head)
			}
		}
	}
	cmd := func(id, title, cat, hint, kw string, run func()) shell.Command {
		return shell.Command{ID: id, Title: title, Category: cat, HintKeys: hint, Keywords: kw, When: hasEditor, Run: run}
	}
	a.s.Commands.RegisterAll(
		cmd("nav.goToDeclaration", "Go to Declaration", "Navigate", "Mod+B", "definition lsp", at(a.definition)),
		cmd("nav.findUsages", "Find Usages", "Navigate", "Alt+F7", "references lsp", at(a.findUsages)),
		cmd("nav.goToImplementation", "Go to Implementation", "Navigate", "Mod+Alt+B", "implementations lsp", at(func(d *doc, p buffer.Pos) {
			a.navigate(d, p, a.b.Implementation, "No implementations found")
		})),
		cmd("nav.goToTypeDefinition", "Go to Type Declaration", "Navigate", "Mod+Shift+B", "type definition lsp", at(func(d *doc, p buffer.Pos) {
			a.navigate(d, p, a.b.TypeDefinition, "No type definition found")
		})),
		cmd("nav.fileStructure", "Go to Symbol in File…", "Navigate", "Mod+F12", "outline file structure symbols lsp", at(func(d *doc, _ buffer.Pos) { a.outline(d) })),
		shell.Command{ID: "nav.goToSymbol", Title: "Go to Symbol in Workspace…", Category: "Navigate", Keywords: "class function type lsp",
			When: func() bool { return a.s.Workspace().Root() != "" }, Run: a.ShowWorkspaceSymbols},
		cmd("editor.rename", "Rename Symbol…", "Editor", "Shift+F6", "refactor lsp F2", at(a.startRename)),
		cmd("editor.quickFix", "Show Quick Fixes and Refactorings…", "Editor", "Alt+Enter", "code actions intentions lightbulb lsp", at(func(d *doc, _ buffer.Pos) {
			from, to := d.ed.Doc().PrimaryCursor().Range()
			a.codeActions(d, from, to, menuKinds)
		})),
		cmd("editor.format", "Reformat File", "Editor", "Mod+Alt+L", "format document gofmt prettier lsp", at(func(d *doc, _ buffer.Pos) { a.Format(d.path, false, nil) })),
		cmd("editor.organizeImports", "Organize Imports", "Editor", "Shift+Alt+O", "optimize imports sort lsp", at(func(d *doc, _ buffer.Pos) { a.OrganizeImports(d.path, false, nil) })),
		shell.Command{ID: "agent.fixFileProblems", Title: "Fix Problems in File with Agent", Category: "Agent", HintKeys: "Mod+Alt+Shift+L",
			Keywords: "lsp diagnostics errors claude codex", When: hasEditor, Run: func() {
				if d := a.activeDoc(); d != nil {
					a.FixFileProblemsWithAgent(d, false)
				}
			}},
		cmd("editor.parameterInfo", "Parameter Info", "Editor", "Mod+Shift+Space", "signature help arguments lsp", at(func(d *doc, _ buffer.Pos) { a.showSignature(d, true) })),
	)
}

// statusItems adds the Vim mode, inline completions and language server
// items, and the editor snapshot's watcher.
func (a *Area) statusItems() {
	s := a.s
	s.AddStatusItem(shell.BarItem{ID: "lsp.vim", Side: shell.Right, Order: 5,
		Text: func() string {
			d := a.activeDoc()
			if d == nil || !a.setOK || !a.set.Editor.VimMode {
				return ""
			}
			if m := d.ed.VimModeLabel(); m != "" {
				return "-- " + m + " --"
			}
			return ""
		},
		Tooltip: func() string { return "Vim mode (Settings ▸ Editor)" }})
	s.AddStatusItem(shell.BarItem{ID: "lsp.completions", Side: shell.Right, Order: 40,
		Text: func() string {
			if !a.setOK || !a.set.Completions.Enabled {
				return ""
			}
			if a.compError != "" {
				return "⚠ Completions"
			}
			return "✦ Completions"
		},
		Color: func() string {
			if a.compError != "" {
				return "--danger"
			}
			return ""
		},
		Tooltip: func() string {
			if a.compError != "" {
				return "Completions: " + a.compError
			}
			return "Inline completions from " + a.set.Completions.Model + " (Tab accepts, Esc dismisses)"
		},
		OnClick: func() {
			if a.compError != "" {
				s.Toast("Completions: "+a.compError, shell.ToastError)
			}
		}})
	s.AddStatusItem(shell.BarItem{ID: "lsp.server", Side: shell.Right, Order: 50,
		Text:    func() string { t, _, _ := a.serverItem(); return t },
		Tooltip: func() string { _, tip, _ := a.serverItem(); return tip },
		Color: func() string {
			if _, _, c := a.serverItem(); c != "" {
				return c
			}
			return ""
		},
		OnClick: func() {
			d := a.activeDoc()
			if d == nil {
				return
			}
			if t, ok := a.fileTypeFor(d.path); ok && t.Server {
				if st, ok := a.statuses[t.Language]; ok && st.Message != "" {
					kind := shell.ToastError
					if st.State == "ready" {
						kind = shell.ToastInfo
					}
					s.Toast(st.Message, kind)
				}
			}
		}})
	// No text: it follows the editors each frame for the agents' snapshot.
	s.AddStatusItem(shell.BarItem{ID: "lsp.editorContext", Side: shell.Right, Order: 1000,
		Text: func() string { a.watchContext(); return "" }})
}

// serverItem is LspWidget: the active file's language server state, or the
// extension that would add one (lsp.Explain, asked once per file).
func (a *Area) serverItem() (text, tip, color string) {
	t, ok := a.s.Tab(a.s.ActiveTab())
	if !ok || t.Kind != files.TabKind || !a.typesSet {
		return "", "", ""
	}
	path := t.Path
	ft, ok := a.fileTypeFor(path)
	if !ok || !ft.Server {
		x := a.explained[path]
		if x == nil {
			x = &explained{}
			a.explained[path] = x
			shell.Go(a.s, func() (ilsp.Status, error) { return a.b.Explain(path), nil },
				func(st ilsp.Status, _ error) { x.st, x.done = st, true })
		}
		if !x.done || x.st.State == "" || x.st.Extension == "" {
			return "", "", ""
		}
		name := x.st.ExtensionName
		if name == "" {
			name = x.st.Extension
		}
		msg := x.st.Message
		if msg == "" {
			msg = "Install the " + name + " extension (" + x.st.Extension + ") for completion and go to definition"
		}
		return "ⓘ Get " + name, msg, "--fg-muted"
	}
	st, ok := a.statuses[ft.Language]
	if !ok {
		return "", "", ""
	}
	icon, col := "⚠", "--warn"
	switch st.State {
	case "ready":
		icon, col = "●", ""
	case "starting":
		icon, col = "◌", ""
	}
	tip = st.Message
	if tip == "" {
		tip = st.Language + " language server: " + st.State
	}
	return icon + " " + st.Language, tip, col
}

// inlineSuggest is lib/inlineCompletion.ts Controller.update: the editor
// asks after typing; the request goes out after the typing pause
// (completions.debounceMs) unless the text or the cursor changed.
func (a *Area) inlineSuggest(d *doc, p buffer.Pos) {
	a.stopSuggestion(d)
	if !a.setOK || !a.set.Completions.Enabled {
		return
	}
	d.sugVersion = a.version(d)
	seq := d.sugSeq
	d.sugTimer = timerPost(a, msDuration(a.set.Completions.DebounceMs), func() {
		if d.sugSeq != seq || a.docs[d.path] != d {
			return
		}
		a.requestSuggestion(d, p)
	})
}

func (a *Area) requestSuggestion(d *doc, p buffer.Pos) {
	opts := a.set.Completions
	cs := d.ed.Doc().Cursors()
	if !opts.Enabled || len(cs) != 1 || !cs[0].Empty() || cs[0].Head != p || a.version(d) != d.sugVersion {
		return
	}
	prefix, suffix := completionContext(d.ed.Doc().Buffer(), p, opts.ContextLines)
	ctx, cancel := context.WithCancel(context.Background())
	d.sugCancel = cancel
	seq, v := d.sugSeq, d.sugVersion
	path, id := d.path, d.id
	shell.Go(a.s, func() (string, error) {
		return a.b.Complete(ctx, id, completions.Request{Path: path, Prefix: prefix, Suffix: suffix})
	}, func(text string, err error) {
		if d.sugSeq != seq {
			return // superseded or cancelled
		}
		d.sugCancel = nil
		cancel()
		if err != nil {
			if a.set.Completions.Enabled { // turned off meanwhile: not an error worth showing
				a.compError = firstLine(err)
			}
			return
		}
		a.compError = ""
		if a.docs[path] != d || a.version(d) != v {
			return
		}
		d.ed.ShowSuggestion(p, text) // dropped there if the cursor moved
	})
}

// stopSuggestion drops the pending timer and the request in flight.
func (a *Area) stopSuggestion(d *doc) {
	d.sugSeq++
	stopTimer(d.sugTimer)
	d.sugTimer = nil
	if d.sugCancel != nil {
		d.sugCancel() // cancels the Go call's context, which aborts the HTTP request
		d.sugCancel = nil
	}
}

// contextSync is store/editorContext.ts's state.
type contextSync struct {
	key      contextKey // what the snapshot depends on, as last seen
	lastSent *mcptools.EditorSnapshot
	seq      int
}

type contextKey struct {
	tabs   string
	active string
	sel    buffer.Cursor
	ver    uint64
}

// sharesEditor is lib/mcpSettings.ts sharesEditor.
func (a *Area) sharesEditor() bool {
	return a.setOK && a.set.MCPServer.Enabled && a.set.MCPServer.Tools.Editor
}

// watchContext runs each frame: when the open file tabs, the active one or
// its selection changed, a send is scheduled (scheduleEditorContextSync).
func (a *Area) watchContext() {
	if !a.sharesEditor() {
		return
	}
	k := contextKey{}
	for _, t := range a.s.TabsOfKind(files.TabKind) {
		k.tabs += t.Path + "\x00"
		if t.Dirty {
			k.tabs += "*"
		}
	}
	if d := a.activeDoc(); d != nil {
		k.active = d.path
		k.sel = d.ed.Doc().PrimaryCursor()
		k.ver = a.version(d)
	}
	if a.ctx.key == k {
		return
	}
	a.ctx.key = k
	a.ctx.seq++
	seq := a.ctx.seq
	timerPost(a, contextDelay, func() {
		if a.ctx.seq == seq {
			a.sendContext()
		}
	})
}

// Bounds of lib/editorContext.ts.
const (
	maxSelectionChars = 16 * 1024
	maxFiles          = 500
)

// snapshot is lib/editorContext.ts editorContext.
func (a *Area) snapshot() mcptools.EditorSnapshot {
	snap := mcptools.EditorSnapshot{Files: []mcptools.OpenFile{}}
	for _, t := range a.s.TabsOfKind(files.TabKind) {
		if len(snap.Files) == maxFiles {
			break
		}
		snap.Files = append(snap.Files, mcptools.OpenFile{Path: t.Path, Dirty: t.Dirty})
	}
	if d := a.activeDoc(); d != nil {
		snap.Active = d.path
		from, to := d.ed.Doc().PrimaryCursor().Range()
		fl, fc := d.ed.UTF16Pos(from)
		tl, tc := d.ed.UTF16Pos(to)
		sel := &mcptools.Selection{StartLine: fl + 1, StartColumn: fc + 1, EndLine: tl + 1, EndColumn: tc + 1}
		if from != to {
			sel.Text = firstUTF16(d.ed.Doc().Buffer().Slice(from, to), maxSelectionChars)
		}
		snap.Selection = sel
	}
	return snap
}

// sendContext sends the snapshot unless it equals the last one sent.
func (a *Area) sendContext() {
	snap := a.snapshot()
	if a.ctx.lastSent != nil && reflect.DeepEqual(*a.ctx.lastSent, snap) {
		return
	}
	a.ctx.lastSent = &snap
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.UpdateEditorContext(snap) }, func(_ struct{}, err error) {
		if err != nil && a.ctx.lastSent == &snap {
			a.ctx.lastSent = nil // try again with the next change
		}
	})
}

func msDuration(ms int) time.Duration { return time.Duration(ms) * time.Millisecond }
