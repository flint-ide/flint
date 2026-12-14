package projects

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	fp "flint/internal/features/projects"
	"flint/internal/features/workflows"
	"flint/nativeui/agents"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/workflows/cards"
)

// form is what the three dialogs share: the error line, Cancel and the
// primary button, and the focus of the first field on the first frame.
type form struct {
	err     string
	busy    bool
	focused bool
	cancel  controls.Button
	ok      controls.Button
}

func (f *form) errLine(u *cards.UI, msg string) layout.Widget {
	return func(gtx C) D {
		if msg == "" {
			return D{}
		}
		return u.Wrapped(gtx, msg, "--danger", 12)
	}
}

// actions draws Cancel and the primary button; it reports a click on it.
func (f *form) actions(gtx C, u *cards.UI, label string, disabled bool, close func(), extra ...layout.Widget) (D, bool) {
	if f.cancel.Clicked() {
		close()
	}
	clicked := f.ok.Clicked() && !disabled
	ws := []layout.Widget{func(gtx C) D {
		return f.cancel.Layout(gtx, u.K, controls.ButtonProps{Label: "Cancel", Variant: controls.Plain, Size: controls.SM})
	}}
	ws = append(ws, extra...)
	ws = append(ws, func(gtx C) D {
		return f.ok.Layout(gtx, u.K, controls.ButtonProps{Label: label, Variant: controls.Primary, Size: controls.SM, Disabled: disabled})
	})
	return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D { return cards.Row(gtx, 6, ws...) }), clicked
}

// ---- New Project

type newProjectForm struct {
	form
	name controls.Input
}

// newProjectModal names the project in the folder the user picked.
func (a *Area) newProjectModal(d *dialog) shell.Modal {
	f := &newProjectForm{}
	u := a.u
	create := func() {
		if f.busy || utf8.RuneCountInString(f.name.Text()) > 80 {
			return
		}
		f.busy = true
		a.CreateProject(d.folder, f.name.Text(), func(err string) {
			f.busy = false
			if f.err = err; err == "" && a.dlg == d {
				a.CloseDialog()
			}
		})
	}
	return shell.Modal{Title: "New Project", Content: func(gtx C) D {
		if !f.focused {
			f.focused = true
			f.name.Focus(gtx)
			gtx.Execute(op.InvalidateCmd{}) // the focus applies on the next frame
		}
		if f.name.Changed() {
			f.err = ""
		}
		if _, ok := f.name.Submitted(); ok {
			create()
		}
		valid := utf8.RuneCountInString(f.name.Text()) <= 80
		invalid := ""
		if !valid {
			invalid = "At most 80 characters."
		}
		return cards.Column(gtx, 8,
			func(gtx C) D {
				return u.Wrapped(gtx, "Creates flint-project.json and an items folder in "+d.folder, "--fg-muted", 12)
			},
			func(gtx C) D {
				return f.name.Layout(gtx, u.K, controls.InputProps{Label: "Name (shown in the panel; optional)", Placeholder: filepath.Base(d.folder), Error: invalid})
			},
			f.errLine(u, f.err),
			func(gtx C) D {
				dd, ok := f.actions(gtx, u, "Create", !valid || f.busy, a.CloseDialog)
				if ok {
					create()
				}
				return dd
			})
	}}
}

// ---- New Item

type newItemForm struct {
	form
	title     controls.Input
	workflow  controls.Select
	on        bool
	options   []controls.Option
	listError string
}

// WorkflowOptions are the workflows a folder offers as select options: one
// with a problem or no step is shown but can't be chosen (workflowOptions).
func WorkflowOptions(list []workflows.WorkflowView) []controls.Option {
	out := make([]controls.Option, len(list))
	for i, w := range list {
		hint := w.Problem
		if hint == "" {
			hint = w.Description
		}
		out[i] = controls.Option{Value: w.Name, Label: w.Name, Disabled: w.Problem != "" || len(w.Steps) == 0, Hint: hint}
	}
	return out
}

