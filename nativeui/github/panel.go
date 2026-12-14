package github

import (
	"gioui.org/io/key"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	gh "flint/internal/github"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// panel is the Pull Requests side panel (PullRequestsPanel.tsx): the
// repository, its filters and search, the current branch's CI and the list.
// It loads when shown and on Refresh; nothing polls.
type panel struct {
	a *Area

	openGH, refresh iconButton
	who, state      controls.Select
	search          controls.Input
	list            widget.List
	rows            map[int]*clickRow

	bannerHead   clickRow
	bannerChecks []ciCheckButtons
}

type ciCheckButtons struct{ log, rerun button }

func newPanel(a *Area) *panel {
	p := &panel{a: a, rows: map[int]*clickRow{}}
	p.list.Axis = layout.Vertical
	p.who.Value, p.state.Value = "all", "open"
	return p
}

// SetActive loads the list when the panel is shown (the web UI mounts the
// panel then).
func (p *panel) SetActive(on bool) {
	p.a.list.shown = on
	if on {
		p.a.LoadList(p.a.currentRoot(), false)
	}
}

func (p *panel) Layout(gtx C) D {
	a := p.a
	l := &a.list
	// The project followed changed (another project's tab became active).
	if root := a.currentRoot(); root != l.root && !l.loading {
		a.LoadList(root, false)
	}
	var repo *gh.Repo
	if l.status != nil && l.status.State == "ok" {
		repo = &l.status.Repo
	}
	shown := SearchPullRequests(l.items, l.query)

	kids := []layout.FlexChild{rigid(func(gtx C) D { return p.header(gtx, repo) })}
	if repo != nil {
		kids = append(kids, rigid(p.filters), rigid(func(gtx C) D { return p.searchRow(gtx, len(shown)) }), rigid(p.banner))
	}
	kids = append(kids, layout.Flexed(1, func(gtx C) D { return p.body(gtx, repo, shown) }))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}

// header is the PanelHeader: title, the repository under it, Open on GitHub
// and Refresh.
func (p *panel) header(gtx C, repo *gh.Repo) D {
	a := p.a
	head := func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Left: 12, Right: 6}.Layout(gtx, func(gtx C) D {
			h := gtx.Dp(32)
			gtx.Constraints.Min.Y = h
			kids := []layout.FlexChild{
				rigid(func(gtx C) D {
					return a.text(gtx, strings.ToUpper(panelTitle), txt{color: "--fg-muted", size: 11, bold: true})
				}),
				grow(),
			}
			if repo != nil {
				url := repo.URL
				kids = append(kids, rigid(func(gtx C) D {
					d, ok := p.openGH.layout(gtx, a, "external", "Open on GitHub", false)
					if ok {
						a.OpenInBrowser(url + "/pulls")
					}
					return d
				}))
			}
			kids = append(kids, rigid(func(gtx C) D {
				d, ok := p.refresh.layout(gtx, a, "refresh", "Refresh", a.list.loading)
				if ok {
					a.LoadList(a.list.root, true)
				}
				return d
			}))
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
		})
	}
	if repo == nil {
		return head(gtx)
	}
	return vcol(gtx, 0, head, func(gtx C) D {
		return layout.Inset{Left: 12, Right: 12, Bottom: 6}.Layout(gtx, func(gtx C) D {
			d := a.text(gtx, repo.NameWithOwner, txt{color: "--fg-muted", size: 12})
			return d
		})
	})
}

func (p *panel) filters(gtx C) D {
	a := p.a
	if p.who.Changed() {
		a.SetListFilter(p.who.Value, "")
	}
	if p.state.Changed() {
		a.SetListFilter("", p.state.Value)
	}
	p.who.Value, p.state.Value = a.list.who, a.list.state
	return layout.Inset{Left: 10, Right: 10, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return hrow(gtx, 6,
			rigid(func(gtx C) D {
				return p.who.Layout(gtx, a.kit, controls.SelectProps{Options: whoOptions, Size: controls.SM, Search: controls.SearchOff})
			}),
			rigid(func(gtx C) D {
				return p.state.Layout(gtx, a.kit, controls.SelectProps{Options: stateOptions, Size: controls.SM, Search: controls.SearchOff})
			}),
			rigid(func(gtx C) D {
				if !a.list.loading {
					return D{}
				}
				return a.text(gtx, "Loading…", txt{color: "--fg-muted", size: 11})
			}))
	})
}

