package workflows

import (
	"image"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	fw "flint/internal/features/workflows"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/workflows/cards"
)

// runTab is the run tab (RunView.tsx): the one place a run is steered from.
type runTab struct {
	a      *Area
	id     string
	title  string
	shown  bool
	picked int // -1: the step the run is at
	w      widgets
	list   widget.List
	detail detailState

	lastCost   time.Time
	costTimer  *time.Timer
	changes    []fw.RepoChange
	changesFor int64
}

func newRunTab(a *Area, id string) *runTab {
	t := &runTab{a: a, id: id, picked: -1, w: newWidgets()}
	t.list.Axis = layout.Vertical
	return t
}

// SetActive follows the run's cost while the tab is shown.
func (t *runTab) SetActive(on bool) {
	t.shown = on
	if on {
		t.a.LoadRuns()
		t.askCost()
	}
}

// Dispose is the tab closed.
func (t *runTab) Dispose() {
	if t.costTimer != nil {
		t.costTimer.Stop()
	}
	if t.a.runTabs[t.id] == t {
		delete(t.a.runTabs, t.id)
	}
}

// askCost reads the cost now, or once costEvery has passed since the last
// read (followRunCost).
func (t *runTab) askCost() {
	if t.costTimer != nil {
		return
	}
	wait := max(0, time.Until(t.lastCost.Add(costEvery)))
	t.costTimer = time.AfterFunc(wait, func() {
		t.a.s.Post(func() {
			t.costTimer = nil
			t.lastCost = time.Now()
			t.a.LoadCost(t.id)
		})
	})
}

func (t *runTab) Layout(gtx C) D {
	a, u := t.a, t.a.u
	r := a.Run(t.id)
	if r == nil {
		msg := "Loading the run…"
		if a.loaded {
			msg = "This run is not in the list any more (it was removed). Close this tab."
		}
		return layout.UniformInset(16).Layout(gtx, func(gtx C) D { return u.Wrapped(gtx, msg, "--fg-muted", 13) })
	}
	run := *r
	if len(run.Repos) > 0 && t.shown && t.changesFor != run.Updated {
		t.changesFor = run.Updated
		id := run.ID
		shell.Go(a.s, func() ([]fw.RepoChange, error) { return a.b.RunChanges(id) }, func(c []fw.RepoChange, err error) {
			if err == nil {
				t.changes = c
			}
		})
	}
	selected := t.picked
	if selected < 0 || selected >= len(run.Steps) {
		selected = InitialStep(run)
	}
	cost := a.costs[run.ID]
	rows := []layout.Widget{
		func(gtx C) D { return t.header(gtx, run, cost) },
		func(gtx C) D { return t.notice(gtx, run) },
		func(gtx C) D {
			notes := map[string]string{}
			for _, s := range run.Steps {
				var parts []string
				if m := ModelLabel(s); m != "" {
					parts = append(parts, m)
				}
				if c := StepCostLabel(cost, s.ID); c != "" {
					parts = append(parts, c)
				}
				notes[s.ID] = strings.Join(parts, " · ")
			}
			return a.stepFlow(gtx, t.w, "flow", run.Steps, run.Agent, &run, selected, notes, func(i int) { t.picked = i })
		},
	}
	if selected < len(run.Steps) {
		step := run.Steps[selected]
		var acts []layout.Widget
		if step.Kind != "script" && step.Kind != "gate" {
			_, enabled, hint := ChatButton(run, selected)
			acts = append(acts, t.w.act(u, "chat", "Open chat", hint, controls.Plain, !enabled, func() { a.OpenRunChat(run, selected) }))
		}
		if step.Kind == "script" {
			hint := "Show the output of this step"
			if step.RunTab == "" {
				hint = "This step has not run yet"
			}
			acts = append(acts, t.w.act(u, "runtab", "Open run tab", hint, controls.Plain, step.RunTab == "", func() { a.OpenStepRun(step) }))
		}
		var sc *fw.StepCost
		if cost != nil {
			for i := range cost.Steps {
				if cost.Steps[i].Step == step.ID {
					sc = &cost.Steps[i]
				}
			}
		}
		rows = append(rows, func(gtx C) D {
			return a.stepDetail(gtx, t.w, &t.detail, stepCtx{run: &run, steps: run.Steps, index: selected, agent: run.Agent, cost: sc, actions: acts})
		})
	}
	rows = append(rows,
		func(gtx C) D { return t.taskCard(gtx, run) },
		func(gtx C) D { return t.reposCard(gtx, run) },
		func(gtx C) D { return t.costCard(gtx, cost) },
		func(gtx C) D { return t.logCard(gtx, run) })
	return t.list.Layout(gtx, len(rows), func(gtx C, i int) D {
		return layout.Inset{Left: 16, Right: 16, Top: 6, Bottom: 6}.Layout(gtx, rows[i])
	})
}