// newItemModal asks for the title (and the workflow, when the Workflows
// feature is on); Go writes the file, which opens in the editor.
func (a *Area) newItemModal(d *dialog) shell.Modal {
	f := &newItemForm{}
	u := a.u
	shell.Go(a.s, func() (workflows.Listing, error) {
		l, on, err := a.b.Workflows(d.folder)
		if !on {
			return l, errWorkflowsOff
		}
		return l, err
	}, func(l workflows.Listing, err error) {
		switch {
		case err == errWorkflowsOff:
		case err != nil:
			f.on, f.listError = true, err.Error()
		default:
			f.on, f.options = true, WorkflowOptions(l.Workflows)
		}
	})
	valid := func() bool {
		t := f.title.Text()
		return strings.TrimSpace(t) != "" && TitleProblem(t) == ""
	}
	create := func() {
		if f.busy || !valid() {
			return
		}
		f.busy = true
		wf := ""
		if f.on {
			wf = f.workflow.Value
		}
		a.CreateItem(d.folder, f.title.Text(), wf, func(err string) {
			f.busy = false
			if f.err = err; err == "" && a.dlg == d {
				a.CloseDialog()
			}
		})
	}
	return shell.Modal{Title: "New Project Item", Content: func(gtx C) D {
		if !f.focused {
			f.focused = true
			f.title.Focus(gtx)
			gtx.Execute(op.InvalidateCmd{}) // the focus applies on the next frame
		}
		if f.title.Changed() {
			f.err = ""
		}
		if _, ok := f.title.Submitted(); ok {
			create()
		}
		ws := []layout.Widget{func(gtx C) D {
			return f.title.Layout(gtx, u.K, controls.InputProps{Label: "Title", Placeholder: "Rate limit the checkout API", Error: TitleProblem(f.title.Text())})
		}}
		if f.on {
			help := WorkflowHelp
			if f.listError != "" {
				help = f.listError
			}
			ws = append(ws, func(gtx C) D {
				return u.Field(gtx, "Workflow (optional)", func(gtx C) D {
					return f.workflow.Layout(gtx, u.K, controls.SelectProps{Options: f.options, Block: true, Size: controls.SM, AllowEmpty: true, EmptyLabel: "None (one agent)"})
				}, help)
			})
		}
		ws = append(ws, f.errLine(u, f.err), func(gtx C) D {
			dd, ok := f.actions(gtx, u, "Create and Open", !valid() || f.busy, a.CloseDialog)
			if ok {
				create()
			}
			return dd
		})
		return cards.Column(gtx, 8, ws...)
	}}
}

type sentinel string

func (e sentinel) Error() string { return string(e) }

const errWorkflowsOff = sentinel("workflows off")

// ---- Import Issues

type importForm struct {
	form
	sources []fp.Source
	max     int
	problem string

	repo, state                         controls.Select
	labels, milestone, assignee, search controls.Input
	preview                             controls.Button

	rows     []fp.IssueRow
	listed   bool
	more     string
	selected []int
	all      controls.Checkbox
	checks   cards.Pool[controls.Checkbox]
	tips     cards.Pool[controls.Tooltip]
	list     widget.List
}

func (f *importForm) fields() IssueFields {
	return IssueFields{Repo: f.repo.Value, State: f.state.Value, Labels: f.labels.Text(), Milestone: f.milestone.Text(),
		Assignee: f.assignee.Text(), Search: f.search.Text()}
}

// ImportIssues makes items from the issues and says what it did; done gets
// the error to show in the dialog.
func (a *Area) ImportIssues(folder, repo string, numbers []int, done func(string)) {
	shell.Go(a.s, func() (fp.ImportResult, error) { return a.b.ImportIssues(folder, repo, numbers) }, func(r fp.ImportResult, err error) {
		if err != nil {
			done(err.Error())
			return
		}
		text, bad := ImportSummary(r)
		tone := shell.ToastInfo
		if bad {
			tone = shell.ToastError
		}
		a.s.Toast(text, tone)
		a.LoadProject(folder)
		done("")
	})
}

