package projects

import (
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	fp "flint/internal/features/projects"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/workflows/cards"
)

// panel is the Projects side panel (ProjectsPanel.tsx).
type panel struct {
	a       *Area
	w       widgets
	newItem controls.IconButton
	refresh controls.IconButton
	more    controls.IconButton
	picker  controls.Select
	list    widget.List
}

func newPanel(a *Area) *panel {
	p := &panel{a: a, w: newWidgets()}
	p.list.Axis = layout.Vertical
	return p
}

// SetActive is the panel shown or hidden (shell.Activator): it follows the
// selected project while shown.
func (p *panel) SetActive(on bool) { p.a.setPanelShown(on) }

func (p *panel) moreMenu(info *fp.ProjectInfo, oldFormat bool) []shell.MenuItem {
	a := p.a
	none := info == nil
	hint := ""
	if oldFormat {
		hint = "old format"
	}
	items := []shell.MenuItem{
		{Label: "Open Project…", Run: a.OpenProject},
		{Label: "New Project…", Run: a.NewProject},
		{Label: "Plan with Agent…", Hint: hint, Disabled: none || oldFormat, Run: func() { a.OpenPlan(a.selected, "panel") }},
		{Label: "Show Board", Disabled: none, Run: func() { a.OpenBoard(*info) }},
		{Label: "Import Issues…", Hint: hint, Disabled: none || oldFormat, Run: func() { a.OpenImportIssues(a.selected, "panel") }},
		{Label: "Refresh from Issues", Hint: hint, Disabled: none || oldFormat, Run: func() { a.RefreshIssues(a.selected) }},
	}
	if _, ok := a.s.Commands.Get("workflows.run"); ok {
		items = append(items, shell.MenuItem{Label: "Run Workflow…", Run: func() { a.s.Commands.Run("workflows.run") }})
	}
	closeHint := ""
	if info != nil && info.Workspace {
		closeHint = "workspace folder"
	}
	return append(items, shell.MenuItem{Separator: true},
		shell.MenuItem{Label: "Close Project", Hint: closeHint, Disabled: !CanClose(info), Run: func() { a.CloseProject(*info) }})
}