func (p *panel) searchRow(gtx C, shown int) D {
	a := p.a
	if p.search.Changed() {
		a.list.query = p.search.Text()
	}
	if p.search.Cancelled() && a.list.query != "" {
		p.search.SetText("")
		a.list.query = ""
	}
	return layout.Inset{Left: 10, Right: 10, Bottom: 6}.Layout(gtx, func(gtx C) D {
		kids := []layout.FlexChild{layout.Flexed(1, func(gtx C) D {
			return p.search.Layout(gtx, a.kit, controls.InputProps{Size: controls.SM, Icon: "search", Placeholder: "Search by title or #number"})
		})}
		if strings.TrimSpace(a.list.query) != "" {
			kids = append(kids, rigid(func(gtx C) D {
				return a.text(gtx, strconv.Itoa(shown)+" of "+strconv.Itoa(len(a.list.items)), txt{color: "--fg-muted", size: 11})
			}))
		}
		return hrow(gtx, 6, kids...)
	})
}

// bannerState is the banner's suffix (CIStatus.tsx BANNER_STATE).
func bannerState(r Rollup) string {
	switch r {
	case RollupFailure:
		return " · CI failing"
	case RollupPending:
		return " · CI running"
	case RollupSuccess:
		return " · CI passed"
	}
	return ""
}

// banner is CIBanner: the current branch's pull request and its CI on top
// of the list, with Log and Rerun for up to four failed checks. Its review
// feedback row and Fix with agent are the agents area's.
func (p *panel) banner(gtx C) D {
	a := p.a
	e := a.ci
	if e == nil || e.data == nil || e.data.PR == nil || e.state == RollupNone {
		return D{}
	}
	pr := *e.data.PR
	var failed []gh.Check
	for _, c := range e.data.Checks {
		if c.State == "failure" {
			failed = append(failed, c)
		}
	}
	failed = failed[:min(len(failed), 4)]
	for len(p.bannerChecks) < len(failed) {
		p.bannerChecks = append(p.bannerChecks, ciCheckButtons{})
	}
	border, bg := a.s.Color("--border"), a.s.Color("--bg-sidebar")
	bg.A = 0
	if e.state == RollupFailure {
		border = withAlpha(a.s.Color("--danger"), 0.6)
		bg = withAlpha(a.s.Color("--danger"), 0.08)
	}
	return layout.Inset{Left: 8, Right: 8, Bottom: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return boxed(gtx, border, bg, 4, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			parts := []layout.Widget{func(gtx C) D {
				d, clicked, _ := p.bannerHead.layout(gtx, a, false, func(gtx C) D {
					return hrow(gtx, 6,
						rigid(func(gtx C) D {
							return a.mark(gtx, e.state.Glyph(), e.state.ColorVar(), 13)
						}),
						rigid(func(gtx C) D {
							return a.text(gtx, "Your branch: #"+strconv.Itoa(pr.Number)+bannerState(e.state), txt{size: 12})
						}))
				})
				if p.bannerHead.click.Hovered() {
					a.s.Tooltip(pr.Title + "\n" + ChecksSummary(e.data.Counts))
				}
				if clicked {
					a.OpenPullRequest(e.root, pr.Number, pr.Title)
				}
				return d
			}}
			for i, c := range failed {
				btn := &p.bannerChecks[i]
				parts = append(parts, func(gtx C) D {
					return hrow(gtx, 6,
						layout.Flexed(1, func(gtx C) D { return a.text(gtx, CheckName(c), txt{color: "--fg-muted", size: 12}) }),
						rigid(func(gtx C) D { return p.a.failedCheckActions(gtx, e.root, c, &btn.log, &btn.rerun) }))
				})
			}
			return vcol(gtx, 2, parts...)
		})
	})
}

