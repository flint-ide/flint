package projects

import (
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	fp "flint/internal/features/projects"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/workflows/cards"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// widgets keeps the buttons, tooltips and clickables of a view between
// frames, by key.
type widgets struct {
	btn   cards.Pool[controls.Button]
	tip   cards.Pool[controls.Tooltip]
	click cards.Pool[widget.Clickable]
}

func newWidgets() widgets {
	return widgets{btn: cards.Pool[controls.Button]{}, tip: cards.Pool[controls.Tooltip]{}, click: cards.Pool[widget.Clickable]{}}
}

// button draws a small ghost button with a tooltip; it reports a click.
func (w widgets) button(gtx C, u *cards.UI, key, label, hint string, disabled bool) (D, bool) {
	b := w.btn.Get(key)
	clicked := b.Clicked() && !disabled
	if clicked {
		gtx.Execute(op.InvalidateCmd{}) // the caller changes what it draws
	}
	d := u.Tip(gtx, w.tip.Get(key), hint, func(gtx C) D {
		return b.Layout(gtx, u.K, controls.ButtonProps{Label: label, Variant: controls.Ghost, Size: controls.SM, Disabled: disabled})
	})
	return d, clicked
}

// act is a button that runs f when clicked (drawn in a card's actions).
func (w widgets) act(u *cards.UI, key, label, hint string, disabled bool, f func()) layout.Widget {
	return func(gtx C) D {
		d, ok := w.button(gtx, u, key, label, hint, disabled)
		if ok {
			f()
		}
		return d
	}
}

func (w widgets) marker(u *cards.UI, key string, m Marker) layout.Widget {
	return func(gtx C) D { return u.Marker(gtx, w.tip.Get(key), m.Label, m.Tone, m.Hint) }
}

// oldFormatNote is the note on a project in the old format (panel, board).
func (a *Area) oldFormatNote(w widgets, folder string) layout.Widget {
	u := a.u
	return func(gtx C) D {
		return u.Notice(gtx, w.marker(u, "old:"+folder, Marker{"Old format", "warn", ""}), OldFormatNote, "",
			w.act(u, "rename:"+folder, RenameAction+"…", "Flint asks first; the file's content stays as it is", false, func() { a.RenameOldConfig(folder) }))
	}
}

// contextRow is the project's context file: Open, or Add Project Context….
func (a *Area) contextRow(w widgets, p *fp.Project) layout.Widget {
	u := a.u
	line := ContextLineOf(p.Context, p.Trusted && !p.OldFormat)
	return func(gtx C) D {
		color := ""
		switch {
		case line.Problem:
			color = "--danger"
		case line.Action != "open":
			color = "--fg-muted"
		}
		ws := []layout.Widget{
			func(gtx C) D { return u.Text(gtx, "Context:", "--fg-muted", 12) },
			func(gtx C) D {
				return u.Tip(gtx, w.tip.Get("ctx:"+p.Path), line.Hint, func(gtx C) D { return u.Text(gtx, line.Text, color, 12) })
			},
		}
		switch line.Action {
		case "open":
			ws = append(ws, w.act(u, "ctxopen:"+p.Path, "Open", "Open "+p.Context.Path, false, func() { a.openFile(p.Context.Path) }))
		case "add":
			ws = append(ws, w.act(u, "ctxadd:"+p.Path, "Add Project Context…", "Write PROJECT.md from a template and open it", false, func() { a.AddContext(p.Path) }))
		}
		return cards.Row(gtx, 6, ws...)
	}
}

// itemCard is one work item, in the panel and (framed) on the board.
func (a *Area) itemCard(gtx C, w widgets, p *fp.Project, item fp.ItemView, framed bool) D {
	u := a.u
	k := p.Path + "\n" + item.ID + "\n"
	agent := AgentText(item, p.DefaultAgent)
	var badges []layout.Widget
	if item.Failed {
		badges = append(badges, w.marker(u, k+"failed", Marker{"failed", "red", "An agent task of this item failed: the item stays in doing"}))
	}
	if dep := DependencyMarker(item, p.Items); dep != nil {
		badges = append(badges, w.marker(u, k+"dep", *dep))
	}
	prio := cards.Tone("grey")
	if item.Priority == "high" {
		prio = "yellow"
	}
	agentHint, agentColor := "Runs with "+agent, "--fg-muted"
	if item.AgentProblem != "" {
		agentHint, agentColor = item.AgentProblem, "--danger"
	}
	reposHint := "The repositories Delegate starts an agent task in"
	if item.Together {
		reposHint = "The repositories one agent works in together"
	}
	meta := []layout.Widget{
		func(gtx C) D {
			return u.Tip(gtx, w.tip.Get(k+"agent"), agentHint, func(gtx C) D { return u.Text(gtx, "✦ "+agent, agentColor, 12) })
		},
		func(gtx C) D {
			return u.Tip(gtx, w.tip.Get(k+"repos"), reposHint, func(gtx C) D { return u.Text(gtx, ReposText(item), "--fg-muted", 12) })
		},
	}
	if t := TogetherMarker(item); t != nil {
		meta = append(meta, w.marker(u, k+"together", *t))
	}
	if item.Workflow != "" {
		meta = append(meta, w.marker(u, k+"wf", Marker{"Workflow: " + item.Workflow, "", "Each agent task of this item is taken through the workflow " + item.Workflow}))
	}
	if is := item.Issue; is != nil {
		meta = append(meta, w.act(u, k+"issue", is.Ref, IssueHint(*is), is.Problem != "", func() { a.OpenIssue(p.Path, item.ID) }))
		if is.Problem != "" {
			meta = append(meta, w.marker(u, k+"issueprob", Marker{"issue problem", "warn", is.Problem}))
		}
		if is.Conflict != "" {
			meta = append(meta, w.marker(u, k+"conflict", Marker{"title conflict", "warn", IssueHint(*is)}))
		}
		if is.Report {
			meta = append(meta, w.marker(u, k+"report", Marker{"report", "", "The item's work is done: Report to Issue… comments on the issue (Flint asks first)"}))
		}
	}
	for _, l := range item.Labels {
		meta = append(meta, w.marker(u, k+"label:"+l, Marker{l, "", "A label of the item"}))
	}
	var body layout.Widget
	if len(item.Tasks) > 0 {
		body = func(gtx C) D { return a.itemTasks(gtx, w, k, item.Tasks) }
	}
	return u.TaskCard(gtx, cards.Card{
		Label:   item.Title,
		Badges:  badges,
		Trail:   w.marker(u, k+"prio", Marker{item.Priority, prio, item.Priority + " priority"}),
		Meta:    meta,
		Notes:   DependencyLines(item, p.Items),
		Body:    body,
		Actions: a.itemActions(w, p, item, k),
		Framed:  framed,
	})
}

// itemTasks are the item's agent tasks, a joint group together.
func (a *Area) itemTasks(gtx C, w widgets, k string, tasks []fp.TaskView) D {
	u := a.u
	var ws []layout.Widget
	for _, row := range GroupTasks(tasks) {
		if row.Joint != "" {
			ws = append(ws, func(gtx C) D {
				return u.Tip(gtx, w.tip.Get(k+"joint:"+row.Joint), JointHint(row.Tasks), func(gtx C) D {
					return u.Text(gtx, "one agent · "+itoa(len(row.Tasks))+" repositories", "--fg-faint", 11)
				})
			})
		}
		for _, t := range row.Tasks {
			ws = append(ws, func(gtx C) D { return a.taskLine(gtx, w, k, t, tasks) })
		}
	}
	return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D { return cards.Column(gtx, 2, ws...) })
}