func (p *panel) Layout(gtx C) D {
	a, u, w := p.a, p.a.u, p.w
	info := a.info(a.selected)
	ld := a.data[a.selected]
	proj := ld.project
	oldFormat := (proj != nil && proj.OldFormat) || (proj == nil && info != nil && info.OldFormat)

	if p.newItem.Clicked() && info != nil && !oldFormat {
		a.OpenNewItem(a.selected, "panel")
	}
	if p.refresh.Clicked() && info != nil {
		a.LoadProject(a.selected)
	}
	if p.more.Clicked() {
		a.s.OpenMenu(p.moreMenu(info, oldFormat))
	}
	if p.picker.Changed() && p.picker.Value != a.selected {
		a.Select(p.picker.Value)
	}
	p.picker.Value = a.selected

	var rows []layout.Widget
	if info != nil && info.Error != "" {
		rows = append(rows, func(gtx C) D { return u.Placeholder(gtx, info.Error, "--danger") })
	} else if ld.err != "" {
		rows = append(rows, func(gtx C) D { return u.Placeholder(gtx, ld.err, "--danger") })
	}
	if info != nil && oldFormat {
		rows = append(rows, a.oldFormatNote(w, info.Path))
	}
	trusted := info != nil && info.Trusted
	if proj != nil {
		trusted = proj.Trusted
	}
	if info != nil && !trusted {
		in := *info
		rows = append(rows, func(gtx C) D {
			return u.Notice(gtx, w.marker(u, "restricted", Marker{"Restricted Mode", "warn", ""}),
				"This project's folder is not trusted: agents can't read it with get_project, and Delegate shows you each item before it sends it.", "",
				w.act(u, "trustproject", "Trust Folder…", in.Path, false, func() { a.TrustProject(in, nil) }))
		})
	}
	if proj != nil {
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Left: 12, Right: 10, Top: 4, Bottom: 4}.Layout(gtx, a.contextRow(w, proj))
		})
		if len(proj.Repositories) > 0 {
			rows = append(rows, p.repositories(proj)...)
		}
		groups := GroupByStatus(proj.Items)
		for _, st := range PanelStatuses {
			items := groups[st]
			if len(items) == 0 {
				continue
			}
			open := !a.collapsed[st]
			rows = append(rows, func(gtx C) D {
				d, clicked := u.Section(gtx, w.click.Get("group:"+st), StatusLabel(st), "", strconv.Itoa(len(items)), open)
				if clicked {
					a.collapsed[st] = open
				}
				return d
			})
			if open {
				for _, it := range items {
					rows = append(rows, func(gtx C) D { return a.itemCard(gtx, w, proj, it, false) })
				}
			}
		}
	}
	if a.listed && len(a.infos) == 0 {
		rows = append(rows, func(gtx C) D {
			return cards.Column(gtx, 0,
				func(gtx C) D {
					return u.Placeholder(gtx, "No project yet. A project is a folder of work items (its backlog, as Markdown files) for one or more repositories. Delegate turns an item into agent tasks, one per repository, and the item's status follows them.", "")
				},
				func(gtx C) D {
					return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
						return cards.Row(gtx, 4, w.act(u, "empty:open", "Open Project…", "", false, a.OpenProject), w.act(u, "empty:new", "New Project…", "", false, a.NewProject))
					})
				})
		})
	}
	if proj != nil && !oldFormat && len(proj.Items) == 0 && len(proj.Problems) == 0 {
		rows = append(rows, func(gtx C) D {
			return cards.Column(gtx, 0,
				func(gtx C) D {
					return u.Placeholder(gtx, "The backlog is empty. New Item… writes one to items/; Plan with Agent… has an agent split a goal into items.", "")
				},
				func(gtx C) D {
					return layout.Inset{Left: 8}.Layout(gtx, w.act(u, "empty:item", "New Item…", "", false, func() { a.OpenNewItem(a.selected, "panel") }))
				})
		})
	}
	if proj != nil && len(proj.Problems) > 0 {
		rows = append(rows, func(gtx C) D { return u.Group(gtx, "Problems", strconv.Itoa(len(proj.Problems))) })
		for i, pr := range proj.Problems {
			rows = append(rows, func(gtx C) D {
				return u.TaskCard(gtx, cards.Card{Label: pr.File, Notes: []cards.Note{{Text: pr.Reason, Tone: "error"}},
					Actions: []layout.Widget{w.act(u, "ask:"+strconv.Itoa(i), "✦ Ask the agent", "Put the problem in an agent chat", false, func() { a.AskAboutProblem(proj, pr) })}})
			})
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return u.Header(gtx, "PROJECTS", func(gtx C) D {
				newHint := "New Item…"
				if oldFormat {
					newHint = OldFormatHint
				}
				return cards.Row(gtx, 0,
					func(gtx C) D {
						return u.Tip(gtx, w.tip.Get("hdr:new"), newHint, func(gtx C) D {
							return p.newItem.Layout(gtx, u.K, controls.IconButtonProps{Icon: "plus", Variant: controls.Ghost, Size: controls.SM, Disabled: info == nil || oldFormat})
						})
					},
					func(gtx C) D {
						return u.Tip(gtx, w.tip.Get("hdr:refresh"), "Refresh", func(gtx C) D {
							return p.refresh.Layout(gtx, u.K, controls.IconButtonProps{Icon: "refresh", Variant: controls.Ghost, Size: controls.SM, Disabled: info == nil})
						})
					},
					func(gtx C) D {
						return u.Tip(gtx, w.tip.Get("hdr:more"), "Open, create or close a project", func(gtx C) D {
							return p.more.Layout(gtx, u.K, controls.IconButtonProps{Icon: "more", Variant: controls.Ghost, Size: controls.SM})
						})
					})
			})
		}),
		layout.Rigid(func(gtx C) D {
			if len(a.infos) == 0 {
				return D{}
			}
			return layout.Inset{Left: 10, Right: 10, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return p.picker.Layout(gtx, u.K, controls.SelectProps{Options: projectOptions(a.infos), Size: controls.SM, Block: true})
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			return p.list.List.Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
		}))
}