// header: the title, the state, the workflow, who started it and the cost;
// the actions (the one primary large, the ones that end the run apart);
// the progress.
func (t *runTab) header(gtx C, r fw.RunView, cost *fw.RunCost) D {
	a, u, w := t.a, t.a.u, t.w
	busy := a.Busy(r.ID)
	meta := []layout.Widget{
		w.marker(u, "state", RunStateLabel(r), RunTone(r), ""),
		func(gtx C) D {
			return cards.Row(gtx, 4, func(gtx C) D { return u.K.Icon(gtx, "workflow", 12, u.K.C("--fg-muted")) },
				func(gtx C) D { return u.Text(gtx, r.Workflow, "--fg-muted", 12) })
		},
	}
	if o := OriginText(r.Origin); o != "" {
		meta = append(meta, func(gtx C) D { return u.Text(gtx, o, "--fg-muted", 12) })
	}
	if cost != nil {
		if spent := CostLabel(cost.Total, cost.Estimated); spent != "" {
			meta = append(meta, func(gtx C) D {
				return u.Tip(gtx, w.tip.Get("spent"), "What this run's chats used: tokens and cost", func(gtx C) D { return u.Text(gtx, spent, "--fg-muted", 12) })
			})
		}
	}
	var moves, ends []layout.Widget
	for _, act := range OrderedActions(r.Actions) {
		v := controls.Plain
		switch act.Tone {
		case "primary":
			v = controls.Primary
		case "danger":
			v = controls.Danger
		}
		name := act.Name
		b := w.act(u, "act:"+name, act.Label, ActionHint(act, r), v, busy, func() { a.Perform(r.ID, name) })
		if act.Tone == "danger" {
			ends = append(ends, b)
			continue
		}
		moves = append(moves, b)
		if name == "approve" {
			moves = append(moves, w.act(u, "changes:head", "Show changes", "Show the changed files, Merge and Create PR in the Agent Tasks panel", controls.Plain, false, func() { a.ShowTaskChanges(r.Task) }))
		}
	}
	if len(ends) > 0 && len(moves) > 0 {
		moves = append(moves, func(gtx C) D { return D{Size: image.Pt(gtx.Dp(12), 0)} })
	}
	done, total, text := Progress(r)
	return cards.Column(gtx, 8,
		func(gtx C) D {
			return cards.Spread(gtx,
				func(gtx C) D {
					return cards.Column(gtx, 4,
						func(gtx C) D { return u.Bold(gtx, RunTabTitle(r), 16) },
						func(gtx C) D { return cards.Wrap(gtx, 10, meta...) })
				},
				func(gtx C) D { return cards.Row(gtx, 4, append(moves, ends...)...) })
		},
		func(gtx C) D {
			return cards.Column(gtx, 4,
				func(gtx C) D {
					return cards.Spread(gtx, func(gtx C) D { return u.Text(gtx, RunStatus(r, time.Now()), "", 12) },
						func(gtx C) D { return u.Text(gtx, text, "--fg-muted", 12) })
				},
				func(gtx C) D { return progressBar(gtx, u, done, total, statusTone(RunTone(r))) })
		})
}

func statusTone(t cards.Tone) string {
	switch t {
	case "red":
		return "--danger"
	case "green":
		return "--ok"
	case "yellow":
		return "--warn"
	case "indigo":
		return "--accent"
	}
	return "--info"
}

func progressBar(gtx C, u *cards.UI, done, total int, color string) D {
	wd, h := gtx.Constraints.Max.X, gtx.Dp(4)
	shell.FillRRect(gtx, u.K.C("--bg-hover"), image.Rect(0, 0, wd, h), h/2)
	if total > 0 && done > 0 {
		shell.FillRRect(gtx, u.K.C(color), image.Rect(0, 0, wd*done/total, h), h/2)
	}
	return D{Size: image.Pt(wd, h)}
}