// failedCheckActions are Log and Rerun of a failed GitHub Actions check
// (CIStatus.tsx FailedCheckActions, without the agent's ✦ Fix).
func (a *Area) failedCheckActions(gtx C, root string, c gh.Check, log, rerun *button) D {
	if c.State != "failure" || c.RunID == 0 {
		return D{}
	}
	label := CheckName(c)
	return hrow(gtx, 4,
		rigid(func(gtx C) D {
			d, ok := log.layout(gtx, a, "Log", controls.Ghost, false)
			if log.Hovered() {
				a.s.Tooltip("Read the failed steps' log in a tab")
			}
			if ok {
				a.OpenCILog(root, c.RunID, c.JobID, label)
			}
			return d
		}),
		rigid(func(gtx C) D {
			d, ok := rerun.layout(gtx, a, "Rerun", controls.Ghost, false)
			if rerun.Hovered() {
				a.s.Tooltip("Re-run the failed jobs of this run on GitHub (asks first)")
			}
			if ok {
				name := c.Workflow
				if name == "" {
					name = label
				}
				a.RerunFailed(root, c.RunID, name)
			}
			return d
		}))
}

func (p *panel) body(gtx C, repo *gh.Repo, shown []gh.PullRequest) D {
	a := p.a
	l := &a.list
	var blocks []layout.Widget
	if l.root == "" {
		blocks = append(blocks, func(gtx C) D { return a.placeholder(gtx, "Open a folder to see its pull requests.", "") })
	}
	if st := l.status; st != nil && st.State != "ok" {
		retry := func() { a.LoadList(l.root, true) }
		if st.State == "unauthenticated" {
			blocks = append(blocks, func(gtx C) D { return a.layoutSignIn(gtx, signInIntro, retry) })
		} else {
			msg, col := st.Message, ""
			if st.State == "error" {
				col = "--danger"
			}
			blocks = append(blocks, func(gtx C) D {
				return vcol(gtx, 0,
					func(gtx C) D { return a.placeholder(gtx, msg, col) },
					func(gtx C) D {
						return layout.Inset{Left: 12}.Layout(gtx, func(gtx C) D {
							d, ok := a.signIn.retry.layout(gtx, a, "Retry", controls.Ghost, false)
							if ok {
								retry()
							}
							return d
						})
					})
			})
		}
	}
	if l.err != "" {
		blocks = append(blocks, func(gtx C) D { return a.placeholder(gtx, l.err, "--danger") })
	}
	if repo != nil && l.err == "" && !l.loading && len(l.items) == 0 {
		blocks = append(blocks, func(gtx C) D { return a.placeholder(gtx, "No pull requests.", "") })
	}
	if repo != nil && l.err == "" && len(l.items) > 0 && len(shown) == 0 {
		q := strings.TrimSpace(l.query)
		blocks = append(blocks, func(gtx C) D {
			return a.placeholder(gtx, "No pull request in this list matches “"+q+"”. The search covers the pull requests loaded here: change the filters above to look in others.", "")
		})
	}
	if repo != nil && l.root != "" {
		for _, pr := range shown {
			blocks = append(blocks, func(gtx C) D { return p.row(gtx, l.root, pr) })
		}
	}
	return material.List(a.s.Mat, &p.list).Layout(gtx, len(blocks), func(gtx C, i int) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return blocks[i](gtx)
	})
}

