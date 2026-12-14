package github

import (
	"image"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	gh "flint/internal/github"
	"flint/nativeui/widgets/controls"
)

// prTab is a pull request in a tab (PullRequestView.tsx): header with
// branches and CI, checks, description, files, commits, reviews and the
// review bar. It loads when it is first shown and on Refresh.
type prTab struct {
	a      *Area
	root   string
	number int

	list             widget.List
	refresh          iconButton
	checkout, openGH button
	checksOpen       bool
	checksHead       clickRow
	checkBtns        []checkButtons
	files            map[string]*clickRow
	commitsOpen      bool
	commitsHead      clickRow
	desc             *mdBody
	reviews          bodies
	bar              reviewBar
	active           bool
}

type checkButtons struct{ log, rerun, details button }

func newPRTab(a *Area, root string, number int) *prTab {
	t := &prTab{a: a, root: root, number: number, files: map[string]*clickRow{}, reviews: bodies{}}
	t.list.Axis = layout.Vertical
	t.desc = a.newBody()
	return t
}

func (t *prTab) rootDir() string   { return t.root }
func (t *prTab) pr() (string, int) { return t.root, t.number }
func (t *prTab) Dispose()          { t.a.dropDetails(t.root, t.number, PRTabID(t.root, t.number)) }
func (t *prTab) SetActive(on bool) {
	t.active = on
	if d, _, loading := t.a.Details(t.root, t.number); on && d == nil && !loading {
		t.a.LoadDetails(t.root, t.number, false, nil)
	}
}

func (t *prTab) Layout(gtx C) D {
	a := t.a
	fill(gtx, a.s.Color("--bg-editor"), image.Rectangle{Max: gtx.Constraints.Max})
	d, errMsg, loading := a.Details(t.root, t.number)
	if d == nil {
		if errMsg != "" {
			return a.githubError(gtx, errMsg)
		}
		return a.placeholder(gtx, "Loading #"+strconv.Itoa(t.number)+"…", "--fg")
	}
	blocks := []layout.Widget{
		func(gtx C) D { return t.header(gtx, d, errMsg, loading) },
	}
	if len(d.Checks) > 0 {
		blocks = append(blocks, func(gtx C) D { return t.checks(gtx, d) })
	}
	blocks = append(blocks, func(gtx C) D {
		if strings.TrimSpace(d.Body) == "" {
			return a.muted(gtx, "No description.")
		}
		return t.desc.layout(gtx, a, d.Body)
	})
	blocks = append(blocks, t.fileBlocks(d)...)
	blocks = append(blocks, t.commitBlocks(d)...)
	blocks = append(blocks, t.reviewBlocks(d)...)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return material.List(a.s.Mat, &t.list).Layout(gtx, len(blocks), func(gtx C, i int) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				top := 6
				if i == 0 {
					top = 16
				}
				return layout.Inset{Left: 20, Right: 20, Top: unitDp(top), Bottom: 6}.Layout(gtx, blocks[i])
			})
		}),
		rigid(func(gtx C) D { return a.layoutReviewBar(gtx, &t.bar, t.root, d) }),
	)
}