func (a *Area) taskLine(gtx C, w widgets, k string, t fp.TaskView, all []fp.TaskView) D {
	u := a.u
	key, label, hint := TaskPill(t)
	if t.Gone {
		hint += " (the task was removed)"
	}
	k += "task:" + t.ID + ":"
	ws := []layout.Widget{
		w.marker(u, k+"state", Marker{label, cards.TaskTone(key), hint}),
		func(gtx C) D { return u.Text(gtx, TaskRepo(t), "--fg-muted", 12) },
	}
	if t.Joint != "" && t.Lead {
		ws = append(ws, w.marker(u, k+"lead", Marker{"lead", "", "The lead of the group: the one chat runs in this task's worktree"}))
	}
	if t.Run != "" {
		h := "The workflow run"
		if t.Workflow != "" {
			h += " of " + t.Workflow
		}
		ws = append(ws, w.marker(u, k+"run", Marker{"Run: " + cards.RunStateText(t.RunState, false), cards.RunStateTone(t.RunState, false), h}))
		ws = append(ws, w.act(u, k+"openrun", "Open run", "Open the workflow run in its tab", false, func() { a.OpenWorkflowRun(t.Run) }))
	}
	if CanOpenTask(t, all) {
		h := "Open the folder and the agent chat"
		if t.Joint != "" && !t.Lead {
			h = "Open the group's chat (in the lead task's folder)"
		}
		ws = append(ws, w.act(u, k+"open", "Open", h, false, func() { a.OpenTask(t) }))
	}
	if t.PullRequest != "" {
		ws = append(ws, w.act(u, k+"pr", "PR ↗", t.PullRequest, false, func() { a.OpenURL(t.PullRequest) }))
	}
	return cards.Wrap(gtx, 6, ws...)
}