// row is a pull request of the list: CI, title, badge, and #number, author,
// branch and age under it (PullRequestRow).
func (p *panel) row(gtx C, root string, pr gh.PullRequest) D {
	a := p.a
	r := p.rows[pr.Number]
	if r == nil {
		r = &clickRow{}
		p.rows[pr.Number] = r
	}
	ci := RollupOf(pr.Checks)
	badge, hasBadge := StateBadge(pr.State, pr.Draft, pr.ReviewDecision)
	active := a.s.ActiveTab() == PRTabID(root, pr.Number)
	d, clicked, menu := r.layout(gtx, a, active, func(gtx C) D {
		return layout.Inset{Left: 10, Right: 10, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			return vcol(gtx, 2,
				func(gtx C) D {
					kids := []layout.FlexChild{}
					if ci != RollupNone {
						kids = append(kids, rigid(func(gtx C) D { return a.mark(gtx, ci.Glyph(), ci.ColorVar(), 13) }))
					}
					kids = append(kids, layout.Flexed(1, func(gtx C) D { return a.text(gtx, pr.Title, txt{}) }))
					if hasBadge {
						kids = append(kids, rigid(func(gtx C) D { return a.badge(gtx, badge) }))
					}
					return hrow(gtx, 6, kids...)
				},
				func(gtx C) D {
					return hrow(gtx, 6,
						rigid(func(gtx C) D { return a.muted(gtx, "#"+strconv.Itoa(pr.Number)) }),
						rigid(func(gtx C) D { return a.muted(gtx, pr.Author) }),
						layout.Flexed(1, func(gtx C) D {
							return hrow(gtx, 6,
								layout.Flexed(1, func(gtx C) D { return a.text(gtx, pr.HeadRef, txt{color: "--fg-muted", size: 12, mono: true}) }),
								rigid(func(gtx C) D { return a.muted(gtx, TimeAgo(pr.UpdatedAt, a.Now())) }))
						}))
				})
		})
	})
	if r.click.Hovered() {
		tip := pr.Title + "\n" + pr.HeadRef + " → " + pr.BaseRef
		if ci != RollupNone {
			tip += "\n" + ChecksSummary(pr.Checks)
		}
		a.s.Tooltip(tip)
	}
	if clicked {
		a.OpenPullRequest(root, pr.Number, pr.Title)
	}
	if menu {
		a.s.OpenMenu(a.rowMenu(root, pr))
	}
	return d
}

// altSends is the agent items' hint, "⌥-click sends" ("Alt-click sends"
// off macOS: lib/platform.ts modifierName).
func (a *Area) altSends() string {
	if a.s.Mac {
		return "⌥-click sends"
	}
	return "Alt-click sends"
}

// rowMenu is the row's right-click menu (lib/prMenu.ts).
func (a *Area) rowMenu(root string, pr gh.PullRequest) []shell.MenuItem {
	var items []shell.MenuItem
	for _, e := range PullRequestMenu(pr.Number, pr.State) {
		it := shell.MenuItem{Label: e.Label}
		switch e.Action {
		case MenuSeparator:
			it = shell.MenuItem{Separator: true}
		case MenuOpen:
			it.Run = func() { a.OpenPullRequest(root, pr.Number, pr.Title) }
		case MenuCheckout:
			it.Run = func() { a.Checkout(root, pr.Number, pr.HeadRef) }
		case MenuOpenOnGitHub:
			it.Run = func() { a.OpenInBrowser(pr.URL) }
		case MenuCopyLink:
			it.Run = func() { a.copy(pr.URL) }
		case MenuCopyNumber:
			it.Run = func() { a.copy("#" + strconv.Itoa(pr.Number)) }
		case MenuReview:
			// ⌥ sends it right away (lib/prMenu.ts).
			it.Hint = a.altSends()
			it.RunMods = func(m key.Modifiers) {
				a.RequestCodeReview(ReviewTarget{Root: root, Number: pr.Number}, m.Contain(key.ModAlt))
			}
		case MenuAddress:
			it.Hint = a.altSends()
			it.RunMods = func(m key.Modifiers) {
				a.AddressReviewComments(ReviewTarget{Root: root, Number: pr.Number}, "", m.Contain(key.ModAlt))
			}
		}
		items = append(items, it)
	}
	return items
}

// copy puts text on the clipboard and says so (PullRequestsPanel.tsx copyText).
func (a *Area) copy(text string) {
	a.s.CopyText(text)
	a.s.Toast("Copied "+text, shell.ToastInfo)
}