func (t *prTab) header(gtx C, d *gh.Details, errMsg string, loading bool) D {
	a := t.a
	busy := a.Busy(t.root, t.number)
	badge, hasBadge := StateBadge(d.State, d.Draft, d.ReviewDecision)
	parts := []layout.Widget{
		func(gtx C) D {
			kids := []layout.FlexChild{
				layout.Flexed(1, func(gtx C) D {
					return hrow(gtx, 6,
						layout.Flexed(1, func(gtx C) D {
							return a.text(gtx, d.Title+"  #"+strconv.Itoa(d.Number), txt{size: 18, bold: true, wrap: true})
						}))
				}),
				rigid(func(gtx C) D {
					dd, ok := t.refresh.layout(gtx, a, "refresh", "Refresh", loading)
					if ok {
						a.LoadDetails(t.root, t.number, true, nil)
					}
					return dd
				}),
			}
			if d.State == "OPEN" {
				kids = append(kids, rigid(func(gtx C) D {
					label := "Check out"
					if busy == "checkout" {
						label = "Checking out…"
					}
					dd, ok := t.checkout.layout(gtx, a, label, controls.Plain, busy != "")
					if t.checkout.Hovered() {
						a.s.Tooltip("git fetch pull/N/head and switch to its branch (refused while files have local changes)")
					}
					if ok {
						a.Checkout(t.root, d.Number, d.HeadRef)
					}
					return dd
				}))
			}
			kids = append(kids, rigid(func(gtx C) D {
				dd, ok := t.openGH.layoutEnd(gtx, a, "Open on GitHub", "external", controls.Plain)
				if ok {
					a.OpenInBrowser(d.URL)
				}
				return dd
			}))
			return hrow(gtx, 6, kids...)
		},
		func(gtx C) D {
			kids := []layout.FlexChild{}
			if hasBadge {
				kids = append(kids, rigid(func(gtx C) D { return a.badge(gtx, badge) }))
			}
			commits := Plural(len(d.Commits), "commit")
			kids = append(kids,
				layout.Flexed(1, func(gtx C) D {
					return a.text(gtx, d.Author+" wants to merge "+commits+" into "+d.BaseRef+" from "+HeadLabel(*d), txt{color: "--fg-muted", size: 12, wrap: true})
				}),
				rigid(func(gtx C) D { return a.diffStat(gtx, d.Additions, d.Deletions) }),
				rigid(func(gtx C) D { return a.muted(gtx, "updated "+TimeAgo(d.UpdatedAt, a.Now())) }),
			)
			if loading {
				kids = append(kids, rigid(func(gtx C) D { return a.muted(gtx, "· refreshing…") }))
			}
			return hrow(gtx, 8, kids...)
		},
	}
	if len(d.Labels) > 0 {
		parts = append(parts, func(gtx C) D {
			kids := make([]layout.FlexChild, 0, len(d.Labels))
			for _, l := range d.Labels {
				kids = append(kids, rigid(func(gtx C) D { return a.badge(gtx, Badge{l, ToneMuted}) }))
			}
			return hrow(gtx, 4, kids...)
		})
	}
	if errMsg != "" {
		parts = append(parts, func(gtx C) D { return a.githubError(gtx, errMsg) })
	}
	return vcol(gtx, 6, parts...)
}

func (t *prTab) checks(gtx C, d *gh.Details) D {
	a := t.a
	counts := CountChecks(d.Checks)
	state := RollupOf(counts)
	for len(t.checkBtns) < len(d.Checks) {
		t.checkBtns = append(t.checkBtns, checkButtons{})
	}
	parts := []layout.Widget{func(gtx C) D {
		dd, clicked, _ := t.checksHead.layout(gtx, a, false, func(gtx C) D {
			return a.sectionTitle(gtx, &t.checksOpen, "",
				rigid(func(gtx C) D { return a.mark(gtx, state.Glyph(), state.ColorVar(), 14) }),
				rigid(func(gtx C) D { return a.text(gtx, "Checks", txt{bold: true}) }),
				rigid(func(gtx C) D { return a.muted(gtx, ChecksSummary(counts)) }))
		})
		if clicked {
			t.checksOpen = !t.checksOpen
		}
		return dd
	}}
	if t.checksOpen {
		for i, c := range d.Checks {
			btn := &t.checkBtns[i]
			parts = append(parts, func(gtx C) D { return t.checkRow(gtx, c, btn) })
		}
	}
	return vcol(gtx, 2, parts...)
}

func (t *prTab) checkRow(gtx C, c gh.Check, btn *checkButtons) D {
	a := t.a
	r := Rollup(c.State)
	return layout.Inset{Left: 16}.Layout(gtx, func(gtx C) D {
		kids := []layout.FlexChild{
			rigid(func(gtx C) D { return a.mark(gtx, CheckGlyph(c.State), r.ColorVar(), 13) }),
			layout.Flexed(1, func(gtx C) D {
				if c.Workflow == "" {
					return a.text(gtx, c.Name, txt{size: 12})
				}
				return hrow(gtx, 0,
					rigid(func(gtx C) D { return a.muted(gtx, c.Workflow+" / ") }),
					layout.Flexed(1, func(gtx C) D { return a.text(gtx, c.Name, txt{size: 12}) }))
			}),
			rigid(func(gtx C) D { return a.muted(gtx, CheckStatusText(c)) }),
			rigid(func(gtx C) D { return a.failedCheckActions(gtx, t.root, c, &btn.log, &btn.rerun) }),
		}
		if c.URL != "" {
			kids = append(kids, rigid(func(gtx C) D {
				dd, ok := btn.details.layoutEnd(gtx, a, "Details", "external", controls.Ghost)
				if ok {
					a.OpenInBrowser(c.URL)
				}
				return dd
			}))
		}
		return hrow(gtx, 6, kids...)
	})
}

func (t *prTab) fileBlocks(d *gh.Details) []layout.Widget {
	a := t.a
	counts := ThreadCounts(d.Threads)
	out := []layout.Widget{func(gtx C) D {
		return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
			return a.sectionTitle(gtx, nil, "Files changed", rigid(func(gtx C) D { return a.countBadge(gtx, len(d.Files)) }))
		})
	}}
	for _, f := range d.Files {
		out = append(out, func(gtx C) D { return t.fileRow(gtx, f, counts[f.Path]) })
	}
	return out
}

