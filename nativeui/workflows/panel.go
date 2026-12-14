package workflows

import (
	"image"
	"path/filepath"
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

type (
	C = layout.Context
	D = layout.Dimensions
)

// widgets keeps a view's buttons, tooltips and clickables between frames.
type widgets struct {
	btn   cards.Pool[controls.Button]
	tip   cards.Pool[controls.Tooltip]
	click cards.Pool[widget.Clickable]
}

func newWidgets() widgets {
	return widgets{btn: cards.Pool[controls.Button]{}, tip: cards.Pool[controls.Tooltip]{}, click: cards.Pool[widget.Clickable]{}}
}

// act is a small button with a tooltip that runs f when clicked.
func (w widgets) act(u *cards.UI, key, label, hint string, v controls.Variant, disabled bool, f func()) layout.Widget {
	return func(gtx C) D {
		b := w.btn.Get(key)
		if b.Clicked() && !disabled {
			f()
			gtx.Execute(op.InvalidateCmd{})
		}
		return u.Tip(gtx, w.tip.Get(key), hint, func(gtx C) D {
			return b.Layout(gtx, u.K, controls.ButtonProps{Label: label, Variant: v, Size: controls.SM, Disabled: disabled})
		})
	}
}

func (w widgets) marker(u *cards.UI, key, label string, tone cards.Tone, hint string) layout.Widget {
	return func(gtx C) D { return u.Marker(gtx, w.tip.Get(key), label, tone, hint) }
}

// panel is the Workflows panel (WorkflowsPanel.tsx).
type panel struct {
	a                  *Area
	w                  widgets
	run, refresh, more controls.IconButton
	list               widget.List
	collapsed          map[string]bool
	dir                string
}

func newPanel(a *Area) *panel {
	p := &panel{a: a, w: newWidgets(), collapsed: map[string]bool{"finished": true}}
	p.list.Axis = layout.Vertical
	return p
}

// SetActive reads the runs and the active folder's workflows when shown.
func (p *panel) SetActive(on bool) {
	if on {
		p.a.LoadRuns()
		p.dir = p.a.s.ActiveRoot()
		p.a.LoadList(p.dir)
	}
}

func (p *panel) moreMenu() []shell.MenuItem {
	a := p.a
	items := []shell.MenuItem{
		{Label: "Run Workflow…", Run: func() { a.OpenRunDialog("", "") }},
		{Label: "New Workflow…", Run: a.OpenNewDialog},
		{Label: "Coordinate with Agent…", Run: func() { a.notYet("Coordinate with Agent") }},
	}
	if _, ok := a.s.Commands.Get("projects.board"); ok {
		items = append(items, shell.MenuItem{Separator: true}, shell.MenuItem{Label: "Open project board", Run: func() { a.s.Commands.Run("projects.board") }})
	}
	return items
}

func (p *panel) Layout(gtx C) D {
	a, u, w := p.a, p.a.u, p.w
	// The folder follows the active tab.
	if dir := a.s.ActiveRoot(); dir != p.dir {
		p.dir = dir
		a.LoadList(dir)
	}
	if p.run.Clicked() {
		a.OpenRunDialog("", "")
	}
	if p.refresh.Clicked() {
		a.LoadRuns()
		a.LoadList(p.dir)
	}
	if p.more.Clicked() {
		a.s.OpenMenu(p.moreMenu())
	}
	var rows []layout.Widget
	if a.err != "" {
		rows = append(rows, func(gtx C) D { return u.Placeholder(gtx, a.err, "--danger") })
	}
	rows = append(rows, p.runs()...)
	rows = append(rows, p.available()...)
	rows = append(rows, p.scheduleRows()...)
	icon := func(key string, b *controls.IconButton, name, hint string) layout.Widget {
		return func(gtx C) D {
			return u.Tip(gtx, w.tip.Get(key), hint, func(gtx C) D {
				return b.Layout(gtx, u.K, controls.IconButtonProps{Icon: name, Variant: controls.Ghost, Size: controls.SM})
			})
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return u.Header(gtx, "WORKFLOWS", func(gtx C) D {
				return cards.Row(gtx, 0, icon("hdr:run", &p.run, "plus", "Run Workflow…"), icon("hdr:refresh", &p.refresh, "refresh", "Refresh"),
					icon("hdr:more", &p.more, "more", "Run or write a workflow"))
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			return p.list.Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
		}))
}

func (p *panel) runs() []layout.Widget {
	a, u, w := p.a, p.a.u, p.w
	if !a.loaded {
		return nil
	}
	if len(a.runs) == 0 {
		return []layout.Widget{func(gtx C) D {
			return cards.Column(gtx, 0,
				func(gtx C) D {
					return u.Placeholder(gtx, "A workflow is a repeatable way to deliver a change: steps that agents, scripts and you take in order, the same way every time. Nothing has run yet.", "")
				},
				func(gtx C) D {
					return layout.Inset{Left: 8}.Layout(gtx, w.act(u, "empty:run", "Run Workflow…", "", controls.Link, false, func() { a.OpenRunDialog("", "") }))
				})
		}}
	}
	var rows []layout.Widget
	for _, g := range GroupRuns(a.runs) {
		open := !p.collapsed[g.ID]
		rows = append(rows, func(gtx C) D {
			d, clicked := u.Section(gtx, w.click.Get("group:"+g.ID), g.Title, "", strconv.Itoa(len(g.Runs)), open)
			if clicked {
				p.collapsed[g.ID] = open
			}
			return d
		})
		if open {
			for _, r := range g.Runs {
				rows = append(rows, func(gtx C) D { return p.runRow(gtx, r) })
			}
		}
	}
	return rows
}

// runRow is a run as a TaskCard: the state, the title, the step dots and
// the workflow, the status sentence; its primary action in the actions.
func (p *panel) runRow(gtx C, r fw.RunView) D {
	a, u, w := p.a, p.a.u, p.w
	k := "run:" + r.ID
	open := w.click.Get(k + ":open")
	if open.Clicked(gtx) {
		a.OpenRun(r.ID)
	}
	meta := []layout.Widget{func(gtx C) D { return a.stepDots(gtx, w, k, r) }, func(gtx C) D { return u.Text(gtx, r.Workflow, "--fg-muted", 12) }}
	if s := RunReposLabel(r); s != "" {
		meta = append(meta, func(gtx C) D { return u.Text(gtx, s, "--fg-muted", 12) })
	}
	if s := OriginText(r.Origin); s != "" {
		meta = append(meta, func(gtx C) D { return u.Text(gtx, s, "--fg-muted", 12) })
	}
	var acts []layout.Widget
	if pa := PrimaryAction(r.Actions); pa != nil {
		name := pa.Name
		acts = append(acts, w.act(u, k+":primary", pa.Label, ActionHint(*pa, r), controls.Ghost, a.Busy(r.ID), func() { a.Perform(r.ID, name) }))
	}
	return u.Tip(gtx, w.tip.Get(k), RunTooltip(r), func(gtx C) D {
		return u.TaskCard(gtx, cards.Card{
			Status:  w.marker(u, k+":state", RunStateLabel(r), RunTone(r), ""),
			Label:   RunTabTitle(r),
			Meta:    meta,
			Notes:   []cards.Note{{Text: RunStatus(r, time.Now())}},
			Actions: acts,
			Open:    open,
		})
	})
}

// stepDots is a run's progress in a row: a segment per step in the colour
// of its state, and "2/5".
func (a *Area) stepDots(gtx C, w widgets, k string, r fw.RunView) D {
	u := a.u
	done, total, text := Progress(r)
	return u.Tip(gtx, w.tip.Get(k+":dots"), text, func(gtx C) D {
		return cards.Row(gtx, 4,
			func(gtx C) D {
				sz := image.Pt(gtx.Dp(10), gtx.Dp(4))
				gap := gtx.Dp(2)
				for i, s := range r.Steps {
					x := i * (sz.X + gap)
					shell.FillRRect(gtx, u.K.C(statusColor(LookOf(&r, i, s).Status)), image.Rect(x, 0, x+sz.X, sz.Y).Add(image.Pt(0, gtx.Dp(5))), gtx.Dp(2))
				}
				n := len(r.Steps)
				return D{Size: image.Pt(max(0, n*(sz.X+gap)-gap), gtx.Dp(14))}
			},
			func(gtx C) D { return u.Text(gtx, strconv.Itoa(done)+"/"+strconv.Itoa(total), "--fg-muted", 11) })
	})
}

// statusColor is the theme colour of a step's status.
func statusColor(status string) string {
	switch status {
	case "done":
		return "--ok"
	case "running":
		return "--info"
	case "failed":
		return "--danger"
	case "asking", "waiting":
		return "--accent"
	case "paused", "queued", "skipped":
		return "--warn"
	}
	return "--border"
}

func (p *panel) available() []layout.Widget {
	a, u, w := p.a, p.a.u, p.w
	dir := p.dir
	if dir == "" {
		return []layout.Widget{func(gtx C) D { return u.Placeholder(gtx, "Open a folder to see the workflows you can run in it.", "") }}
	}
	l, lerr := a.Listed(dir)
	count := ""
	if l != nil {
		count = strconv.Itoa(len(l.Workflows))
	}
	rows := []layout.Widget{func(gtx C) D { return u.Group(gtx, "Workflows in "+filepath.Base(dir), count) }}
	if lerr != "" {
		rows = append(rows, func(gtx C) D { return u.Placeholder(gtx, lerr, "--danger") })
	}
	if l == nil {
		return rows
	}
	if l.Restricted {
		rows = append(rows, func(gtx C) D {
			return u.Notice(gtx, w.marker(u, "restricted", "Restricted Mode", "warn", ""), RestrictedNote(l.Hidden), "--fg-muted",
				w.act(u, "trust", "Trust Folder…", dir, controls.Ghost, false, func() { a.TrustFolder(dir) }))
		})
	}
	for _, wf := range l.Workflows {
		rows = append(rows, func(gtx C) D { return p.workflowRow(gtx, dir, wf) })
	}
	if len(l.Workflows) == 0 && !l.Restricted {
		rows = append(rows, func(gtx C) D {
			return cards.Column(gtx, 0,
				func(gtx C) D {
					return u.Placeholder(gtx, "This folder has no workflow of its own yet, and none is built in. A workflow is one Markdown file in .flint/workflows.", "")
				},
				func(gtx C) D {
					return layout.Inset{Left: 8}.Layout(gtx, w.act(u, "empty:new", "New Workflow…", "", controls.Link, false, a.OpenNewDialog))
				})
		})
	}
	if len(l.Problems) > 0 {
		rows = append(rows, func(gtx C) D { return u.Group(gtx, "Problems", strconv.Itoa(len(l.Problems))) })
		for _, pr := range l.Problems {
			file, reason := "A workflow file", pr
			if i := strings.Index(pr, ": "); i > 0 {
				file, reason = pr[:i], pr[i+2:]
			}
			rows = append(rows, func(gtx C) D {
				return u.TaskCard(gtx, cards.Card{Label: file, Notes: []cards.Note{{Text: reason, Tone: "error"}}})
			})
		}
	}
	return rows
}

// workflowRow is a workflow as a TaskCard: name, kinds, steps and source,
// description; Run…, View and Open.
func (p *panel) workflowRow(gtx C, dir string, wf fw.WorkflowView) D {
	a, u, w := p.a, p.a.u, p.w
	k := "wf:" + dir + ":" + wf.Name
	ok := Usable(wf)
	open := w.click.Get(k + ":open")
	if open.Clicked(gtx) {
		a.OpenWorkflowView(dir, wf.Name)
	}
	text := func(s string) layout.Widget {
		return func(gtx C) D { return u.Text(gtx, s, "--fg-muted", 12) }
	}
	var meta []layout.Widget
	var badges []layout.Widget
	if ok {
		meta = append(meta, func(gtx C) D { return a.kindSummary(gtx, w, k+":kinds", wf.Steps) }, text(StepCount(len(wf.Steps))), text(SourceLabel(wf.Source)))
	} else {
		meta = append(meta, text(SourceLabel(wf.Source)))
	}
	if wf.Problem != "" {
		badges = append(badges, w.marker(u, k+":src", SourceLabel(wf.Source), "error", ""))
	}
	if h := History(a.runs, dir, wf.Name); len(h) > 0 {
		meta = append(meta, func(gtx C) D { return a.historyStrip(gtx, w, k+":history", h) })
	}
	var notes []cards.Note
	if wf.Description != "" {
		notes = append(notes, cards.Note{Text: wf.Description})
	}
	if wf.Problem != "" {
		notes = append(notes, cards.Note{Text: wf.Problem, Tone: "error"})
	}
	runHint := "Run " + wf.Name + ": you say what to do, then pick the agent"
	if !ok {
		runHint = "Can't run: " + firstNonEmpty(wf.Problem, "it has no steps")
	}
	acts := []layout.Widget{
		w.act(u, k+":run", "Run…", runHint, controls.Ghost, !ok, func() { a.OpenRunDialog(wf.Name, dir) }),
		w.act(u, k+":view", "View", "Show "+wf.Name+" as a diagram", controls.Ghost, false, func() { a.OpenWorkflowView(dir, wf.Name) }),
	}
	if wf.Path != "" {
		path := wf.Path
		acts = append(acts, w.act(u, k+":file", "Open", "Open "+path, controls.Ghost, false, func() { a.openFile(path) }))
	}
	return u.Tip(gtx, w.tip.Get(k), firstNonEmpty(wf.Path, "Built in"), func(gtx C) D {
		return u.TaskCard(gtx, cards.Card{Label: wf.Name, Badges: badges, Meta: meta, Notes: notes, Actions: acts, Open: open})
	})
}

func (p *panel) scheduleRows() []layout.Widget {
	a, u, w := p.a, p.a.u, p.w
	if len(a.schedules) == 0 {
		return nil
	}
	rows := []layout.Widget{func(gtx C) D { return u.Group(gtx, "Schedules", strconv.Itoa(len(a.schedules))) }}
	now := time.Now()
	for _, s := range a.schedules {
		k := "sched:" + s.Name
		rows = append(rows, func(gtx C) D {
			lines := ScheduleLines(s, now)
			var notes []cards.Note
			if s.Changed {
				notes = append(notes, cards.Note{Text: ScheduleChangedNote, Tone: "warn"})
			}
			tone := cards.Tone("")
			if s.Next <= 0 {
				tone = "warn"
			}
			notes = append(notes, cards.Note{Text: lines[0], Tone: tone})
			for _, l := range lines[1:] {
				notes = append(notes, cards.Note{Text: l})
			}
			var acts []layout.Widget
			if s.Changed {
				acts = append(acts, w.act(u, k+":review", "Review and accept…", "See the workflow as it is now, then accept it", controls.Ghost, false, func() { a.OpenScheduleReview(s) }))
			}
			if s.LastRun != "" {
				last := s.LastRun
				acts = append(acts, w.act(u, k+":last", "Last run", "Open the run it started last", controls.Ghost, false, func() { a.OpenRun(last) }))
			}
			meta := []layout.Widget{
				func(gtx C) D { return u.Text(gtx, s.Workflow, "--fg-muted", 12) },
				func(gtx C) D { return u.Text(gtx, ScheduleWhen(s), "--fg-muted", 12) },
				func(gtx C) D { return u.Text(gtx, filepath.Base(s.Folder), "--fg-muted", 12) },
			}
			return u.Tip(gtx, w.tip.Get(k), s.Task+"\n"+s.Folder, func(gtx C) D {
				return u.TaskCard(gtx, cards.Card{Label: s.Name, Meta: meta, Notes: notes, Actions: acts})
			})
		})
	}
	rows = append(rows, func(gtx C) D {
		return layout.Inset{Left: 8, Bottom: 8}.Layout(gtx, w.act(u, "sched:edit", "Edit schedules…", "Settings ▸ Workflows", controls.Link, false, a.OpenSettings))
	})
	return rows
}

func (a *Area) openFile(path string) { a.s.Bus.Publish(filesOpen(path)) }