// notice is what the run needs or tells: held by a limit, failed, done,
// waiting for you; nothing while it runs.
func (t *runTab) notice(gtx C, r fw.RunView) D {
	a, u, w := t.a, t.a.u, t.w
	box := func(color string, lines []string, acts ...layout.Widget) D {
		ws := make([]layout.Widget, 0, len(lines)+1)
		for _, l := range lines {
			ws = append(ws, func(gtx C) D { return u.Wrapped(gtx, l, color, 13) })
		}
		if len(acts) > 0 {
			ws = append(ws, func(gtx C) D { return cards.Row(gtx, 6, acts...) })
		}
		return cards.Box(gtx, u.K.C("--bg-raised"), u.K.C(color), 10, func(gtx C) D { return cards.Column(gtx, 6, ws...) })
	}
	switch {
	case r.Hold != nil:
		var lines []string
		if more := HoldDetail(r.Hold); more != "" {
			lines = append(lines, more)
		}
		lines = append(lines, "Nothing is lost: Resume takes the step again, and this start does not count as an attempt.")
		return box("--warn", lines)
	case r.State == "failed" && r.Error != "":
		lines := []string{Capitalize(r.Error)}
		var acts []layout.Widget
		if strings.Contains(strings.Join(r.Actions, ","), "recheck") {
			lines = append(lines, AgentAnswerNote)
			_, enabled, hint := ChatButton(r, r.Current)
			acts = append(acts, w.act(u, "notice:chat", "Open chat", hint, controls.Plain, !enabled, func() { a.OpenRunChat(r, r.Current) }))
		}
		return box("--danger", lines, acts...)
	case r.State == "done":
		return box("--ok", []string{DoneNote},
			w.act(u, "notice:changes", "Show changes", "Show the changed files, Merge and Create PR in the Agent Tasks panel", controls.Primary, false, func() { a.ShowTaskChanges(r.Task) }),
			w.act(u, "notice:task", "Open task", "Open the agent task: its folder and chat", controls.Plain, false, func() { a.OpenTask(r.Task) }))
	case r.State == "waiting" && PrimaryAction(r.Actions) != nil:
		return box("--accent", []string{WaitingNote(r)})
	}
	return D{}
}

func (t *runTab) card(gtx C, title, count string, body ...layout.Widget) D {
	u := t.a.u
	head := func(gtx C) D {
		ws := []layout.Widget{func(gtx C) D { return u.Bold(gtx, title, 12) }}
		if count != "" {
			ws = append(ws, func(gtx C) D { return u.Count(gtx, count) })
		}
		return cards.Row(gtx, 6, ws...)
	}
	return cards.Box(gtx, u.K.C("--bg-raised"), u.K.C("--border"), 10, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return cards.Column(gtx, 6, append([]layout.Widget{head}, body...)...)
	})
}

// taskCard is what the run was asked to do and the note its agent gets.
func (t *runTab) taskCard(gtx C, r fw.RunView) D {
	a, u, w := t.a, t.a.u, t.w
	body := []layout.Widget{func(gtx C) D { return u.Wrapped(gtx, r.Description, "", 13) }}
	if r.Feedback != "" {
		body = append(body, func(gtx C) D { return u.Bold(gtx, "Note the agent gets", 12) }, func(gtx C) D { return u.Wrapped(gtx, r.Feedback, "", 13) })
	}
	body = append(body, func(gtx C) D {
		return cards.Row(gtx, 6,
			w.act(u, "task:open", "Open task", "Open the agent task: its folder and chat", controls.Plain, false, func() { a.OpenTask(r.Task) }),
			w.act(u, "task:changes", "Show changes", "Show the changed files, Merge and Create PR in the Agent Tasks panel", controls.Plain, false, func() { a.ShowTaskChanges(r.Task) }))
	})
	return t.card(gtx, "Task", "", body...)
}

