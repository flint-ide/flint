package workflows

import (
	"path/filepath"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	fw "flint/internal/features/workflows"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/workflows/cards"
)

// dialog is the open dialog: Run Workflow…, New Workflow…, Send back… or
// a schedule's review.
type dialog struct {
	kind    string
	content func(C) D
	close   func()
}

func (a *Area) openDialog(kind string, m shell.Modal) {
	a.CloseDialog()
	d := &dialog{kind: kind, content: m.Content}
	a.dlg = d
	m.OnClose = func() {
		if a.dlg == d {
			a.dlg = nil
		}
	}
	d.close = a.s.OpenModal(m)
}

// Dialog is the open dialog's kind ("" for none).
func (a *Area) Dialog() string {
	if a.dlg == nil {
		return ""
	}
	return a.dlg.kind
}

// CloseDialog closes the open dialog.
func (a *Area) CloseDialog() {
	if d := a.dlg; d != nil {
		a.dlg = nil
		if d.close != nil {
			d.close()
		}
	}
}

// form is what the dialogs share.
type form struct {
	err     string
	busy    bool
	focused bool
	cancel  controls.Button
	ok      controls.Button
}

func (f *form) actions(gtx C, u *cards.UI, label string, disabled bool, close func()) (D, bool) {
	if f.cancel.Clicked() {
		close()
	}
	clicked := f.ok.Clicked() && !disabled
	return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
		return cards.Row(gtx, 6,
			func(gtx C) D {
				return f.cancel.Layout(gtx, u.K, controls.ButtonProps{Label: "Cancel", Variant: controls.Plain, Size: controls.SM})
			},
			func(gtx C) D {
				return f.ok.Layout(gtx, u.K, controls.ButtonProps{Label: label, Variant: controls.Primary, Size: controls.SM, Disabled: disabled})
			})
	}), clicked
}

func errLine(u *cards.UI, msg string) layout.Widget {
	return func(gtx C) D {
		if msg == "" {
			return D{}
		}
		return u.Wrapped(gtx, msg, "--danger", 12)
	}
}

func help(u *cards.UI, msg string) layout.Widget {
	return func(gtx C) D { return u.Wrapped(gtx, msg, "--fg-muted", 12) }
}

// ---- Run Workflow…

type runForm struct {
	form
	dir, initial string
	workflow     controls.Select
	agent        controls.Select
	task         controls.TextArea
	repos        cards.Pool[controls.Checkbox]
	self         controls.Checkbox
	agents       []string
	fallback     string
	models       []fw.StepModelView
	modelsFor    string
	w            widgets
	stepPick     int
}

// OpenRunDialog is Run Workflow…: the workflow with its steps, what should
// be done and the agent; Start opens the run's tab.
func (a *Area) OpenRunDialog(workflow, folder string) {
	dir := folder
	if dir == "" {
		dir = a.s.ActiveRoot()
	}
	if dir == "" {
		a.s.Toast("Open a folder first: a workflow runs in a branch and worktree of it", shell.ToastError)
		return
	}
	a.s.ShowPanel(PanelID)
	a.LoadList(dir)
	f := &runForm{dir: dir, initial: workflow, repos: cards.Pool[controls.Checkbox]{}, w: newWidgets(), stepPick: -1}
	f.self.Checked = true
	type agentsRead struct {
		list     []string
		fallback string
	}
	shell.Go(a.s, func() (agentsRead, error) {
		l, fb := a.b.Agents()
		return agentsRead{l, fb}, nil
	}, func(r agentsRead, _ error) { f.agents, f.fallback = r.list, r.fallback })
	a.openDialog("run", shell.Modal{Title: "Run Workflow", Width: 640, Content: func(gtx C) D { return a.runForm(gtx, f) }})
}

