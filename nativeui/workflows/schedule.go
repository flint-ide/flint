package workflows

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"

	fw "flint/internal/features/workflows"
	"flint/nativeui/agents"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/workflows/cards"
)

// Add Schedule… and Edit… of Settings ▸ Workflows
// (features/workflows/ScheduleDialog.tsx, settings.ts scheduleProblems):
// the same bounds as Go are checked with the reason next to the field; Go
// stays the authority, its refusal comes back as the settings' "not saved"
// message.

// The bounds of the schedules (MAX_SCHEDULES, MAX_SCHEDULE_TASK_BYTES).
const (
	MaxSchedules         = 20
	MaxScheduleTaskBytes = 8000
)

// Days are the days of a schedule, in order (DAYS).
var Days = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

var dayLabels = map[string]string{"mon": "Mon", "tue": "Tue", "wed": "Wed", "thu": "Thu", "fri": "Fri", "sat": "Sat", "sun": "Sun"}

var timeOfDay = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// ScheduleProblems are why a schedule can't be saved, per field ("" =
// fine).
type ScheduleProblems struct {
	Name, Workflow, Folder, Task, At string
}

// ScheduleProblemsOf checks a schedule; others are the names already taken
// (scheduleProblems).
func ScheduleProblemsOf(s fw.Schedule, others []string) ScheduleProblems {
	var p ScheduleProblems
	switch {
	case s.Name == "":
		p.Name = "Give the schedule a name."
	case NameProblem(s.Name) != "":
		p.Name = NameProblem(s.Name)
	case slices.Contains(others, s.Name):
		p.Name = "Another schedule has this name."
	}
	if s.Workflow == "" {
		p.Workflow = "Choose a workflow."
	}
	if s.Folder == "" {
		p.Folder = "Choose a folder."
	}
	switch task := strings.TrimSpace(s.Task); {
	case task == "":
		p.Task = "Say what should be done."
	case len(task) > MaxScheduleTaskBytes:
		p.Task = "The text is too long (at most " + strconv.Itoa(MaxScheduleTaskBytes) + " bytes)."
	}
	if !timeOfDay.MatchString(s.At) {
		p.At = "Use a time like 02:30."
	}
	return p
}

// First is the first problem in the order the form shows its fields, ""
// for none (firstProblem).
func (p ScheduleProblems) First() string {
	for _, s := range []string{p.Name, p.Folder, p.Workflow, p.Task, p.At} {
		if s != "" {
			return s
		}
	}
	return ""
}

// Any reports whether there is a problem (hasProblem).
func (p ScheduleProblems) Any() bool { return p.First() != "" }

type scheduleForm struct {
	form
	initial  *fw.Schedule
	taken    []string
	tried    bool
	folder   string
	listedOf string
	choices  agents.AgentChoices

	name, at    controls.Input
	task        controls.TextArea
	folderSel   controls.Select
	workflowSel controls.Select
	agentSel    controls.Select
	days        [7]controls.Checkbox
}

func (f *scheduleForm) draft() fw.Schedule {
	s := fw.Schedule{Name: f.name.Text(), Workflow: f.workflowSel.Value, Folder: f.folder, Task: f.task.Text(),
		Agent: f.agentSel.Value, At: f.at.Text(), Days: []string{}}
	for i, d := range Days {
		if f.days[i].Checked {
			s.Days = append(s.Days, d)
		}
	}
	return s
}

// OpenScheduleDialog is Add Schedule… (initial nil) or Edit… of a
// schedule; Save writes the list with the page's other settings.
func (a *Area) OpenScheduleDialog(sf *settings.Form, initial *fw.Schedule) {
	all := fw.Section.Get(sf.Settings()).Schedules
	f := &scheduleForm{initial: initial}
	for _, s := range all {
		if initial == nil || s.Name != initial.Name {
			f.taken = append(f.taken, s.Name)
		}
	}
	draft := fw.Schedule{At: "02:30"}
	if roots := a.s.Workspace().Roots; len(roots) > 0 {
		draft.Folder = roots[0]
	}
	if initial != nil {
		draft = *initial
	}
	f.name.SetText(draft.Name)
	f.at.SetText(draft.At)
	f.task.SetText(draft.Task)
	f.folder, f.folderSel.Value, f.workflowSel.Value, f.agentSel.Value = draft.Folder, draft.Folder, draft.Workflow, draft.Agent
	for i, d := range Days {
		f.days[i].Checked = slices.Contains(draft.Days, d)
	}
	shell.Go(a.s, func() (agents.AgentChoices, error) { return a.b.AgentChoices(), nil },
		func(c agents.AgentChoices, _ error) { f.choices = c })
	title := "Add Schedule"
	if initial != nil {
		title = "Edit Schedule"
	}
	a.openDialog("scheduleEdit", shell.Modal{Title: title, Width: 560, Content: func(gtx C) D { return a.scheduleForm(gtx, sf, f) }})
}

// SaveSchedule puts s in the schedules: in the place of the one named
// replaces ("" adds it at the end).
func SaveSchedule(sf *settings.Form, replaces string, s fw.Schedule) {
	setWorkflows(sf, func(v *fw.Settings) {
		list := slices.Clone(v.Schedules)
		if i := slices.IndexFunc(list, func(x fw.Schedule) bool { return x.Name == replaces }); replaces != "" && i >= 0 {
			list[i] = s
		} else {
			list = append(list, s)
		}
		v.Schedules = list
	})
}