// reposCard is each repository of a run across several.
func (t *runTab) reposCard(gtx C, r fw.RunView) D {
	if len(r.Repos) == 0 {
		return D{}
	}
	a, u, w := t.a, t.a.u, t.w
	var body []layout.Widget
	for _, repo := range r.Repos {
		var change *fw.RepoChange
		for i := range t.changes {
			if t.changes[i].Repo == repo.Name {
				change = &t.changes[i]
			}
		}
		line := RepoLine(repo, change)
		k := "repo:" + repo.Name
		body = append(body, func(gtx C) D {
			acts := []layout.Widget{w.act(u, k+":changes", "Show changes", "Show the changes in the Agent Tasks panel", controls.Plain, false, func() { a.ShowTaskChanges(repo.Task) })}
			if repo.PullRequest != "" {
				pr := repo.PullRequest
				acts = append(acts, w.act(u, k+":pr", "Pull request", pr, controls.Plain, false, func() { a.OpenURL(pr) }))
			}
			return cards.Column(gtx, 2,
				func(gtx C) D {
					return cards.Wrap(gtx, 6, func(gtx C) D { return u.Bold(gtx, repo.Name, 13) }, func(gtx C) D { return u.Text(gtx, line, "--fg-muted", 12) })
				},
				func(gtx C) D { return cards.Row(gtx, 6, acts...) })
		})
	}
	return t.card(gtx, "Repositories", strconv.Itoa(len(r.Repos)), body...)
}

// costCard is what the run cost.
func (t *runTab) costCard(gtx C, c *fw.RunCost) D {
	if c == nil {
		return D{}
	}
	u, w := t.a.u, t.w
	var body []layout.Widget
	if total := CostLabel(c.Total, c.Estimated); total != "" {
		body = append(body, func(gtx C) D { return u.Wrapped(gtx, total, "", 13) })
	} else {
		body = append(body, func(gtx C) D { return u.Wrapped(gtx, "Nothing used yet.", "--fg-muted", 13) })
	}
	if other := CostLabel(c.Other, c.Estimated); other != "" {
		body = append(body, func(gtx C) D {
			return u.Tip(gtx, w.tip.Get("cost:other"), "Chats you or an agent opened in this task's worktree, and sub-agents of a step", func(gtx C) D {
				return u.Wrapped(gtx, "Other chats in this task: "+other, "--fg-muted", 12)
			})
		})
	}
	for _, n := range CostNotes(*c) {
		body = append(body, func(gtx C) D { return u.Wrapped(gtx, n, "--fg-muted", 12) })
	}
	return t.card(gtx, "Cost", "", body...)
}

var logMarks = map[string]string{"start": "▶", "pass": "✓", "fail": "✕", "wait": "✋", "pause": "⏸", "resume": "▶", "back": "↩", "skip": "⏭", "check": "↻", "limit": "◷", "done": "⚑", "stop": "■", "info": "•"}

// logCard is the run's log: a mark per kind, the text, the time.
func (t *runTab) logCard(gtx C, r fw.RunView) D {
	u := t.a.u
	now := time.Now()
	var body []layout.Widget
	if len(r.Log) == 0 {
		body = append(body, func(gtx C) D { return u.Text(gtx, "Nothing yet.", "--fg-muted", 12) })
	}
	for _, e := range r.Log {
		body = append(body, func(gtx C) D {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(18)
					return u.Text(gtx, logMarks[LogKind(e.Text)], "--fg-muted", 12)
				}),
				layout.Flexed(1, func(gtx C) D { return u.Wrapped(gtx, e.Text, "", 12) }),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return u.Mono(gtx, FormatWhen(e.At, now), "--fg-muted") })
				}))
		})
	}
	return t.card(gtx, "Log", strconv.Itoa(len(r.Log)), body...)
}

// ---- the steps

// stepFlow is the line of step blocks; a parallel group is one column. A
// click on a block calls pick (nil: no picking).
func (a *Area) stepFlow(gtx C, w widgets, key string, steps []fw.StepView, agent string, r *fw.RunView, selected int, notes map[string]string, pick func(int)) D {
	u := a.u
	var cols []layout.Widget
	for ci, col := range FlowColumns(steps) {
		if ci > 0 {
			cols = append(cols, func(gtx C) D {
				return layout.Inset{Top: 16}.Layout(gtx, func(gtx C) D { return u.Text(gtx, "→", "--fg-faint", 14) })
			})
		}
		cols = append(cols, func(gtx C) D {
			var blocks []layout.Widget
			if col.Group != "" {
				blocks = append(blocks, func(gtx C) D { return u.Text(gtx, "At the same time: "+col.Group, "--fg-faint", 11) })
			}
			for i := col.Start; i < col.End; i++ {
				blocks = append(blocks, func(gtx C) D {
					return a.stepBlock(gtx, w, key, steps, i, agent, r, i == selected, notes[steps[i].ID], pick)
				})
			}
			return cards.Column(gtx, 4, blocks...)
		})
	}
	return cards.Wrap(gtx, 6, cols...)
}