func (a *Area) runForm(gtx C, f *runForm) D {
	u := a.u
	l, lerr := a.Listed(f.dir)
	var list []fw.WorkflowView
	if l != nil {
		list = l.Workflows
	}
	if f.workflow.Changed() {
		f.initial = f.workflow.Value
	}
	picked := PickWorkflow(list, f.initial)
	f.workflow.Value = picked
	var wf *fw.WorkflowView
	for i := range list {
		if list[i].Name == picked {
			wf = &list[i]
		}
	}
	if f.agent.Changed() {
		f.err = ""
	}
	chosen := firstNonEmpty(f.agent.Value, f.fallback)
	f.agent.Value = chosen
	// The model each step would run on with the chosen agent.
	if key := picked + "\x00" + chosen; wf != nil && Usable(*wf) && key != f.modelsFor {
		f.modelsFor, f.models = key, nil
		dir, name, agent := f.dir, picked, chosen
		shell.Go(a.s, func() ([]fw.StepModelView, error) { return a.b.StepModels(dir, name, agent) }, func(m []fw.StepModelView, err error) {
			if err == nil && f.modelsFor == key {
				f.models = m
			}
		})
	}
	if f.task.Changed() {
		f.err = ""
	}
	others := OtherFolders(a.s.Workspace().Roots, f.dir)
	problem := TaskProblem(f.task.Text())
	ready := !f.busy && wf != nil && problem == "" && chosen != ""
	submit := func() {
		if !ready {
			return
		}
		var repos []string
		for _, o := range others {
			if f.repos.Get(o).Checked {
				repos = append(repos, o)
			}
		}
		f.busy, f.err = true, ""
		a.StartRun(fw.StartRequest{Dir: f.dir, Repos: repos, Workflow: wf.Name, Description: f.task.Text(), Agent: chosen}, func(err string) {
			f.busy = false
			if f.err = err; err == "" && a.Dialog() == "run" {
				a.CloseDialog()
			}
		})
	}
	if _, ok := f.task.Submitted(); ok {
		submit()
	}
	ws := []layout.Widget{}
	if len(list) == 0 {
		msg := "Loading the workflows…"
		switch {
		case lerr != "":
			msg = lerr
		case l != nil:
			msg = "No workflow is offered for this folder."
		}
		ws = append(ws, func(gtx C) D { return u.Field(gtx, "Workflow", help(u, msg), "") })
	} else {
		opts := make([]controls.Option, len(list))
		for i, w := range list {
			hint := w.Problem
			if hint == "" {
				var parts []string
				for _, p := range []string{w.Description, SourceLabel(w.Source)} {
					if p != "" {
						parts = append(parts, p)
					}
				}
				hint = strings.Join(parts, " · ")
			}
			opts[i] = controls.Option{Value: w.Name, Label: w.Name, Disabled: !Usable(w), Hint: hint}
		}
		desc := ""
		if wf != nil {
			desc = wf.Description
		}
		ws = append(ws, func(gtx C) D {
			return u.Field(gtx, "Workflow", func(gtx C) D {
				return f.workflow.Layout(gtx, u.K, controls.SelectProps{Options: opts, Block: true, Size: controls.SM})
			}, desc)
		})
	}
	if wf != nil {
		notes := map[string]string{}
		var modelNotes []string
		off := false
		for _, m := range f.models {
			for _, s := range wf.Steps {
				if s.ID == m.Step {
					if n := PreviewModel(m, s.Model); n != "" {
						notes[s.ID] = n
					}
				}
			}
			off = off || m.Off
			if m.Note != "" && !m.Off {
				modelNotes = append(modelNotes, m.Note)
			}
		}
		steps := wf.Steps
		ws = append(ws, func(gtx C) D {
			return u.Field(gtx, "What it does ("+StepCount(len(steps))+", one after the other)", func(gtx C) D {
				return a.stepFlow(gtx, f.w, "preview", steps, chosen, nil, -1, notes, nil)
			}, "")
		})
		if off {
			ws = append(ws, help(u, "Every step runs on the agent's model (Settings ▸ Workflows)."))
		}
		if len(modelNotes) > 0 {
			ws = append(ws, help(u, strings.Join(modelNotes, " ")))
		}
	}
	ws = append(ws, func(gtx C) D {
		if !f.focused {
			f.focused = true
			f.task.Focus(gtx)
			gtx.Execute(op.InvalidateCmd{}) // the focus applies on the next frame
		}
		return f.task.Layout(gtx, u.K, controls.TextAreaProps{Size: controls.SM, Label: "What should be done?",
			Placeholder: "Describe the change you want. Every step of the workflow gets this text.", SubmitOnMod: true})
	})
	if len(f.agents) == 0 {
		ws = append(ws, func(gtx C) D {
			return u.Field(gtx, "Agent", help(u, "No agent installed (claude, codex or a custom agent in Settings ▸ Agents)"), "")
		})
	} else {
		names := f.agents
		if chosen != "" && !slices.Contains(names, chosen) {
			names = append(slices.Clone(names), chosen)
		}
		opts := make([]controls.Option, len(names))
		for i, n := range names {
			opts[i] = controls.Option{Value: n, Label: n}
			if n == f.fallback {
				opts[i].Hint = "default"
			}
		}
		ws = append(ws, func(gtx C) D {
			return u.Field(gtx, "Agent", func(gtx C) D {
				return f.agent.Layout(gtx, u.K, controls.SelectProps{Options: opts, Block: true, Size: controls.SM})
			}, "It takes every step that names no agent of its own.")
		})
	}
	if len(others) > 0 {
		ws = append(ws, func(gtx C) D {
			rows := []layout.Widget{func(gtx C) D {
				f.self.Checked = true
				return f.self.Layout(gtx, u.K, controls.CheckboxProps{Label: filepath.Base(f.dir) + " (the folder you started from)", Disabled: true})
			}}
			any := false
			for _, o := range others {
				c := f.repos.Get(o)
				any = any || c.Checked
				rows = append(rows, func(gtx C) D { return c.Layout(gtx, u.K, controls.CheckboxProps{Label: filepath.Base(o)}) })
			}
			note := "Check another open folder to run in several repositories at once."
			if any {
				note = "One run works in all the checked repositories at once, each on its own branch; the agent must be Claude Code. A step can name the repositories it works in (repos: or repo:)."
			}
			return u.Field(gtx, "Repositories", func(gtx C) D { return cards.Column(gtx, 4, rows...) }, note)
		})
	}
	ws = append(ws, help(u, WhereItRuns(filepath.Base(f.dir))+" You can stop, send back or approve from the run tab."), errLine(u, f.err))
	label := "Start"
	if f.busy {
		label = "Starting…"
	}
	ws = append(ws, func(gtx C) D {
		d, ok := f.actions(gtx, u, label, !ready, a.CloseDialog)
		if ok {
			submit()
		}
		return d
	})
	return cards.Column(gtx, 10, ws...)
}