// importModal is Import Issues…: a repository and a filter, Preview, then
// the issues to make items from (their text drawn as plain text only).
func (a *Area) importModal(d *dialog) shell.Modal {
	f := &importForm{max: 50, checks: cards.Pool[controls.Checkbox]{}, tips: cards.Pool[controls.Tooltip]{}}
	f.state.Value = "open"
	f.list.Axis = layout.Vertical
	u := a.u
	shell.Go(a.s, func() (fp.IssueSources, error) { return a.b.IssueSources(d.folder) }, func(s fp.IssueSources, err error) {
		if err != nil {
			f.problem = err.Error()
			return
		}
		f.sources, f.problem = s.Sources, s.Problem
		if s.MaxResults > 0 {
			f.max = s.MaxResults
		}
		if f.repo.Value == "" {
			f.repo.Value = FirstSource(s.Sources)
		}
	})
	preview := func() {
		q, qerr := IssueQueryOf(f.fields())
		if f.busy || qerr != "" || f.problem != "" {
			return
		}
		f.busy = true
		shell.Go(a.s, func() (fp.IssuePreview, error) { return a.b.PreviewIssues(d.folder, q) }, func(p fp.IssuePreview, err error) {
			f.busy = false
			if err != nil {
				f.err = err.Error()
				return
			}
			f.rows, f.listed, f.more, f.selected = p.Issues, true, p.More, nil
		})
	}
	doImport := func() {
		if f.busy || len(f.selected) == 0 {
			return
		}
		f.busy = true
		a.ImportIssues(d.folder, f.repo.Value, slices.Clone(f.selected), func(err string) {
			f.busy = false
			if f.err = err; err == "" && a.dlg == d {
				a.CloseDialog()
			}
		})
	}
	return shell.Modal{Title: "Import Issues", Width: 600, Content: func(gtx C) D {
		changed := f.repo.Changed() || f.state.Changed()
		for _, in := range []*controls.Input{&f.labels, &f.milestone, &f.assignee, &f.search} {
			if in.Changed() {
				changed = true
			}
			if _, ok := in.Submitted(); ok {
				preview()
			}
		}
		if changed {
			f.err = ""
		}
		if f.preview.Clicked() {
			preview()
		}
		_, qerr := IssueQueryOf(f.fields())
		repoOptions := make([]controls.Option, len(f.sources))
		for i, s := range f.sources {
			label := s.Repo
			if s.Space != "" {
				label += " (" + s.Space + ")"
			}
			repoOptions[i] = controls.Option{Value: s.Repo, Label: label, Disabled: s.Problem != "", Hint: s.Problem}
		}
		states := make([]controls.Option, len(IssueStates))
		for i, s := range IssueStates {
			states[i] = controls.Option{Value: s[0], Label: s[1]}
		}
		input := func(in *controls.Input, label, placeholder, helper string) layout.Widget {
			return func(gtx C) D {
				return in.Layout(gtx, u.K, controls.InputProps{Size: controls.SM, Label: label, Placeholder: placeholder, Helper: helper})
			}
		}
		ws := []layout.Widget{}
		if f.problem != "" {
			ws = append(ws, f.errLine(u, f.problem))
		}
		ws = append(ws,
			func(gtx C) D {
				return u.Field(gtx, "Repository", func(gtx C) D {
					return f.repo.Layout(gtx, u.K, controls.SelectProps{Options: repoOptions, Block: true, Size: controls.SM})
				}, "")
			},
			func(gtx C) D {
				return u.Field(gtx, "State", func(gtx C) D {
					return f.state.Layout(gtx, u.K, controls.SelectProps{Options: states, Block: true, Size: controls.SM})
				}, "")
			},
			input(&f.labels, "Labels", "bug, area/checkout (all must match)", ""),
			input(&f.milestone, "Milestone", "its title", ""),
			input(&f.assignee, "Assignee", "a login, or none", ""),
			input(&f.search, "Search", "free text, GitHub's search syntax", "GitHub's search lags a little: an issue opened a moment ago may be missing."))
		msg := f.err
		if msg == "" {
			msg = qerr
		}
		ws = append(ws, f.errLine(u, msg))
		if f.listed {
			ws = append(ws, func(gtx C) D { return f.issues(gtx, u) })
		}
		label := "Import"
		if n := len(f.selected); n > 0 {
			label = "Import " + strconv.Itoa(n)
		}
		ws = append(ws, func(gtx C) D {
			dd, ok := f.actions(gtx, u, label, f.busy || len(f.selected) == 0, a.CloseDialog, func(gtx C) D {
				return f.preview.Layout(gtx, u.K, controls.ButtonProps{Label: "Preview", Variant: controls.Ghost, Size: controls.SM, Disabled: f.busy || qerr != "" || f.problem != ""})
			})
			if ok {
				doImport()
			}
			return dd
		})
		return cards.Column(gtx, 8, ws...)
	}}
}