func (a *Area) stepBlock(gtx C, w widgets, key string, steps []fw.StepView, i int, agent string, r *fw.RunView, selected bool, note string, pick func(int)) D {
	u := a.u
	s := steps[i]
	look := LookOf(r, i, s)
	click := w.click.Get(key + ":step:" + strconv.Itoa(i))
	if click.Clicked(gtx) && pick != nil {
		pick(i)
		gtx.Execute(op.InvalidateCmd{})
	}
	border := u.K.C("--border")
	if selected {
		border = u.K.C("--accent")
	}
	lines := []layout.Widget{
		func(gtx C) D {
			return cards.Row(gtx, 6, func(gtx C) D { return a.kindTile(gtx, s.Kind, 20) },
				func(gtx C) D { return u.Bold(gtx, strconv.Itoa(i+1)+". "+s.Title, 12) })
		},
		func(gtx C) D { return u.Text(gtx, StepKindLabel(s.Kind)+" · "+StepWho(s, agent), "--fg-muted", 11) },
	}
	if look.Label != "" {
		lines = append(lines, w.marker(u, key+":look:"+strconv.Itoa(i), look.Label, look.Tone, ""))
	}
	if note != "" {
		lines = append(lines, func(gtx C) D { return u.Text(gtx, note, "--fg-faint", 11) })
	}
	if h := OnFailHint(s, steps); h != "" {
		lines = append(lines, func(gtx C) D { return u.Text(gtx, h, "--fg-faint", 11) })
	}
	if c := ConditionLabel(s); c != "" {
		lines = append(lines, func(gtx C) D { return u.Text(gtx, c, "--fg-faint", 11) })
	}
	return u.Clickable(gtx, click, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(220))
		gtx.Constraints.Min.X = gtx.Dp(150)
		return cards.Box(gtx, u.K.C("--bg-raised"), border, 8, func(gtx C) D { return cards.Column(gtx, 3, lines...) })
	})
}

// detailState is what a step's detail keeps between frames: the full
// output or the artifact shown.
type detailState struct {
	key        string
	full       *fw.OutputContent
	fullNote   string
	fullOn     bool
	shownPath  string
	shownText  string
	shownNote  string
	answering  bool
	attemptSel controls.Select
}

type stepCtx struct {
	run     *fw.RunView // nil: a workflow's definition
	steps   []fw.StepView
	index   int
	agent   string
	cost    *fw.StepCost
	actions []layout.Widget
}

