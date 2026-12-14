package agents

import (
	"fmt"
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/internal/git"
	"flint/internal/settings"
	"flint/nativeui/github"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The Agent Tasks panel (components/tasks/TasksPanel.tsx) and its New Agent
// Task form (NewTaskForm.tsx; the web UI shows it as a dialog, here it
// opens at the top of the panel).

type tasksPanel struct {
	a      *Area
	list   widget.List
	clicks clicks
	btns   buttons
	tips   tips
	plus   controls.IconButton
	form   *newTaskForm
}

func newTasksPanel(a *Area) *tasksPanel {
	p := &tasksPanel{a: a, clicks: clicks{}, btns: buttons{}, tips: tips{}}
	p.list.Axis = layout.Vertical
	return p
}

// SetActive follows the tasks while the panel is shown.
func (p *tasksPanel) SetActive(active bool) { p.a.follow(active) }

func (p *tasksPanel) openForm() {
	if p.form == nil {
		p.form = newTaskFormFor(p.a)
	}
}

// FormOpen reports whether the New Agent Task form is open (tests).
func (a *Area) FormOpen() bool { return a.tasksPanel.form != nil }

func (p *tasksPanel) Layout(gtx C) D {
	a := p.a
	var entries []layout.Widget
	if p.form != nil {
		entries = append(entries, p.form.layout)
	}
	if a.tasks.err != "" {
		entries = append(entries, func(gtx C) D {
			return layout.UniformInset(12).Layout(gtx, func(gtx C) D { return a.wrapped(gtx, a.tasks.err, "--danger", 13) })
		})
	}
	for _, g := range GroupRows(a.tasks.list) {
		entries = append(entries, p.groupWidgets(g)...)
	}
	if a.tasks.err == "" && len(a.tasks.list) == 0 && a.tasks.loaded && p.form == nil {
		entries = append(entries, func(gtx C) D {
			return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
				return column(gtx, 6,
					func(gtx C) D {
						return a.wrapped(gtx, "No agent tasks. New Agent Task… gives an agent its own branch and worktree, so several can work in parallel.", "--fg-muted", 13)
					},
					func(gtx C) D {
						d, ok := a.btn(gtx, p.btns.get("new"), "New Agent Task…", controls.Link, false)
						if ok {
							a.OpenNewTask()
						}
						return d
					})
			})
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return a.header(gtx, "Agent Tasks", func(gtx C) D {
				return p.tips.get("plus").Layout(gtx, a.kit, controls.TooltipProps{Text: "New Agent Task…", Below: true}, func(gtx C) D {
					d := p.plus.Layout(gtx, a.kit, controls.IconButtonProps{Icon: "plus", Variant: controls.Ghost, Size: controls.SM})
					if p.plus.Clicked() {
						a.OpenNewTask()
						gtx.Execute(op.InvalidateCmd{})
					}
					return d
				})
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			return material.List(a.s.Mat, &p.list).Layout(gtx, len(entries), func(gtx C, i int) D {
				return entries[i](gtx)
			})
		}))
}

// groupWidgets are a row of the panel: a task, or a group's heading and its
// tasks.
func (p *tasksPanel) groupWidgets(g TaskGroupRow) []layout.Widget {
	a := p.a
	var out []layout.Widget
	labels := map[string]string{}
	switch {
	case g.Joint != "":
		lead := g.Tasks[0]
		meta := fmt.Sprintf("one agent · %d repositories · %s", len(g.Tasks), GroupSummary(g.Tasks))
		out = append(out, p.heading(lead.Title, meta, nil))
	case g.Group != "":
		labels = AttemptLabels(g.Tasks)
		var compare layout.Widget
		if _, ok := a.compareBackend(); ok {
			group := g.Group
			compare = func(gtx C) D {
				return p.tips.get("cmp:"+group).Layout(gtx, a.kit, controls.TooltipProps{Text: "Compare what each task changed, file by file"}, func(gtx C) D {
					d, ok := a.btn(gtx, p.btns.get("compare:"+group), "Compare", controls.Ghost, false)
					if ok {
						a.OpenCompare(group)
					}
					return d
				})
			}
		}
		out = append(out, p.heading(g.Tasks[0].Title, GroupSummary(g.Tasks), compare))
	}
	for _, t := range g.Tasks {
		label := labels[t.ID]
		if g.Joint != "" {
			label = ProjectName(t.Checkout)
		}
		keep := g.Group != ""
		out = append(out, func(gtx C) D { return p.layoutTask(gtx, t, label, keep) })
	}
	return out
}

func (p *tasksPanel) heading(title, meta string, actions layout.Widget) layout.Widget {
	a := p.a
	return func(gtx C) D {
		return layout.Inset{Left: 12, Right: 8, Top: 8, Bottom: 2}.Layout(gtx, func(gtx C) D {
			text := func(gtx C) D {
				return column(gtx, 2,
					func(gtx C) D { return a.text(gtx, title, "--fg", controls.TextStyle{Weight: font.SemiBold}) },
					func(gtx C) D { return a.muted(gtx, meta) })
			}
			if actions == nil {
				return text(gtx)
			}
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return spread(gtx, text, actions)
		})
	}
}

func (p *tasksPanel) layoutTask(gtx C, t TaskView, label string, keep bool) D {
	a := p.a
	acts := ActionsOf(t)
	state, stLabel, hint := TaskStateInfo(t.State)
	if t.Stale {
		state, stLabel, hint = "stale", "stale", "The worktree folder is gone"
	} else if t.Error != "" {
		hint = t.Error
	} else if t.Blocked != "" {
		hint = t.Blocked
	}
	changes, known := a.tasks.changes[t.ID]
	status := FormatChanges(changes.Count, changes.Added, changes.Deleted, known)
	switch {
	case t.Stale:
		status = "worktree gone"
	case t.Merged:
		status = "merged"
	case t.State == "queued":
		status = ""
	}
	open := a.tasks.expanded[t.ID]
	busy := a.tasks.busy[t.ID]
	title := t.Title
	if label != "" {
		title = label
	}
	head := p.clicks.get("head:" + t.ID)
	if acts.Diff && head.Clicked(gtx) {
		a.ToggleChanges(t)
	}
	var meta []string
	meta = append(meta, t.Branch)
	if status != "" {
		meta = append(meta, status)
	}
	if t.Ahead > 0 && !t.Merged {
		meta = append(meta, "↑"+strconv.Itoa(t.Ahead))
	}
	if u := FormatTaskUsage(t); u != "" {
		meta = append(meta, u)
	}
	d := layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 4}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return column(gtx, 3,
			func(gtx C) D {
				body := func(gtx C) D {
					return layout.UniformInset(4).Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return column(gtx, 3,
							func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D {
										if !acts.Diff {
											return D{}
										}
										tw := "chevronRight"
										if open {
											tw = "chevronDown"
										}
										return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D { return a.kit.Icon(gtx, tw, 12, a.kit.C("--fg-muted")) })
									}),
									layout.Rigid(func(gtx C) D { return a.stateBadge(gtx, p.tips.get("st:"+t.ID), state, stLabel, hint) }),
									layout.Rigid(layout.Spacer{Width: 6}.Layout),
									layout.Flexed(1, func(gtx C) D { return a.text(gtx, title, "--fg", controls.TextStyle{}) }),
									layout.Rigid(func(gtx C) D {
										if t.Joint == "" {
											return D{}
										}
										txt := "lead's chat"
										if t.Lead {
											txt = "lead"
										}
										var b controls.Badge
										return b.Layout(gtx, a.kit, controls.BadgeProps{Text: txt})
									}),
									layout.Rigid(func(gtx C) D {
										// The checks of the task's pull request (TaskCard ci).
										c, ok := a.TaskCI(t)
										if !ok {
											return D{}
										}
										st, title, ok := github.TaskCIBadge(c)
										if !ok {
											return D{}
										}
										return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D {
											return p.tips.get("ci:"+t.ID).Layout(gtx, a.kit, controls.TooltipProps{Text: title}, func(gtx C) D {
												var b controls.Badge
												return b.Layout(gtx, a.kit, controls.BadgeProps{Text: "CI", Color: ciBadgeColor(st)})
											})
										})
									}))
							},
							func(gtx C) D { return a.muted(gtx, strings.Join(meta, "  ")) },
							func(gtx C) D {
								note := ""
								switch {
								case t.State == "failed" && t.Error != "":
									note = t.Error
								case t.State == "queued" && t.Blocked != "":
									note = t.Blocked
								}
								if note == "" {
									return D{}
								}
								return a.wrapped(gtx, note, "--danger", 12)
							})
					})
				}
				if !acts.Diff {
					return body(gtx)
				}
				return a.clickable(gtx, head, body)
			},
			func(gtx C) D { return p.layoutActions(gtx, t, acts, open, busy, keep) },
			func(gtx C) D {
				if !open || !known {
					return D{}
				}
				return p.layoutFiles(gtx, changes)
			})
	})
	shell.Fill(gtx, a.kit.C("--border"), image.Rect(0, d.Size.Y-1, d.Size.X, d.Size.Y))
	return d
}