// issues is the previewed list: Select all, then a row per issue.
func (f *importForm) issues(gtx C, u *cards.UI) D {
	if len(f.rows) == 0 {
		return u.Text(gtx, "No issues match.", "--fg-muted", 12)
	}
	if f.all.Changed() {
		f.selected = ToggleAll(f.selected, f.rows, f.max)
	}
	any, every := false, true
	for _, r := range f.rows {
		if Selectable(r) {
			any = true
			if !slices.Contains(f.selected, r.Number) {
				every = false
			}
		}
	}
	f.all.Checked = any && every
	rows := []layout.Widget{func(gtx C) D {
		return f.all.Layout(gtx, u.K, controls.CheckboxProps{Label: "Select all (at most " + strconv.Itoa(f.max) + ")"})
	}}
	for _, r := range f.rows {
		key := strconv.Itoa(r.Number)
		c := f.checks.Get(key)
		if c.Changed() {
			f.selected = ToggleIssue(f.selected, r, f.max)
		}
		c.Checked = slices.Contains(f.selected, r.Number)
		rows = append(rows, func(gtx C) D {
			return u.Tip(gtx, f.tips.Get(key), RowHint(r), func(gtx C) D {
				ws := []layout.Widget{func(gtx C) D {
					return c.Layout(gtx, u.K, controls.CheckboxProps{Label: "#" + key + " " + r.Title, Disabled: !Selectable(r)})
				}}
				if r.State == "closed" {
					ws = append(ws, plainBadge(u, "closed"))
				}
				for _, l := range r.Labels {
					ws = append(ws, plainBadge(u, l))
				}
				if r.ImportedAs != "" {
					ws = append(ws, func(gtx C) D { return u.Text(gtx, "in the project as "+r.ImportedAs, "--fg-muted", 12) })
				}
				return cards.Wrap(gtx, 6, ws...)
			})
		})
	}
	if f.more != "" {
		rows = append(rows, func(gtx C) D { return u.Text(gtx, f.more, "--fg-muted", 12) })
	}
	gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(280))
	return f.list.Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
}

func plainBadge(u *cards.UI, text string) layout.Widget {
	return func(gtx C) D {
		var b controls.Badge
		return b.Layout(gtx, u.K, controls.BadgeProps{Text: text})
	}
}

// ---- Plan with Agent…

type planForm struct {
	form
	goal    controls.TextArea
	agent   controls.Select
	trust   controls.Button
	choices agents.AgentChoices
}