// stepDetail is the step picked in the line (StepDetail.tsx).
func (a *Area) stepDetail(gtx C, w widgets, st *detailState, c stepCtx) D {
	u := a.u
	s := c.steps[c.index]
	if k := s.ID + ":" + strconv.Itoa(s.Attempts); st.key != k {
		*st = detailState{key: k}
	}
	var sub []layout.Widget
	text := func(t, color string) layout.Widget {
		return func(gtx C) D { return u.Text(gtx, t, color, 12) }
	}
	who := StepWho(s, c.agent)
	if s.Kind == "script" && s.Command != "" {
		who = s.Command
	}
	sub = append(sub, text(StepKindLabel(s.Kind), "--fg-muted"), text(who, "--fg-muted"))
	if s.TakenBy != "" && s.Agent != "" {
		sub = append(sub, text("instead of "+s.Agent, "--fg-muted"))
	}
	for _, x := range []string{StepReposLabel(s), AttemptsText(s)} {
		if x != "" {
			sub = append(sub, text(x, "--fg-muted"))
		}
	}
	model := ModelKey(s)
	if c.cost != nil || s.ModelUsed != "" {
		model = ModelLabel(s)
	}
	if model != "" {
		sub = append(sub, text(model, "--fg-muted"))
	}
	if c.cost != nil {
		if spent := CostLabel(c.cost.Totals, c.cost.Estimated); spent != "" {
			sub = append(sub, text(spent, "--fg-muted"))
		}
	}
	if cond := ConditionLabel(s); cond != "" {
		sub = append(sub, text(Capitalize(cond), "--fg-muted"))
	}
	if s.Parallel != "" {
		sub = append(sub, text("At the same time: "+s.Parallel, "--fg-muted"))
	}
	if h := OnFailHint(s, c.steps); h != "" {
		sub = append(sub, text(h, "--warn"))
	}
	look := LookOf(c.run, c.index, s)
	head := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.kindTile(gtx, s.Kind, 32) }),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D {
					return cards.Column(gtx, 3,
						func(gtx C) D {
							return cards.Row(gtx, 6, text("Step "+strconv.Itoa(c.index+1), "--fg-muted"), func(gtx C) D { return u.Bold(gtx, s.Title, 14) })
						},
						func(gtx C) D { return cards.Wrap(gtx, 10, sub...) })
				})
			}),
			layout.Rigid(func(gtx C) D {
				ws := []layout.Widget{}
				if look.Label != "" {
					ws = append(ws, w.marker(u, "detail:look", look.Label, look.Tone, ""))
				}
				return cards.Row(gtx, 6, append(ws, c.actions...)...)
			}))
	}
	pane := func(title string, body ...layout.Widget) layout.Widget {
		return func(gtx C) D {
			return cards.Box(gtx, u.K.C("--bg-editor"), u.K.C("--border"), 8, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return cards.Column(gtx, 6, append([]layout.Widget{func(gtx C) D { return u.Bold(gtx, title, 12) }}, body...)...)
			})
		}
	}
	mono := func(t string) layout.Widget {
		return func(gtx C) D { return u.Mono(gtx, t, "") }
	}
	var panes []layout.Widget
	if q := s.Question; q != nil && c.run != nil {
		body := []layout.Widget{func(gtx C) D { return u.Wrapped(gtx, q.Title, "", 13) }}
		if q.Input != "" {
			body = append(body, mono(q.Input))
		}
		var btns []layout.Widget
		for _, o := range QuestionButtons(*q) {
			v := controls.Plain
			if o.Primary {
				v = controls.Primary
			}
			id, qq := o.ID, *q
			btns = append(btns, w.act(u, "q:"+o.ID, o.Name, "", v, st.answering, func() {
				st.answering = true
				a.Answer(qq, id, func() { st.answering = false })
			}))
		}
		body = append(body, func(gtx C) D { return cards.Row(gtx, 6, btns...) })
		panes = append(panes, pane(WaitingForAnswer, body...))
	}
	if s.Text != "" {
		panes = append(panes, pane("Instructions", func(gtx C) D { return u.Wrapped(gtx, s.Text, "", 13) }))
	} else {
		panes = append(panes, pane("Instructions", func(gtx C) D { return u.Wrapped(gtx, NoTextNote(s.Kind), "--fg-muted", 13) }))
	}
	if s.Failures != "" {
		panes = append(panes, pane("Failures", mono(s.Failures)))
	}
	if said := OutputLabel(s); said != "" {
		panes = append(panes, a.outputPane(w, st, c, s, said, pane, mono))
	}
	if len(s.Artifacts) > 0 {
		panes = append(panes, a.filesPane(w, st, c, s, pane, mono))
	}
	return cards.Box(gtx, u.K.C("--bg-raised"), u.K.C("--border"), 12, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return cards.Column(gtx, 10, append([]layout.Widget{head}, panes...)...)
	})
}

type paneFunc = func(title string, body ...layout.Widget) layout.Widget