// itemActions are Delegate, Cancel start, Open, the issue actions and the
// status menu.
func (a *Area) itemActions(w widgets, p *fp.Project, item fp.ItemView, k string) []layout.Widget {
	u := a.u
	open := w.act(u, k+"openfile", "Open", item.Path, false, func() { a.openFile(item.Path) })
	if p.OldFormat {
		return []layout.Widget{open}
	}
	busy := a.Busy(p.Path, item.ID)
	var hint string
	issues := DelegateIssues(item, p.Repositories, a.s.ActiveRoot())
	switch {
	case len(issues) > 0:
		is := issues[0]
		hint = is.Message
		switch is.Fix {
		case FixLocate:
			hint += " Delegate asks for the folder."
		case FixAttach:
			hint += " Delegate adds it."
		case FixTrust:
			hint += " Delegate asks first."
		}
	case item.Together:
		hint = "Start one agent that works in all of the repositories of the item, in one chat"
	case item.Waiting != nil:
		hint = "The item waits to start by itself: Delegate it now if its dependencies are done"
	default:
		hint = "Start one agent task per repository of the item"
	}
	out := []layout.Widget{w.act(u, k+"delegate", "Delegate", hint, busy, func() { a.Delegate(p.Path, item.ID) })}
	if item.Waiting != nil {
		out = append(out, w.act(u, k+"cancelstart", "Cancel start", "Don't start this item by itself when its dependencies are done", busy, func() { a.CancelStart(p.Path, item.ID) }))
	}
	out = append(out, open)
	if is := item.Issue; is != nil && is.Conflict != "" {
		out = append(out, w.act(u, k+"taketitle", "Use Issue Title", "Give the item the issue's title: \""+is.Conflict+"\"", false, func() { a.TakeIssueTitle(p.Path, item.ID) }))
	}
	if is := item.Issue; is != nil && is.Report {
		out = append(out, w.act(u, k+"reportissue", "Report to Issue…", "Comment on the issue with the item's pull requests, and optionally close it: Flint shows the comment and asks first", false, func() { a.ReportToIssue(p.Path, item.ID) }))
	}
	out = append(out, w.act(u, k+"status", "Status ⌄", "Set the item's status", false, func() { a.s.OpenMenu(a.statusMenu(p.Path, item, busy)) }))
	return out
}

// statusMenu lists the statuses, the current one checked.
func (a *Area) statusMenu(folder string, item fp.ItemView, busy bool) []shell.MenuItem {
	var out []shell.MenuItem
	for _, s := range BoardStatuses {
		label := StatusLabel(s)
		if s == item.Status {
			label = "✓ " + label
		}
		out = append(out, shell.MenuItem{Label: label, Disabled: busy, Run: func() {
			if item.Status != s {
				a.SetStatus(folder, item.ID, s)
			}
		}})
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
