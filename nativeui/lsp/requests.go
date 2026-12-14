package lsp

// The language server's requests from a file editor (lib/lsp.ts
// lspExtension with lib/lspLocal.ts's client, which has every method):
// navigation, usages, rename, code actions, formatting, organize imports,
// outline, signature help, completion and hover, and applying a workspace
// edit (store/lspEdits.ts). Each request first sends pending edits (flush)
// and runs off the UI goroutine; an answer for an editor that was closed
// or detached meanwhile is dropped.

import (
	"image"
	"strings"

	"gioui.org/f32"

	ilsp "flint/internal/lsp"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// setHooks sets the language server's editor hooks (the keymap of
// lib/lsp.ts; the local client has every feature, so every key is bound).
func (a *Area) setHooks(d *doc) {
	h := &d.ed.Hooks
	h.Definition = func(p buffer.Pos) { a.definition(d, p) }
	h.FindUsages = func(p buffer.Pos) { a.findUsages(d, p) }
	h.Implementation = func(p buffer.Pos) {
		a.navigate(d, p, a.b.Implementation, "No implementations found")
	}
	h.TypeDefinition = func(p buffer.Pos) {
		a.navigate(d, p, a.b.TypeDefinition, "No type definition found")
	}
	h.Rename = func(p buffer.Pos) { a.startRename(d, p) }
	h.CodeActions = func(from, to buffer.Pos, _ f32.Point) { a.codeActions(d, from, to, menuKinds) }
	h.Format = func() { a.Format(d.path, false, nil) }
	h.OrganizeImports = func() { a.OrganizeImports(d.path, false, nil) }
	h.Outline = func() { a.outline(d) }
	h.ProblemsPanel = func() { a.problems(d) }
	h.Complete = func(p buffer.Pos, explicit bool) { a.complete(d, p) }
	h.Hover = func(p buffer.Pos) { a.hover(d, p) }
	h.Signature = func(p buffer.Pos, explicit bool) { a.signature(d, explicit) }
}

func (a *Area) clearHooks(d *doc) {
	h := &d.ed.Hooks
	h.Definition, h.FindUsages, h.Implementation, h.TypeDefinition, h.Rename = nil, nil, nil, nil, nil
	h.CodeActions, h.Format, h.OrganizeImports, h.Outline, h.ProblemsPanel = nil, nil, nil, nil, nil
	h.Complete, h.Hover, h.Signature = nil, nil, nil
}

// live reports whether d is still the attached editor of its file.
func (a *Area) live(d *doc) bool { return a.docs[d.path] == d && d.on }

// request runs work after the pending edits were sent, then done on the UI
// goroutine if d is still live.
func request[T any](a *Area, d *doc, work func() (T, error), done func(T, error)) {
	a.flush(d)
	shell.Go(a.s, func() (T, error) {
		a.q.wait()
		return work()
	}, func(v T, err error) {
		if a.live(d) {
			done(v, err)
		}
	})
}

func (a *Area) notify(msg string) { a.s.Toast(msg, shell.ToastInfo) }

func (a *Area) version(d *doc) uint64 { return d.ed.Doc().Buffer().Version() }

// symbolAt is the word at p (lib/lsp.ts symbolAt).
func symbolAt(d *doc, p buffer.Pos) string {
	from, to, _ := wordAt(d.ed.Doc().Buffer().Line(p.Line), p)
	return d.ed.Doc().Buffer().Slice(from, to)
}

// locations shows a request's answer: one jumps there, several are listed.
func (a *Area) locations(d *doc, p buffer.Pos, locs []ilsp.Location, err error, nothing string) {
	switch {
	case err != nil:
		a.notify(err.Error())
	case len(locs) == 0:
		a.notify(nothing)
	case len(locs) == 1:
		a.GoTo(locs[0].Path, locs[0].Range)
	default:
		a.showUsages(locs, symbolAt(d, p))
	}
}

// definition is lib/lsp.ts goToDefinition (Mod-b, F12, Mod+click).
func (a *Area) definition(d *doc, p buffer.Pos) {
	a.navigate(d, p, a.b.Definition, "No definition found")
}

// navigate is lib/lsp.ts navigate.
func (a *Area) navigate(d *doc, p buffer.Pos, call func(string, int, int) ([]ilsp.Location, error), nothing string) {
	line, char := d.ed.UTF16Pos(p)
	request(a, d, func() ([]ilsp.Location, error) { return call(d.path, line, char) },
		func(locs []ilsp.Location, err error) { a.locations(d, p, locs, err, nothing) })
}

// findUsages is lib/lsp.ts findUsages: every result is listed, even one.
func (a *Area) findUsages(d *doc, p buffer.Pos) {
	line, char := d.ed.UTF16Pos(p)
	request(a, d, func() ([]ilsp.Location, error) { return a.b.References(d.path, line, char) },
		func(locs []ilsp.Location, err error) {
			switch {
			case err != nil:
				a.notify(err.Error())
			case len(locs) == 0:
				a.notify("No usages found")
			default:
				a.showUsages(locs, symbolAt(d, p))
			}
		})
}

// GoTo opens path with r's start line in view and r selected when it is on
// one line (FileView.tsx goTo, the usages and symbol pickers' choose).
func (a *Area) GoTo(path string, r ilsp.Range) {
	if d := a.docs[path]; d != nil {
		a.s.Bus.Publish(files.OpenFileRequest{Path: path, Line: r.Start.Line + 1})
		a.selectRange(d, r)
		return
	}
	a.goTo[path] = r
	a.s.Bus.Publish(files.OpenFileRequest{Path: path, Line: r.Start.Line + 1})
}

// selectRange puts the cursor at r's start, selecting to its end when r is
// on one line (store/editor.ts openFile's {line, from, to}).
func (a *Area) selectRange(d *doc, r ilsp.Range) {
	from := d.ed.PosFromUTF16(r.Start.Line, r.Start.Character)
	to := from
	if r.End.Line == r.Start.Line {
		to = d.ed.PosFromUTF16(r.End.Line, r.End.Character)
	}
	doc := d.ed.Doc()
	doc.Seal()
	doc.SetCursors([]buffer.Cursor{{Anchor: from, Head: to, Goal: -1}}, 0)
	doc.Seal()
	d.ed.RevealCursor()
	d.ed.Focus()
}

// startRename is lib/lsp.ts startRename: the server says what a rename
// here would rename, then the prompt asks for the new name.
func (a *Area) startRename(d *doc, p buffer.Pos) {
	line, char := d.ed.UTF16Pos(p)
	v := a.version(d)
	request(a, d, func() (ilsp.RenameTarget, error) { return a.b.PrepareRename(d.path, line, char) },
		func(t ilsp.RenameTarget, err error) {
			if err != nil {
				a.notify(err.Error())
				return
			}
			if a.version(d) != v {
				return // edited meanwhile
			}
			buf := d.ed.Doc().Buffer()
			var value string
			if t.Known {
				from := d.ed.PosFromUTF16(t.Range.Start.Line, t.Range.Start.Character)
				to := d.ed.PosFromUTF16(t.Range.End.Line, t.Range.End.Character)
				value = t.Placeholder
				if value == "" {
					value = buf.Slice(from, to)
				}
			} else {
				from, to, ok := wordAt(buf.Line(p.Line), p)
				if !ok {
					a.notify("Nothing to rename here: put the cursor on a name")
					return
				}
				value = buf.Slice(from, to)
			}
			a.renamePrompt(d, p, v, value)
		})
}

// renamePrompt asks for the new name. The web editor shows an input at the
// symbol, filled with the old name and selected; here it is the shell's
// prompt, the same way.
func (a *Area) renamePrompt(d *doc, p buffer.Pos, v uint64, old string) {
	a.s.Prompt(shell.PromptOptions{Title: "Rename " + old, Placeholder: "New name for " + old, Value: old, OKLabel: "Rename",
		Done: func(value string, ok bool) {
			name := strings.TrimSpace(value)
			if !ok || name == "" || name == old {
				d.ed.Focus()
				return
			}
			if a.version(d) != v {
				return // the prompt closes on any edit in the web UI
			}
			a.submitRename(d, p, old, name)
		}})
}

// submitRename is lib/lsp.ts submitRename.
func (a *Area) submitRename(d *doc, p buffer.Pos, old, name string) {
	d.ed.Focus()
	line, char := d.ed.UTF16Pos(p)
	request(a, d, func() (ilsp.WorkspaceEdit, error) { return a.b.Rename(d.path, line, char, name) },
		func(e ilsp.WorkspaceEdit, err error) {
			switch {
			case err != nil:
				a.notify(err.Error())
			case len(e.Files) == 0:
				a.notify("The language server found nothing to rename")
			default:
				a.ApplyWorkspaceEdit(e, "Renamed "+old+" to "+name, nil)
			}
		})
}

// codeActions is lib/lsp.ts codeActions: the quick-fix menu for [from, to).
// Extensions' quick fixes (lib/editorDecorations.ts) are not in the native
// window yet.
// QuickFixesAt asks other areas for the quick fixes they attach at a
// place of a file, to share the quick-fix menu (lib/lsp.ts codeActions,
// extensionQuickFixes). It is published on the UI goroutine before the
// language server is asked; a subscriber (shell.SubscribeDirect) calls Add
// for each fix before Publish returns.
type QuickFixesAt struct {
	Path string
	At   buffer.Pos
	Add  func(shell.MenuItem)
}

func (a *Area) codeActions(d *doc, from, to buffer.Pos, only []string) {
	fl, fc := d.ed.UTF16Pos(from)
	tl, tc := d.ed.UTF16Pos(to)
	rng := ilsp.Range{Start: ilsp.Position{Line: fl, Character: fc}, End: ilsp.Position{Line: tl, Character: tc}}
	v := a.version(d)
	menu := len(only) == len(menuKinds)
	// Fixes that extensions attached to their marks here share the menu.
	var extra []shell.MenuItem
	a.s.Bus.Publish(QuickFixesAt{Path: d.path, At: from, Add: func(m shell.MenuItem) { extra = append(extra, m) }})
	request(a, d, func() ([]ilsp.CodeAction, error) { return a.b.CodeActions(d.path, rng, only) },
		func(actions []ilsp.CodeAction, err error) {
			if err != nil {
				if len(extra) == 0 {
					a.notify(err.Error())
					return
				}
				actions = nil
			}
			if a.version(d) != v {
				return
			}
			if len(actions) == 0 && len(extra) == 0 {
				if menu {
					a.notify("No quick fixes or refactorings here")
				} else {
					a.notify("The language server has no quick fix here")
				}
				return
			}
			var items []shell.MenuItem
			for _, act := range sortCodeActions(actions) {
				items = append(items, shell.MenuItem{Label: act.Title, Hint: act.Disabled, Disabled: act.Disabled != "",
					Run: func() { a.runCodeAction(d, act) }})
			}
			items = append(items, extra...)
			a.menuAt = a.caretPoint(d)
			a.openMenu(items)
			a.menuAt = nil
		})
}

// caretPoint is where a menu for d opens: under its cursor, in window
// coordinates (lib/lsp.ts coordsAtPos), when d is the active tab's editor.
func (a *Area) caretPoint(d *doc) *image.Point {
	if a.activeDoc() != d {
		return nil
	}
	r := d.ed.PosRect(d.ed.Doc().PrimaryCursor().Head)
	if r.Empty() && r.Min == (image.Point{}) {
		return nil
	}
	pt := a.s.TabContentOrigin().Add(image.Pt(r.Min.X, r.Max.Y))
	return &pt
}

// runCodeAction is lib/lsp.ts runCodeAction.
func (a *Area) runCodeAction(d *doc, act ilsp.CodeAction) {
	v := a.version(d)
	request(a, d, func() (ilsp.WorkspaceEdit, error) { return a.b.ApplyCodeAction(d.path, act.ID) },
		func(e ilsp.WorkspaceEdit, err error) {
			switch {
			case err != nil:
				a.notify(err.Error())
			case a.version(d) != v:
				a.notify("The file changed while the language server was working. Try again")
			case len(e.Files) > 0:
				a.ApplyWorkspaceEdit(e, act.Title, nil)
			}
		})
}

// Format formats the file's editor through its language server (lib/lsp.ts
// format; Mod-Alt-l, Shift-Alt-f); quiet leaves errors unsaid. done, if
// set, gets false when nothing was done.
func (a *Area) Format(path string, quiet bool, done func(bool)) {
	d := a.docs[path]
	if d == nil || !d.on {
		if done != nil {
			done(false)
		}
		return
	}
	v := a.version(d)
	request(a, d, func() ([]ilsp.TextEdit, error) { return a.b.Format(d.path, d.tabSize, d.insertSpaces) },
		func(edits []ilsp.TextEdit, err error) {
			ok := false
			switch {
			case err != nil:
				if !quiet {
					a.notify(err.Error())
				}
			case a.version(d) != v: // typed meanwhile: the edits no longer fit
			default:
				d.ed.ApplyEdits(toEdits(d.ed, edits))
				ok = true
			}
			if done != nil {
				done(ok)
			}
		})
}

// OrganizeImports is lib/lsp.ts organizeImports (Shift-Alt-o): only the
// edits of this file are applied.
func (a *Area) OrganizeImports(path string, quiet bool, done func(bool)) {
	d := a.docs[path]
	if d == nil || !d.on {
		if done != nil {
			done(false)
		}
		return
	}
	v := a.version(d)
	request(a, d, func() (ilsp.WorkspaceEdit, error) { return a.b.OrganizeImports(d.path) },
		func(e ilsp.WorkspaceEdit, err error) {
			ok := false
			switch {
			case err != nil:
				if !quiet {
					a.notify(err.Error())
				}
			case a.version(d) != v:
			default:
				here := 0
				for _, f := range e.Files {
					if f.Path == d.path {
						here++
						d.ed.ApplyEdits(toEdits(d.ed, f.Edits))
					}
				}
				if here == 0 && !quiet {
					a.notify("Imports are already in order")
				}
				ok = true
			}
			if done != nil {
				done(ok)
			}
		})
}

// signature is lib/lsp.ts signature/showSignature: after a trigger
// character (80 ms later) or at once on Mod-Shift-Space.
func (a *Area) signature(d *doc, explicit bool) {
	stopTimer(d.sigTimer)
	if explicit {
		a.showSignature(d, true)
		return
	}
	d.sigTimer = timerPost(a, signatureDelay, func() {
		if a.live(d) {
			a.showSignature(d, false)
		}
	})
}

func (a *Area) showSignature(d *doc, explicit bool) {
	p := d.ed.Doc().PrimaryCursor().Head
	line, char := d.ed.UTF16Pos(p)
	v := a.version(d)
	request(a, d, func() (ilsp.SignatureHelp, error) { return a.b.SignatureHelp(d.path, line, char) },
		func(h ilsp.SignatureHelp, err error) {
			if a.version(d) != v || d.ed.Doc().PrimaryCursor().Head != p {
				return
			}
			help := signatureHelp(h)
			if err != nil || help == nil { // not ready, not installed: no popup
				d.ed.ShowSignature(nil)
				if explicit {
					a.notify("No parameter info here")
				}
				return
			}
			d.ed.ShowSignature(help)
		})
}

// complete is lib/lsp.ts complete; the editor already decided that the
// typing asks (a word or one of . : > " ' /).
func (a *Area) complete(d *doc, p buffer.Pos) {
	line, char := d.ed.UTF16Pos(p)
	request(a, d, func() (ilsp.CompletionList, error) { return a.b.Completion(d.path, line, char) },
		func(list ilsp.CompletionList, err error) {
			if err != nil || len(list.Items) == 0 {
				return // server not ready / not installed: plain editing still works
			}
			from := wordBefore(d.ed.Doc().Buffer().Line(p.Line), p)
			if e := list.Items[0].Edit; e != nil {
				from = d.ed.PosFromUTF16(e.Range.Start.Line, e.Range.Start.Character)
			}
			d.ed.ShowCompletions(from, completionItems(list), list.Incomplete)
		})
}

// hover is lib/lsp.ts hover (after the pointer rested 350 ms).
func (a *Area) hover(d *doc, p buffer.Pos) {
	line, char := d.ed.UTF16Pos(p)
	request(a, d, func() (string, error) { return a.b.Hover(d.path, line, char) },
		func(text string, err error) {
			if err == nil && text != "" {
				d.ed.ShowHover(p, text)
			}
		})
}

// ApplyWorkspaceEdit is store/lspEdits.ts applyWorkspaceEdit: files without
// an editor are changed on disk first (the part that can fail), then the
// open ones in their editors, as one undoable step each. done, if set,
// gets false when a file could not be changed (a toast says which).
func (a *Area) ApplyWorkspaceEdit(e ilsp.WorkspaceEdit, what string, done func(bool)) {
	if len(e.Files) == 0 {
		if done != nil {
			done(true)
		}
		return
	}
	var disk []ilsp.FileEdit
	for _, f := range e.Files {
		if a.docs[f.Path] == nil {
			disk = append(disk, f)
		}
	}
	shell.Go(a.s, func() (struct{}, error) {
		for i, f := range disk {
			if err := a.b.ApplyToDisk(f.Path, f.Edits); err != nil {
				changed := ""
				if i > 0 {
					changed = " " + plural(i, "other file was", "other files were") + " already changed: review them in the Commit panel."
				}
				return struct{}{}, &stopped{msg: what + " stopped at " + f.Path + ": " + err.Error() + "." + changed}
			}
		}
		return struct{}{}, nil
	}, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			if done != nil {
				done(false)
			}
			return
		}
		paths := map[string]bool{}
		for _, f := range e.Files {
			paths[f.Path] = true
			if d := a.docs[f.Path]; d != nil {
				d.ed.ApplyEdits(toEdits(d.ed, f.Edits))
			}
		}
		// One file is the editor in front of the user: the change is the feedback.
		if len(paths) > 1 {
			a.notify(what + ": " + editSummary(e.Files))
		}
		if done != nil {
			done(true)
		}
	})
}

type stopped struct{ msg string }

func (s *stopped) Error() string { return s.msg }