// outputPane is what a step said or printed last; Full output shows the
// whole output Flint keeps of a script step's attempt.
func (a *Area) outputPane(w widgets, st *detailState, c stepCtx, s fw.StepView, label string, pane paneFunc, mono func(string) layout.Widget) layout.Widget {
	u := a.u
	var rows []fw.OutputFile
	if c.run != nil {
		rows = OutputRows(s)
	}
	runID, stepID := "", s.ID
	if c.run != nil {
		runID = c.run.ID
	}
	show := func(attempt int) {
		shell.Go(a.s, func() (fw.OutputContent, error) { return a.b.StepOutput(runID, stepID, attempt) }, func(oc fw.OutputContent, err error) {
			st.fullOn = true
			st.full, st.fullNote = nil, ""
			if err != nil {
				st.fullNote = err.Error()
				return
			}
			st.full = &oc
			st.attemptSel.Value = strconv.Itoa(oc.Attempt)
		})
	}
	title := label
	if st.fullOn {
		title = "Full output"
	}
	var tools []layout.Widget
	if len(rows) > 0 {
		if st.fullOn && len(rows) > 1 {
			if st.attemptSel.Changed() {
				if n, err := strconv.Atoi(st.attemptSel.Value); err == nil {
					show(n)
				}
			}
			opts := make([]controls.Option, len(rows))
			for i, o := range rows {
				opts[i] = controls.Option{Value: strconv.Itoa(o.Attempt), Label: "Attempt " + strconv.Itoa(o.Attempt)}
			}
			tools = append(tools, func(gtx C) D {
				gtx.Constraints.Max.X = gtx.Dp(140)
				return st.attemptSel.Layout(gtx, u.K, controls.SelectProps{Options: opts, Size: controls.SM})
			})
		}
		label := "Full output"
		if st.fullOn {
			label = "Back to the end"
		}
		tools = append(tools, w.act(u, "full", label, "", controls.Plain, false, func() {
			if st.fullOn {
				st.fullOn, st.full = false, nil
				return
			}
			show(0)
		}))
	}
	var body []layout.Widget
	if len(tools) > 0 {
		body = append(body, func(gtx C) D { return cards.Row(gtx, 6, tools...) })
	}
	if st.fullOn {
		note := st.fullNote
		if st.full != nil {
			note = OutputNote(*st.full)
		}
		body = append(body, func(gtx C) D { return u.Wrapped(gtx, note, "--fg-muted", 12) })
		if st.full != nil {
			body = append(body, mono(st.full.Text))
		}
	} else {
		body = append(body, mono(s.Output))
	}
	return pane(title, body...)
}

// filesPane is the files a step must leave: each path, its size, Show (the
// copy Flint keeps, as plain text) and Open in worktree.
func (a *Area) filesPane(w widgets, st *detailState, c stepCtx, s fw.StepView, pane paneFunc, mono func(string) layout.Widget) layout.Widget {
	u := a.u
	var body []layout.Widget
	for _, row := range ArtifactRows(s) {
		path, left := row.Path, row.Left
		body = append(body, func(gtx C) D {
			ws := []layout.Widget{func(gtx C) D { return u.Mono(gtx, path, "") }}
			if left != nil {
				ws = append(ws, func(gtx C) D { return u.Text(gtx, SizeText(left.Size), "--fg-muted", 12) })
				if !left.Kept {
					ws = append(ws, func(gtx C) D { return u.Text(gtx, left.Note, "--fg-muted", 12) })
				}
			}
			if c.run != nil && left != nil && left.Kept {
				label := "Show"
				if st.shownPath == path {
					label = "Hide"
				}
				runID, stepID := c.run.ID, s.ID
				ws = append(ws, w.act(u, "art:"+path, label, "", controls.Plain, false, func() {
					if st.shownPath == path {
						st.shownPath = ""
						return
					}
					shell.Go(a.s, func() (fw.ArtifactContent, error) { return a.b.Artifact(runID, stepID, path) }, func(ac fw.ArtifactContent, err error) {
						st.shownPath, st.shownText, st.shownNote = path, "", ""
						switch {
						case err != nil:
							st.shownNote = err.Error()
						case ac.Binary:
							st.shownNote = "This file is not text (" + SizeText(ac.Size) + "): open it in the worktree."
						default:
							st.shownText = ac.Text
							if ac.Cut {
								st.shownNote = "Only the first 1 MiB is shown."
							}
						}
					})
				}))
			}
			if c.run != nil {
				task := c.run.Task
				ws = append(ws, w.act(u, "artopen:"+path, "Open in worktree", "", controls.Plain, false, func() { a.OpenInWorktree(task, path) }))
			}
			return cards.Wrap(gtx, 8, ws...)
		})
	}
	if st.shownPath != "" {
		if st.shownNote != "" {
			body = append(body, func(gtx C) D { return u.Wrapped(gtx, st.shownNote, "--fg-muted", 12) })
		}
		if st.shownText != "" {
			body = append(body, mono(st.shownText))
		}
	}
	return pane("Files it must leave", body...)
}