func (a *Area) scheduleForm(gtx C, sf *settings.Form, f *scheduleForm) D {
	u := a.u
	if !f.focused {
		f.focused = true
		f.name.Focus(gtx)
		gtx.Execute(op.InvalidateCmd{}) // the focus applies on the next frame
	}
	if f.folderSel.Changed() && f.folderSel.Value != f.folder {
		f.folder, f.workflowSel.Value = f.folderSel.Value, ""
	}
	if f.folder != f.listedOf {
		f.listedOf = f.folder
		a.LoadList(f.folder)
	}
	draft := f.draft()
	problems := ScheduleProblemsOf(draft, f.taken)
	submit := func() {
		f.tried = true
		if problems.Any() {
			return
		}
		draft.Task = strings.TrimSpace(draft.Task)
		replaces := ""
		if f.initial != nil {
			replaces = f.initial.Name
		}
		SaveSchedule(sf, replaces, draft)
		a.CloseDialog()
	}
	if _, ok := f.name.Submitted(); ok {
		submit()
	}
	if _, ok := f.at.Submitted(); ok {
		submit()
	}
	problem := func(text string, show bool) layout.Widget {
		return func(gtx C) D {
			if !show || text == "" {
				return D{}
			}
			return u.Wrapped(gtx, text, "--danger", 12)
		}
	}
	roots := a.s.Workspace().Roots
	folders := roots
	if f.folder != "" && !slices.Contains(roots, f.folder) {
		folders = append(slices.Clone(roots), f.folder)
	}
	folderOpts := make([]controls.Option, len(folders))
	for i, d := range folders {
		label := filepath.Base(d)
		if label == "" || label == "." || label == "/" {
			label = d
		}
		folderOpts[i] = controls.Option{Value: d, Label: label, Hint: d}
	}
	l, lerr := a.Listed(f.folder)
	var list []fw.WorkflowView
	if l != nil {
		list = l.Workflows
	}
	var names []string
	for _, w := range list {
		names = append(names, w.Name)
	}
	if draft.Workflow != "" && !slices.Contains(names, draft.Workflow) {
		names = append(names, draft.Workflow)
	}
	wfOpts := make([]controls.Option, len(names))
	for i, n := range names {
		wfOpts[i] = controls.Option{Value: n, Label: n}
		if j := slices.IndexFunc(list, func(w fw.WorkflowView) bool { return w.Name == n }); j >= 0 {
			w := list[j]
			wfOpts[i].Disabled = !Usable(w)
			wfOpts[i].Hint = firstNonEmpty(w.Problem, w.Description)
		}
	}
	daysNote := "It runs on the days that are checked."
	if len(draft.Days) == 0 {
		daysNote = "No day chosen: it runs every day."
	}
	label := "Add"
	if f.initial != nil {
		label = "Save"
	}
	ws := []layout.Widget{
		func(gtx C) D {
			return f.name.Layout(gtx, u.K, controls.InputProps{Label: "Name", Placeholder: "nightly-changelog"})
		},
		problem(problems.Name, f.tried || draft.Name != ""),
		func(gtx C) D {
			return u.Field(gtx, "Folder", func(gtx C) D {
				if len(folders) == 0 {
					return u.Text(gtx, "Open a folder in Flint first.", "--fg-muted", 12)
				}
				f.folderSel.Value = f.folder
				return f.folderSel.Layout(gtx, u.K, controls.SelectProps{Options: folderOpts, Block: true, Size: controls.SM})
			}, "")
		},
		problem(problems.Folder, f.tried),
		func(gtx C) D {
			return u.Field(gtx, "Workflow", func(gtx C) D {
				if len(names) == 0 {
					msg := "Loading the workflows…"
					switch {
					case lerr != "":
						msg = lerr
					case l != nil:
						msg = "No workflow is offered for this folder."
					}
					return u.Wrapped(gtx, msg, "--fg-muted", 12)
				}
				return f.workflowSel.Layout(gtx, u.K, controls.SelectProps{Options: wfOpts, Block: true, Size: controls.SM,
					AllowEmpty: true, EmptyLabel: "choose a workflow"})
			}, "")
		},
		problem(problems.Workflow, f.tried),
		func(gtx C) D {
			return f.task.Layout(gtx, u.K, controls.TextAreaProps{Size: controls.SM, Label: "What should be done?",
				Placeholder: "Describe the change. Every step of the workflow gets this text."})
		},
		problem(problems.Task, f.tried || draft.Task != ""),
		func(gtx C) D {
			return u.Field(gtx, "Agent", func(gtx C) D {
				return f.agentSel.Layout(gtx, u.K, controls.SelectProps{Options: f.choices.Options(draft.Agent), Block: true, Size: controls.SM,
					AllowEmpty: true, EmptyLabel: "default agent"})
			}, "")
		},
		func(gtx C) D {
			return f.at.Layout(gtx, u.K, controls.InputProps{Label: "Time", Placeholder: "02:30"})
		},
		problem(problems.At, f.tried || draft.At == ""),
		func(gtx C) D {
			return u.Field(gtx, "Days", func(gtx C) D {
				ws := make([]layout.Widget, len(Days))
				for i, d := range Days {
					ws[i] = func(gtx C) D { return f.days[i].Layout(gtx, u.K, controls.CheckboxProps{Label: dayLabels[d]}) }
				}
				return cards.Row(gtx, 10, ws...)
			}, daysNote)
		},
		problem("Fix the fields marked above.", f.tried && problems.Any()),
		func(gtx C) D {
			d, ok := f.actions(gtx, u, label, problems.Any(), a.CloseDialog)
			if ok {
				submit()
			}
			return d
		},
	}
	return cards.Column(gtx, 8, ws...)
}