func (t *prTab) fileRow(gtx C, f gh.File, tc ThreadCount) D {
	a := t.a
	r := t.files[f.Path]
	if r == nil {
		r = &clickRow{}
		t.files[f.Path] = r
	}
	slash := strings.LastIndex(f.Path, "/")
	name, dir := f.Path[slash+1:], ""
	if slash > 0 {
		dir = f.Path[:slash]
	}
	d, clicked, _ := r.layout(gtx, a, false, func(gtx C) D {
		return layout.Inset{Top: 3, Bottom: 3, Left: 4, Right: 4}.Layout(gtx, func(gtx C) D {
			kids := []layout.FlexChild{
				rigid(func(gtx C) D {
					return a.text(gtx, StatusLetter(f.Status), txt{color: StatusColorVar(f.Status), bold: true, size: 12, mono: true})
				}),
				rigid(func(gtx C) D { return a.text(gtx, name, txt{}) }),
				layout.Flexed(1, func(gtx C) D { return a.muted(gtx, dir) }),
			}
			switch {
			case tc.Open > 0:
				kids = append(kids, rigid(func(gtx C) D { return a.badge(gtx, Badge{itoa(tc.Open) + " open", TonePending}) }))
			case tc.Resolved > 0:
				kids = append(kids, rigid(func(gtx C) D { return a.badge(gtx, Badge{itoa(tc.Resolved) + " resolved", ToneMuted}) }))
			}
			kids = append(kids, rigid(func(gtx C) D { return a.diffStat(gtx, f.Additions, f.Deletions) }))
			return hrow(gtx, 6, kids...)
		})
	})
	if r.click.Hovered() {
		tip := f.Path
		if f.PreviousPath != "" {
			tip = f.PreviousPath + " → " + f.Path
		}
		a.s.Tooltip(tip)
	}
	if clicked {
		a.OpenFile(t.root, t.number, f.Path)
	}
	return d
}

func (t *prTab) commitBlocks(d *gh.Details) []layout.Widget {
	a := t.a
	out := []layout.Widget{func(gtx C) D {
		return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
			dd, clicked, _ := t.commitsHead.layout(gtx, a, false, func(gtx C) D {
				return a.sectionTitle(gtx, &t.commitsOpen, "Commits", rigid(func(gtx C) D { return a.countBadge(gtx, len(d.Commits)) }))
			})
			if clicked {
				t.commitsOpen = !t.commitsOpen
			}
			return dd
		})
	}}
	if !t.commitsOpen {
		return out
	}
	for _, c := range d.Commits {
		out = append(out, func(gtx C) D {
			return layout.Inset{Left: 16}.Layout(gtx, func(gtx C) D {
				return hrow(gtx, 8,
					rigid(func(gtx C) D { return a.text(gtx, ShortOID(c.OID), txt{color: "--fg-muted", size: 12, mono: true}) }),
					layout.Flexed(1, func(gtx C) D { return a.text(gtx, c.Headline, txt{size: 12}) }),
					rigid(func(gtx C) D { return a.muted(gtx, c.Author) }),
					rigid(func(gtx C) D { return a.muted(gtx, TimeAgo(c.Date, a.Now())) }))
			})
		})
	}
	return out
}

func (t *prTab) reviewBlocks(d *gh.Details) []layout.Widget {
	a := t.a
	if len(d.Reviews) == 0 {
		return nil
	}
	out := []layout.Widget{func(gtx C) D {
		return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
			return a.sectionTitle(gtx, nil, "Reviews", rigid(func(gtx C) D { return a.countBadge(gtx, len(d.Reviews)) }))
		})
	}}
	for i, r := range d.Reviews {
		col := "--fg-muted"
		switch r.State {
		case "APPROVED":
			col = "--ok"
		case "CHANGES_REQUESTED":
			col = "--danger"
		}
		body := t.reviews.get(a, strconv.Itoa(i))
		out = append(out, func(gtx C) D {
			parts := []layout.Widget{func(gtx C) D {
				return hrow(gtx, 6,
					rigid(func(gtx C) D { return a.text(gtx, r.Author, txt{bold: true, size: 12}) }),
					rigid(func(gtx C) D { return a.text(gtx, ReviewStateLabel(r.State), txt{color: col, size: 12}) }),
					rigid(func(gtx C) D { return a.muted(gtx, TimeAgo(r.SubmittedAt, a.Now())) }))
			}}
			if strings.TrimSpace(r.Body) != "" {
				parts = append(parts, func(gtx C) D { return body.layout(gtx, a, r.Body) })
			}
			return vcol(gtx, 2, parts...)
		})
	}
	return out
}