func (p *tasksPanel) layoutFiles(gtx C, c git.DiffStat) D {
	a := p.a
	var ws []layout.Widget
	for _, f := range c.Files {
		name := f.Path[strings.LastIndexByte(f.Path, '/')+1:]
		dir := ""
		if i := strings.LastIndexByte(f.Path, '/'); i >= 0 {
			dir = f.Path[:i]
		}
		stat := fmt.Sprintf("+%d −%d", f.Added, f.Deleted)
		if f.Binary {
			stat = "bin"
		}
		col := "--fg"
		if f.Untracked {
			col = "--untracked"
		}
		ws = append(ws, func(gtx C) D {
			return layout.Inset{Left: 24}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return spread(gtx, func(gtx C) D {
					return row(gtx, 6,
						func(gtx C) D { return a.text(gtx, name, col, controls.TextStyle{Size: 12}) },
						func(gtx C) D { return a.muted(gtx, dir) })
				}, func(gtx C) D { return a.text(gtx, stat, "--fg-muted", controls.TextStyle{Size: 12, Mono: true}) })
			})
		})
	}
	if c.Truncated {
		ws = append(ws, func(gtx C) D {
			return layout.Inset{Left: 24}.Layout(gtx, func(gtx C) D {
				return a.muted(gtx, fmt.Sprintf("…and %d more files", c.Count-len(c.Files)))
			})
		})
	}
	return column(gtx, 2, ws...)
}