// ---- New Workflow…

type newForm struct {
	form
	dir  string
	name controls.Input
}

// OpenNewDialog is New Workflow…: a name; the file is made in the active
// folder and opens in the editor.
func (a *Area) OpenNewDialog() {
	dir := a.s.ActiveRoot()
	if dir == "" {
		a.s.Toast("Open a folder first: a workflow file is written into its .flint/workflows", shell.ToastError)
		return
	}
	a.s.ShowPanel(PanelID)
	f := &newForm{dir: dir}
	u := a.u
	a.openDialog("new", shell.Modal{Title: "New Workflow", Content: func(gtx C) D {
		if !f.focused {
			f.focused = true
			f.name.Focus(gtx)
			gtx.Execute(op.InvalidateCmd{}) // the focus applies on the next frame
		}
		if f.name.Changed() {
			f.err = ""
		}
		name := f.name.Text()
		problem := ""
		if name != "" {
			problem = NameProblem(name)
		}
		valid := name != "" && problem == ""
		create := func() {
			if !valid || f.busy {
				return
			}
			f.busy = true
			a.CreateWorkflow(dir, name, func(err string) {
				f.busy = false
				if f.err = err; err == "" && a.Dialog() == "new" {
					a.CloseDialog()
				}
			})
		}
		if _, ok := f.name.Submitted(); ok {
			create()
		}
		shown := name
		if problem != "" || shown == "" {
			shown = "name"
		}
		return cards.Column(gtx, 10,
			func(gtx C) D {
				return f.name.Layout(gtx, u.K, controls.InputProps{Label: "Name", Placeholder: "plan-build-review", Error: problem})
			},
			help(u, "Lowercase letters, digits and dashes. Flint writes a starter file to .flint/workflows/"+shown+".md in "+filepath.Base(dir)+", shares it through git with your team, and opens it so you can change the steps."),
			errLine(u, f.err),
			func(gtx C) D {
				d, ok := f.actions(gtx, u, "Create and Open", !valid || f.busy, a.CloseDialog)
				if ok {
					create()
				}
				return d
			})
	}})
}

// ---- Send back…

type sendBackForm struct {
	form
	step controls.Select
	note controls.TextArea
}

