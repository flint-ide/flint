package agents

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/op"

	"flint/internal/prompts"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The prompt library (store/prompts.ts, commands/promptCommands.ts,
// components/agent/PromptDialog.tsx and PromptList.tsx): Run Prompt… and
// New Prompt…. A chosen prompt only ever fills a chat's draft; the user
// reviews it and presses Send. The "/" picker of the chat input is in
// composer.go.

func (a *Area) registerPromptCommands() {
	a.s.Commands.RegisterAll(
		shell.Command{ID: "agent.runPrompt", Title: "Run Prompt…", Category: "Agent",
			Keywords: "prompt library slash command template review test explain fix claude codex", Run: a.OpenRunPrompt},
		shell.Command{ID: "agent.newPrompt", Title: "New Prompt…", Category: "Agent",
			Keywords: "prompt library slash command template create", Run: a.OpenNewPrompt},
	)
	shell.Subscribe(a.s.Bus, func(e files.EditorOpened) { a.editors[e.Path] = e.Editor })
	shell.Subscribe(a.s.Bus, func(e files.EditorClosed) { delete(a.editors, e.Path) })
}

// LoadPrompts reads the prompts of a workspace folder ("" for none) fresh
// from disk; then gets ok false after an error, which was shown.
func (a *Area) LoadPrompts(root string, then func(lib PromptLibrary, ok bool)) {
	shell.Go(a.s, func() (PromptLibrary, error) { return a.b.ListPrompts(root) }, func(lib PromptLibrary, err error) {
		if err != nil {
			a.s.Toast("Couldn't read the prompts: "+err.Error(), shell.ToastError)
			then(PromptLibrary{}, false)
			return
		}
		then(lib, true)
	})
}

// LastFileTab is the most recent file tab: the active one, else the last
// one visited (back is oldest first); "" for none (lastFileTab).
func LastFileTab(s *shell.Shell) string {
	ids := append([]string{s.ActiveTab()}, reversed(s.BackHistory())...)
	for _, id := range ids {
		if t, ok := s.Tab(id); ok && t.Kind == "file" {
			return id
		}
	}
	return ""
}

// editorInput is the most recent file editor's selection, file and
// problems, with args (store/prompts.ts editorInput).
func (a *Area) editorInput(args map[string]string) PromptInput {
	in := PromptInput{Args: args}
	id := LastFileTab(a.s)
	if id == "" {
		return in
	}
	t, _ := a.s.Tab(id)
	in.File = t.Path
	if ed := a.editors[t.Path]; ed != nil {
		in.Selection = ed.SelectedText()
		in.Problems = ProblemsText(ed.Text(), ed.Diagnostics())
	}
	return in
}

// ExpandPrompt fills a prompt's placeholders from the most recent editor
// and git; then gets ok false after an error, which was shown.
func (a *Area) ExpandPrompt(root string, p prompts.Prompt, args map[string]string, then func(text string, ok bool)) {
	in := a.editorInput(args)
	shell.Go(a.s, func() (string, error) { return a.b.ExpandPrompt(root, p.Name, in) }, func(text string, err error) {
		if err != nil {
			a.s.Toast("Couldn't fill in /"+p.Name+": "+err.Error(), shell.ToastError)
			then("", false)
			return
		}
		then(text, true)
	})
}

// RunPromptInChat puts a prompt, filled in, into the current (or a new)
// chat's draft (runPromptInChat).
func (a *Area) RunPromptInChat(p prompts.Prompt, args map[string]string) {
	root := a.s.ActiveRoot()
	a.ExpandPrompt(root, p, args, func(text string, ok bool) {
		if ok {
			a.Ask(AskRequest{Prompt: text, Root: root, Agent: p.Agent})
		}
	})
}

// promptItem is a picker row for a prompt (PromptList.tsx).
func promptItem(p prompts.Prompt, run func()) shell.PickItem {
	detail := []string{}
	if p.Description != "" {
		detail = append(detail, p.Description)
	}
	if p.Agent != "" {
		detail = append(detail, p.Agent+" only")
	}
	detail = append(detail, SourceLabel(p))
	return shell.PickItem{Label: "/" + p.Name, Detail: strings.Join(detail, " · "), Run: run}
}

// OpenRunPrompt is Run Prompt…: every agent's prompts (one limited to an
// agent opens a chat with it); a prompt with args asks for them first.
func (a *Area) OpenRunPrompt() {
	root := a.s.ActiveRoot()
	var lib *PromptLibrary
	a.s.OpenPicker(shell.Picker{Placeholder: "Run prompt in the agent chat…", Empty: "No matching prompts",
		Query: func(q string, reply func([]shell.PickItem)) {
			rows := func() {
				var items []shell.PickItem
				for _, p := range MatchPrompts(lib.Prompts, strings.TrimPrefix(q, "/"), "", "") {
					items = append(items, promptItem(p, func() {
						a.choosePrompt(p, func(args map[string]string) { a.RunPromptInChat(p, args) }, nil)
					}))
				}
				reply(items)
			}
			if lib != nil {
				rows()
				return
			}
			a.LoadPrompts(root, func(l PromptLibrary, _ bool) {
				lib = &l
				rows()
			})
		}})
}

// choosePrompt runs fill at once for a prompt without args, else after the
// args form (cancelled, if set, runs when it is closed without them).
func (a *Area) choosePrompt(p prompts.Prompt, fill func(args map[string]string), cancelled func()) {
	if len(p.Args) == 0 {
		fill(map[string]string{})
		return
	}
	a.OpenPromptArgs(p, fill, cancelled)
}

// --- the args form (PromptList.tsx PromptArgsForm) ---

type argsForm struct {
	p       prompts.Prompt
	fields  []controls.Input
	cancel  controls.Button
	ok      controls.Button
	focused bool
}

// OpenPromptArgs asks for a prompt's args; Enter in any field or Fill Draft
// gives them to fill, Escape or Cancel goes back (cancelled, if set).
func (a *Area) OpenPromptArgs(p prompts.Prompt, fill func(args map[string]string), cancelled func()) {
	if a.closeDlg != nil {
		a.closeDlg()
	}
	f := &argsForm{p: p, fields: make([]controls.Input, len(p.Args))}
	a.dialog = "args"
	gone := func() {
		a.dialog, a.closeDlg = "", nil
		if cancelled != nil {
			cancelled()
		}
	}
	submit := func() {
		args := map[string]string{}
		for i, name := range p.Args {
			args[name] = f.fields[i].Text()
		}
		if a.closeDlg != nil {
			a.closeDlg()
		}
		fill(args)
	}
	closeFn := a.s.OpenModal(shell.Modal{Title: "/" + p.Name, Width: 480, OnClose: gone, Content: func(gtx C) D {
		if !f.focused && len(f.fields) > 0 {
			f.focused = true
			f.fields[0].Focus(gtx)
			gtx.Execute(op.InvalidateCmd{})
		}
		for i := range f.fields {
			if _, ok := f.fields[i].Submitted(); ok {
				submit()
				return D{}
			}
		}
		if f.cancel.Clicked() {
			a.closeDlg()
			gone()
			return D{}
		}
		if f.ok.Clicked() {
			submit()
			return D{}
		}
		ws := []layout.Widget{func(gtx C) D { return a.wrapped(gtx, p.Description, "--fg-muted", 12) }}
		for i, name := range p.Args {
			ws = append(ws, func(gtx C) D {
				return f.fields[i].Layout(gtx, a.kit, controls.InputProps{Label: name, Size: controls.SM})
			})
		}
		ws = append(ws,
			func(gtx C) D {
				return a.wrapped(gtx, "Fills the draft; nothing is sent until you press Send.", "--fg-muted", 12)
			},
			func(gtx C) D {
				return row(gtx, 6,
					func(gtx C) D {
						return f.cancel.Layout(gtx, a.kit, controls.ButtonProps{Label: "Cancel", Variant: controls.Plain, Size: controls.SM})
					},
					func(gtx C) D {
						return f.ok.Layout(gtx, a.kit, controls.ButtonProps{Label: "Fill Draft", Variant: controls.Primary, Size: controls.SM})
					})
			})
		return column(gtx, 8, ws...)
	}})
	a.closeDlg = func() { closeFn(); a.dialog, a.closeDlg = "", nil }
}

// --- New Prompt… ---

type newPromptForm struct {
	name    controls.Input
	where   controls.Segment
	cancel  controls.Button
	ok      controls.Button
	busy    bool
	focused bool
}

// OpenNewPrompt is New Prompt…: names a prompt and creates it from a
// template, in the repository's .flint folder or the personal folder.
func (a *Area) OpenNewPrompt() {
	if a.closeDlg != nil {
		a.closeDlg()
	}
	root := a.s.ActiveRoot()
	f := &newPromptForm{}
	f.where.Value = "repository"
	if root == "" {
		f.where.Value = "personal"
	}
	a.dialog = "prompt"
	closeFn := a.s.OpenModal(shell.Modal{Title: "New Prompt", Width: 480, OnClose: func() { a.dialog, a.closeDlg = "", nil },
		Content: func(gtx C) D {
			if !f.focused {
				f.focused = true
				f.name.Focus(gtx)
				gtx.Execute(op.InvalidateCmd{})
			}
			name := strings.TrimSpace(f.name.Text())
			valid := ValidPromptName(name)
			problem := ""
			if name != "" && !valid {
				problem = "Letters, digits, - and _ only, starting with a letter or digit."
			}
			personal := f.where.Value == "personal"
			create := func() {
				if !valid || f.busy {
					return
				}
				f.busy = true
				a.CreatePrompt(root, personal, name, func(ok bool) {
					f.busy = false
					if ok && a.closeDlg != nil {
						a.closeDlg()
					}
				})
			}
			if _, ok := f.name.Submitted(); ok {
				create()
			}
			if f.cancel.Clicked() && a.closeDlg != nil {
				a.closeDlg()
				return D{}
			}
			if f.ok.Clicked() {
				create()
			}
			desc := "Only you, in every folder"
			if !personal {
				desc = ".flint/prompts, shared with the team through the repository"
			}
			return column(gtx, 10,
				func(gtx C) D {
					return f.name.Layout(gtx, a.kit, controls.InputProps{Label: "Name (typed after /)", Placeholder: "review-api", Error: problem})
				},
				func(gtx C) D {
					return f.where.Layout(gtx, a.kit, controls.SegmentProps{Options: []controls.SegmentOption{
						{Value: "repository", Label: "Repository", Disabled: root == ""},
						{Value: "personal", Label: "Personal"},
					}})
				},
				func(gtx C) D { return a.wrapped(gtx, desc, "--fg-muted", 12) },
				func(gtx C) D {
					return row(gtx, 6,
						func(gtx C) D {
							return f.cancel.Layout(gtx, a.kit, controls.ButtonProps{Label: "Cancel", Variant: controls.Plain, Size: controls.SM})
						},
						func(gtx C) D {
							return f.ok.Layout(gtx, a.kit, controls.ButtonProps{Label: "Create and Open", Variant: controls.Primary, Size: controls.SM, Disabled: !valid || f.busy})
						})
				})
		}})
	a.closeDlg = func() { closeFn(); a.dialog, a.closeDlg = "", nil }
}

// CreatePrompt writes a prompt file from a template and opens it
// (createPrompt); done gets whether it worked (an error was shown).
func (a *Area) CreatePrompt(root string, personal bool, name string, done func(ok bool)) {
	shell.Go(a.s, func() (string, error) { return a.b.CreatePrompt(root, personal, name) }, func(path string, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			done(false)
			return
		}
		a.s.Bus.Publish(files.OpenFileRequest{Path: path})
		done(true)
	})
}