// layoutActions are the task's buttons (TaskActions). keep: in a group,
// Merge and Create PR choose the winner.
func (p *tasksPanel) layoutActions(gtx C, t TaskView, acts TaskActions, open, busy, keep bool) D {
	a := p.a
	id := t.ID
	var ws []layout.Widget
	add := func(key, label string, on bool, disabled bool, run func()) {
		if !on {
			return
		}
		b := p.btns.get(key + ":" + id)
		ws = append(ws, func(gtx C) D {
			d, ok := a.btn(gtx, b, label, controls.Ghost, disabled)
			if ok {
				run()
			}
			return d
		})
	}
	add("startNow", "Start now", acts.StartNow, busy, func() { a.StartQueuedNow(t) })
	add("open", "Open", acts.Open, busy, func() { a.OpenTask(t) })
	diff := "Show diff"
	if open {
		diff = "Hide diff"
	}
	add("diff", diff, acts.Diff, false, func() { a.ToggleChanges(t) })
	add("ask", "✦ Ask agent", acts.AskAgent, false, func() { a.AskAboutTask(t) })
	merge, pr := "Merge", "Create PR"
	if keep {
		merge, pr = "Keep: Merge", "Keep: PR"
	}
	add("merge", merge, acts.Merge, busy, func() {
		if keep {
			a.KeepTask(t, true)
		} else {
			a.MergeTask(t, func(bool) {})
		}
	})
	add("pr", pr, acts.PR, busy, func() {
		if keep {
			a.KeepTask(t, false)
		} else {
			a.CreatePullRequest(t, func(bool) {})
		}
	})
	add("openPR", "Open PR", t.PullRequest != "", false, func() {
		url := t.PullRequest
		go func() {
			if err := a.b.OpenURL(url); err != nil {
				a.s.Toast(err.Error(), shell.ToastError)
			}
		}()
	})
	if c, ok := a.TaskCI(t); ok {
		fix := "✦ Fix CI"
		if c.Fixing {
			fix = "Reading the log…"
		}
		add("fixCI", fix, c.CanFix(), c.Fixing, func() { a.FixTaskCI(t) })
		review := "✦ Review comments"
		if c.Drafting {
			review = "Reading comments…"
		}
		add("review", review, c.CanAddressReview(), c.Drafting, func() { a.AddressTaskReview(t) })
	}
	add("remove", "Remove", true, busy, func() { a.RemoveTask(t) })
	return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D {
		return wrapRow(gtx, ws)
	})
}