// OpenSendBack is Send back…: the step to take again and a note.
func (a *Area) OpenSendBack(id string) {
	f := &sendBackForm{}
	u := a.u
	a.openDialog("sendBack", shell.Modal{Title: "Send back", Content: func(gtx C) D {
		r := a.Run(id)
		if r == nil {
			return u.Text(gtx, "This run is not in the list any more.", "--fg-muted", 13)
		}
		choices := SendBackChoices(*r)
		if !slices.ContainsFunc(choices, func(c SendBackChoice) bool { return c.ID == f.step.Value }) {
			f.step.Value = DefaultSendBack(*r)
		}
		if f.note.Changed() {
			f.err = ""
		}
		problem := NoteProblem(f.note.Text())
		ready := !f.busy && f.step.Value != "" && problem == ""
		submit := func() {
			if !ready {
				return
			}
			f.busy = true
			a.SendBack(id, f.step.Value, f.note.Text(), func(err string) {
				f.busy = false
				if f.err = err; err == "" && a.Dialog() == "sendBack" {
					a.CloseDialog()
				}
			})
		}
		opts := make([]controls.Option, len(choices))
		for i, c := range choices {
			opts[i] = controls.Option{Value: c.ID, Label: SendBackLabel(c)}
		}
		label := "Send Back"
		if f.busy {
			label = "Sending…"
		}
		return cards.Column(gtx, 10,
			func(gtx C) D {
				return u.Field(gtx, "Take again from", func(gtx C) D {
					if len(choices) == 0 {
						return u.Text(gtx, "This run has no step to send back to.", "--fg-muted", 12)
					}
					return f.step.Layout(gtx, u.K, controls.SelectProps{Options: opts, Block: true, Size: controls.SM})
				}, "This step and the ones after it are taken again.")
			},
			func(gtx C) D {
				if !f.focused {
					f.focused = true
					f.note.Focus(gtx)
					gtx.Execute(op.InvalidateCmd{}) // the focus applies on the next frame
				}
				return f.note.Layout(gtx, u.K, controls.TextAreaProps{Size: controls.SM, Label: "Note for the agent", Placeholder: "What should be different this time?", Error: problem})
			},
			errLine(u, f.err),
			func(gtx C) D {
				d, ok := f.actions(gtx, u, label, !ready, a.CloseDialog)
				if ok {
					submit()
				}
				return d
			})
	}})
}

// ---- a changed schedule

type reviewForm struct {
	form
	w    widgets
	list widget.List
}

// OpenScheduleReview is Review and accept…: the schedule's workflow as it
// is now, and the button that accepts it.
func (a *Area) OpenScheduleReview(s fw.ScheduleView) {
	a.LoadList(s.Folder)
	f := &reviewForm{w: newWidgets()}
	u := a.u
	a.openDialog("schedule", shell.Modal{Title: "Review " + s.Name, Width: 640, Content: func(gtx C) D {
		l, lerr := a.Listed(s.Folder)
		var wf *fw.WorkflowView
		if l != nil {
			for i := range l.Workflows {
				if l.Workflows[i].Name == s.Workflow {
					wf = &l.Workflows[i]
				}
			}
		}
		accept := func() {
			if f.busy {
				return
			}
			f.busy = true
			a.AcceptSchedule(s.Name, func(err string) {
				f.busy = false
				if f.err = err; err == "" && a.Dialog() == "schedule" {
					a.CloseDialog()
				}
			})
		}
		label := "Accept and run on schedule"
		if f.busy {
			label = "Accepting…"
		}
		ws := []layout.Widget{help(u, ScheduleChangedNote)}
		if wf != nil {
			steps := wf.Steps
			ws = append(ws, func(gtx C) D {
				return u.Field(gtx, s.Workflow+" now ("+StepCount(len(steps))+", one after the other)", func(gtx C) D {
					return a.stepFlow(gtx, f.w, "review", steps, s.Agent, nil, -1, nil, nil)
				}, "")
			})
			if wf.Problem != "" {
				ws = append(ws, errLine(u, wf.Problem))
			}
		} else {
			msg := "Loading the workflow…"
			switch {
			case lerr != "":
				msg = lerr
			case l != nil:
				msg = WorkflowGone
			}
			ws = append(ws, func(gtx C) D { return u.Field(gtx, s.Workflow, help(u, msg), "") })
		}
		ws = append(ws, errLine(u, f.err), func(gtx C) D {
			d, ok := f.actions(gtx, u, label, f.busy, a.CloseDialog)
			if ok {
				accept()
			}
			return d
		})
		return cards.Column(gtx, 10, ws...)
	}})
}