func projectOptions(infos []fp.ProjectInfo) []controls.Option {
	out := make([]controls.Option, len(infos))
	for i, in := range infos {
		hint := in.Error
		if hint == "" {
			var parts []string
			if in.OldFormat {
				parts = append(parts, "old format")
			}
			if !in.Trusted {
				parts = append(parts, "Restricted Mode")
			}
			if in.Workspace {
				parts = append(parts, "workspace folder")
			} else {
				parts = append(parts, in.Path)
			}
			hint = strings.Join(parts, " · ")
		}
		out[i] = controls.Option{Value: in.Path, Label: in.Name, Hint: hint}
	}
	return out
}

// repositories is the Repositories group; open while one can't be used by
// Delegate or a clone runs, until the user toggles it.
func (p *panel) repositories(proj *fp.Project) []layout.Widget {
	a, u, w := p.a, p.a.u, p.w
	repos := proj.Repositories
	clone := a.clones[proj.Path]
	open := !AllReposResolve(repos) || clone != nil
	if c, ok := a.collapsed["repositories"]; ok {
		open = !c
	}
	waiting := 0
	for _, r := range repos {
		if RepoIssue(r) != nil {
			waiting++
		}
	}
	count := strconv.Itoa(len(repos))
	if waiting > 0 {
		count = strconv.Itoa(waiting) + "/" + count
	}
	rows := []layout.Widget{func(gtx C) D {
		d, clicked := u.Section(gtx, w.click.Get("group:repositories"), "Repositories", "", count, open)
		if clicked {
			a.collapsed["repositories"] = open
		}
		return d
	}}
	if !open {
		return rows
	}
	if clone != nil {
		c := *clone
		rows = append(rows, func(gtx C) D {
			var notes []cards.Note
			if c.Progress != "" {
				notes = []cards.Note{{Text: c.Progress, Mono: true}}
			}
			return u.TaskCard(gtx, cards.Card{Label: CloneTitle(c), Notes: notes,
				Actions: []layout.Widget{w.act(u, "clonecancel", "Cancel", "Stop git; what it made is removed", false, func() { a.CancelClone(proj.Path) })}})
		})
	}
	for _, r := range repos {
		rows = append(rows, func(gtx C) D { return p.repoRow(gtx, proj.Path, r, clone != nil) })
	}
	return rows
}

func (p *panel) repoRow(gtx C, folder string, r fp.RepositoryView, cloning bool) D {
	a, u, w := p.a, p.a.u, p.w
	k := "repo:" + r.Name + ":"
	var badges []layout.Widget
	for _, m := range RepoMarkers(r) {
		badges = append(badges, w.marker(u, k+m.Label, m))
	}
	notes := []cards.Note{{Text: r.URL}}
	if r.Folder != "" {
		notes = append(notes, cards.Note{Text: r.Folder})
	} else {
		notes = append(notes, cards.Note{Text: "no checkout on this computer", Tone: "error"})
	}
	acts := []layout.Widget{w.act(u, k+"locate", "Locate…", "Choose the folder of your checkout of this repository", false, func() { a.RepoAction(folder, r, "locate") })}
	if r.Folder == "" {
		hint := "Clone " + r.URL + " into a folder you choose (asks again before it runs)"
		if cloning {
			hint = "A clone of this project is running"
		}
		acts = append(acts, w.act(u, k+"clone", "Clone…", hint, cloning, func() { a.RepoAction(folder, r, "clone") }))
	}
	if is := RepoIssue(r); is != nil {
		switch is.Fix {
		case FixAttach:
			acts = append(acts, w.act(u, k+"attach", "Add to Workspace", "Add "+r.Folder+" to the workspace", false, func() { a.RepoAction(folder, r, "attach") }))
		case FixTrust:
			acts = append(acts, w.act(u, k+"trust", "Trust Folder…", "Trust "+r.Folder, false, func() { a.RepoAction(folder, r, "trust") }))
		}
	}
	return u.TaskCard(gtx, cards.Card{Label: r.Name, Badges: badges, Notes: notes, Actions: acts})
}