// wrapRow lays widgets out left to right and wraps them onto new lines.
func wrapRow(gtx C, ws []layout.Widget) D {
	maxW := gtx.Constraints.Max.X
	x, y, lineH, width := 0, 0, 0, 0
	gap := gtx.Dp(2)
	for _, w := range ws {
		g := gtx
		g.Constraints.Min = image.Point{}
		m := shell.Record(g, w)
		sz := m.Dims.Size
		if x > 0 && x+sz.X > maxW {
			x, y, lineH = 0, y+lineH+gap, 0
		}
		st := opOffset(gtx, image.Pt(x, y))
		m.Call.Add(gtx.Ops)
		st.Pop()
		x += sz.X + gap
		lineH = max(lineH, sz.Y)
		width = max(width, x)
	}
	return D{Size: image.Pt(min(width, maxW), y+lineH)}
}

// newTaskForm is New Agent Task: what to do, which agent, from which branch
// (NewTaskForm.tsx).
type newTaskForm struct {
	a        *Area
	desc     controls.TextArea
	agent    controls.Select
	base     controls.Select
	compare  controls.Checkbox
	attempts controls.Select
	extra    map[string]*controls.Checkbox
	cancel   controls.Button
	start    controls.Button
	branches []git.Branch
	cfg      settings.AgentTasks
	busy     bool
	err      string
	focused  bool
}

func newTaskFormFor(a *Area) *newTaskForm {
	f := &newTaskForm{a: a, extra: map[string]*controls.Checkbox{}}
	f.attempts.Value = "1"
	root := a.s.ActiveRoot()
	type loaded struct {
		branches []git.Branch
		agents   []string
		cfg      settings.AgentTasks
	}
	// Read again: definitions are files that change while Flint runs.
	shell.Go(a.s, func() (loaded, error) {
		br, err := a.b.Branches(root)
		return loaded{br, a.b.Agents(), a.b.AgentTaskSettings()}, err
	}, func(l loaded, err error) {
		f.cfg = l.cfg
		if l.agents != nil {
			a.agents = l.agents
		}
		if err != nil {
			f.err = "This folder is not a git repository: agent tasks need one."
			return
		}
		for _, b := range l.branches {
			if !b.Remote {
				f.branches = append(f.branches, b)
			}
		}
		if f.base.Value == "" {
			for _, b := range f.branches {
				if b.Current {
					f.base.Value = b.Name
				}
			}
			if f.base.Value == "" && len(f.branches) > 0 {
				f.base.Value = f.branches[0].Name
			}
		}
	})
	return f
}

// plan is the agents the tasks go to.
func (f *newTaskForm) plan() []string {
	a := f.a
	chosen := f.agent.Value
	if chosen == "" || !slices.Contains(a.agents, chosen) {
		chosen = a.quickAgent()
	}
	if !f.compare.Checked {
		return PlanAgents([]string{chosen}, 1)
	}
	list := []string{chosen}
	for _, ag := range a.agents {
		if cb := f.extra[ag]; cb != nil && cb.Checked && ag != chosen {
			list = append(list, ag)
		}
	}
	n, _ := strconv.Atoi(f.attempts.Value)
	return PlanAgents(list, n)
}

func (f *newTaskForm) submit() {
	plan := f.plan()
	if f.busy || strings.TrimSpace(f.desc.Text()) == "" || f.base.Value == "" || PlanProblem(plan) != "" {
		return
	}
	f.busy, f.err = true, ""
	f.a.StartTasks(f.desc.Text(), plan, f.base.Value, func(problem string) {
		f.busy = false
		if problem != "" {
			f.err = problem
			return
		}
		f.a.tasksPanel.form = nil
	})
}