// planModal asks for the goal and the agent; the prompt Go builds goes
// into a chat draft with that agent (nothing is sent for the user). An
// untrusted project is refused by Go, and Trust Folder… is offered
// (Dialogs.tsx PlanDialog).
func (a *Area) planModal(d *dialog) shell.Modal {
	f := &planForm{}
	u := a.u
	// Read again: agent definitions are files that change while Flint runs.
	shell.Go(a.s, func() (agents.AgentChoices, error) { return a.b.AgentChoices(), nil },
		func(c agents.AgentChoices, _ error) { f.choices = c })
	return shell.Modal{Title: "Plan with Agent", Width: 560, Content: func(gtx C) D {
		if !f.focused {
			f.focused = true
			f.goal.Focus(gtx)
			gtx.Execute(op.InvalidateCmd{}) // the focus applies on the next frame
		}
		if f.goal.Changed() {
			f.err = ""
		}
		chosen := f.agent.Value
		if chosen == "" {
			chosen = f.choices.Fallback()
		}
		goal := f.goal.Text()
		problem := GoalProblem(goal)
		info := a.info(d.folder)
		restricted := (info != nil && !info.Trusted) || IsRestrictedError(f.err)
		ready := !f.busy && problem == "" && chosen != ""
		submit := func() {
			if !ready {
				return
			}
			f.busy = true
			a.PlanWithAgent(d.folder, goal, chosen, func(err string) {
				f.busy = false
				if f.err = err; err == "" && a.dlg == d {
					a.CloseDialog()
				}
			})
		}
		if _, ok := f.goal.Submitted(); ok {
			submit()
		}
		if f.trust.Clicked() && info != nil {
			a.TrustProject(*info, func() { f.err = "" })
		}
		n := utf8.RuneCountInString(goal)
		countColor := "--fg-muted"
		if n > MaxGoal {
			countColor = "--danger"
		}
		ws := []layout.Widget{
			func(gtx C) D {
				return f.goal.Layout(gtx, u.K, controls.TextAreaProps{Size: controls.MD, Label: "Goal", SubmitOnMod: true,
					Placeholder: "What should be built or changed? The agent splits it into items of the project's backlog."})
			},
			func(gtx C) D { return u.Text(gtx, strconv.Itoa(n)+" / "+strconv.Itoa(MaxGoal), countColor, 12) },
			func(gtx C) D {
				if len(f.choices.Agents) == 0 {
					return u.Field(gtx, "Agent", func(gtx C) D {
						return u.Wrapped(gtx, "No agent installed (claude, codex or a custom agent in Settings ▸ Agents)", "--fg-muted", 12)
					}, "")
				}
				return u.Field(gtx, "Agent", func(gtx C) D {
					f.agent.Value = chosen
					return f.agent.Layout(gtx, u.K, controls.SelectProps{Options: f.choices.Options(""), Block: true, Size: controls.SM})
				}, "")
			},
			func(gtx C) D {
				return u.Wrapped(gtx, "Flint puts a prompt into a chat draft with this agent: the goal, this project and the item format. You read it and send it yourself. The agent adds items with add_project_item, which you approve one by one.", "--fg-muted", 12)
			},
		}
		if restricted && info != nil {
			ws = append(ws, func(gtx C) D {
				return cards.Row(gtx, 6,
					func(gtx C) D {
						return u.Wrapped(gtx, "The project's folder is in Restricted Mode: agents could neither read the project nor add to it.", "--danger", 12)
					},
					func(gtx C) D {
						return f.trust.Layout(gtx, u.K, controls.ButtonProps{Label: "Trust Folder…", Variant: controls.Link, Size: controls.SM})
					})
			})
		}
		if !IsRestrictedError(f.err) {
			ws = append(ws, f.errLine(u, f.err))
		}
		label := "Put Prompt in Chat"
		if f.busy {
			label = "Preparing…"
		}
		ws = append(ws, func(gtx C) D {
			dd, ok := f.actions(gtx, u, label, !ready, a.CloseDialog)
			if ok {
				submit()
			}
			return dd
		})
		return cards.Column(gtx, 8, ws...)
	}}
}