func (f *newTaskForm) layout(gtx C) D {
	a := f.a
	if _, ok := f.desc.Submitted(); ok {
		f.submit()
	}
	plan := f.plan()
	problem := ""
	if len(plan) > 0 && plan[0] != "" {
		problem = PlanProblem(plan)
	}
	ready := !f.busy && strings.TrimSpace(f.desc.Text()) != "" && len(plan) > 0 && plan[0] != "" && f.base.Value != "" && problem == ""
	if !f.focused {
		f.focused = true
		f.desc.Focus(gtx)
	}
	startLabel := "Start"
	switch {
	case f.busy:
		startLabel = "Starting…"
	case len(plan) > 1:
		startLabel = fmt.Sprintf("Start %d tasks", len(plan))
	}
	return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return box(gtx, a.kit.C("--bg-raised"), a.kit.C("--border"), 10, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return column(gtx, 8,
				func(gtx C) D { return a.bold(gtx, "New Agent Task") },
				func(gtx C) D {
					return f.desc.Layout(gtx, a.kit, controls.TextAreaProps{Label: "Task", Size: controls.LG, SubmitOnMod: true,
						Placeholder: "What should the agent do? The first line names the branch."})
				},
				func(gtx C) D {
					if len(a.agents) == 0 {
						return a.wrapped(gtx, "No agent installed (claude, codex or a custom agent in Settings › Agents)", "--fg-muted", 12)
					}
					if f.agent.Value == "" {
						f.agent.Value = a.quickAgent()
					}
					var opts []controls.Option
					for _, ag := range a.agents {
						hint := ""
						if ag == a.preferred {
							hint = "default"
						}
						opts = append(opts, AgentOption(ag, a.defined, hint))
					}
					return column(gtx, 4,
						func(gtx C) D { return a.muted(gtx, "Agent") },
						func(gtx C) D {
							return f.agent.Layout(gtx, a.kit, controls.SelectProps{Options: opts, Block: true, Size: controls.SM})
						})
				},
				func(gtx C) D {
					var opts []controls.Option
					for _, b := range f.branches {
						o := controls.Option{Value: b.Name, Label: b.Name}
						if b.Current {
							o.Hint = "current"
						}
						opts = append(opts, o)
					}
					return column(gtx, 4,
						func(gtx C) D { return a.muted(gtx, "From branch") },
						func(gtx C) D {
							return f.base.Layout(gtx, a.kit, controls.SelectProps{Options: opts, Block: true, Size: controls.SM, Search: controls.SearchOn})
						})
				},
				func(gtx C) D {
					if len(a.agents) == 0 {
						return D{}
					}
					return f.compare.Layout(gtx, a.kit, controls.CheckboxProps{Label: "Compare agents: give the same task to several agents or attempts"})
				},
				func(gtx C) D {
					if !f.compare.Checked {
						return D{}
					}
					chosen := f.agent.Value
					var ws []layout.Widget
					for _, ag := range a.agents {
						if ag == chosen {
							continue
						}
						cb := f.extra[ag]
						if cb == nil {
							cb = &controls.Checkbox{}
							f.extra[ag] = cb
						}
						ws = append(ws, func(gtx C) D {
							return cb.Layout(gtx, a.kit, controls.CheckboxProps{Label: "also " + AgentLabel(ag, a.defined)})
						})
					}
					if len(a.agents) < 2 {
						ws = append(ws, func(gtx C) D { return a.muted(gtx, "Only one agent is installed: use several attempts.") })
					}
					var opts []controls.Option
					for i := 1; i <= MaxGroup; i++ {
						opts = append(opts, controls.Option{Value: strconv.Itoa(i), Label: strconv.Itoa(i)})
					}
					ws = append(ws, func(gtx C) D { return a.muted(gtx, "Attempts per agent") },
						func(gtx C) D {
							return f.attempts.Layout(gtx, a.kit, controls.SelectProps{Options: opts, Size: controls.SM})
						})
					return column(gtx, 4, ws...)
				},
				func(gtx C) D {
					note := "Flint creates a branch " + f.cfg.BranchPrefix + "… and a worktree for it, and sends the task to the agent in a new chat."
					if pn := PlanNote(plan, f.cfg.MaxParallel); pn != "" {
						note += " " + pn
					}
					return a.wrapped(gtx, note, "--fg-muted", 12)
				},
				func(gtx C) D {
					msg := problem
					if f.err != "" {
						msg = f.err
					}
					if msg == "" {
						return D{}
					}
					return a.wrapped(gtx, msg, "--danger", 12)
				},
				func(gtx C) D {
					return layout.E.Layout(gtx, func(gtx C) D {
						return row(gtx, 6,
							func(gtx C) D {
								d, ok := a.btn(gtx, &f.cancel, "Cancel", controls.Plain, false)
								if ok {
									a.tasksPanel.form = nil
								}
								return d
							},
							func(gtx C) D {
								d, ok := a.btn(gtx, &f.start, startLabel, controls.Primary, !ready)
								if ok {
									f.submit()
								}
								return d
							})
					})
				})
		})
	})
}
