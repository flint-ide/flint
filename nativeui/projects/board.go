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

// board is the Board tab (BoardView.tsx): one column per status. Cards
// move with their Status menu (no drag and drop here).
type board struct {
	a      *Area
	folder string
	w      widgets
	title  string

	newItem, plan, issues controls.Button
	refresh               controls.IconButton
	openProject           controls.Button
	lists                 map[string]*widget.List
}

func newBoard(a *Area, folder string) *board {
	b := &board{a: a, folder: folder, w: newWidgets(), lists: map[string]*widget.List{}}
	for _, st := range BoardStatuses {
		b.lists[st] = &widget.List{List: layout.List{Axis: layout.Vertical}}
	}
	return b
}

// Dispose is the tab closed: the board stops following its project.
func (b *board) Dispose() {
	if b.a.boards[b.folder] == b {
		delete(b.a.boards, b.folder)
	}
}

func (b *board) Layout(gtx C) D {
	a, u, w := b.a, b.a.u, b.w
	if info := a.info(b.folder); info != nil {
		if t := BoardTitle(info.Name); t != b.title {
			b.title = t
			a.s.SetTabTitle(BoardTabID(b.folder), t)
		}
	}
	pad := layout.UniformInset(12)
	if problem := BoardProblem(b.folder, a.infos, a.listed); problem != "" {
		if b.openProject.Clicked() {
			a.OpenProject()
		}
		return pad.Layout(gtx, func(gtx C) D {
			return cards.Column(gtx, 8,
				func(gtx C) D { return u.Wrapped(gtx, problem, "--danger", 13) },
				func(gtx C) D {
					return b.openProject.Layout(gtx, u.K, controls.ButtonProps{Label: "Open Project…", Variant: controls.Ghost, Size: controls.SM})
				})
		})
	}
	ld := a.data[b.folder]
	p := ld.project
	if p == nil {
		msg := ld.err
		if msg == "" {
			msg = "Loading the project…"
		}
		return pad.Layout(gtx, func(gtx C) D { return u.Wrapped(gtx, msg, "--fg-muted", 13) })
	}
	if b.newItem.Clicked() && !p.OldFormat {
		a.OpenNewItem(b.folder, "board")
	}
	if b.plan.Clicked() && !p.OldFormat {
		a.OpenPlan(b.folder, "board")
	}
	if b.issues.Clicked() {
		a.s.OpenMenu([]shell.MenuItem{
			{Label: "Import Issues…", Disabled: p.OldFormat, Run: func() { a.OpenImportIssues(b.folder, "board") }},
			{Label: "Refresh from Issues", Disabled: p.OldFormat, Run: func() { a.RefreshIssues(b.folder) }},
		})
	}
	if b.refresh.Clicked() {
		a.LoadProject(b.folder)
	}
	newHint, planHint := "New Item…", "Have an agent split a goal into items (the prompt goes into a chat draft)"
	if p.OldFormat {
		newHint, planHint = OldFormatHint, OldFormatHint
	}
	toolbar := func(gtx C) D {
		left := []layout.Widget{func(gtx C) D { return u.Bold(gtx, p.Name, 13) }}
		if !p.Trusted {
			left = append(left, w.marker(u, "board:restricted", Marker{"Restricted Mode", "warn",
				"The project's folder is not trusted: agents can't read it with get_project, and Delegate shows you each item before it sends it"}))
		}
		left = append(left, func(gtx C) D {
			return u.Tip(gtx, w.tip.Get("board:path"), p.Path, func(gtx C) D { return u.Text(gtx, p.Path, "--fg-muted", 12) })
		}, a.contextRow(w, p))
		btn := func(key string, c *controls.Button, label, hint string, disabled bool) layout.Widget {
			return func(gtx C) D {
				return u.Tip(gtx, w.tip.Get(key), hint, func(gtx C) D {
					return c.Layout(gtx, u.K, controls.ButtonProps{Label: label, Variant: controls.Ghost, Size: controls.SM, Disabled: disabled})
				})
			}
		}
		right := []layout.Widget{
			btn("board:new", &b.newItem, "+ New Item…", newHint, p.OldFormat),
			btn("board:plan", &b.plan, "✦ Plan with Agent…", planHint, p.OldFormat),
			btn("board:issues", &b.issues, "Issues ⌄", "Import issues from GitHub, or update the linked items from them", false),
			func(gtx C) D {
				return u.Tip(gtx, w.tip.Get("board:refresh"), "Refresh", func(gtx C) D {
					return b.refresh.Layout(gtx, u.K, controls.IconButtonProps{Icon: "refresh", Variant: controls.Ghost, Size: controls.SM})
				})
			},
		}
		return layout.Inset{Left: 12, Right: 8, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
			return cards.Spread(gtx, func(gtx C) D { return cards.Wrap(gtx, 10, left...) }, func(gtx C) D { return cards.Row(gtx, 2, right...) })
		})
	}
	rows := []layout.FlexChild{layout.Rigid(toolbar)}
	if p.OldFormat {
		rows = append(rows, layout.Rigid(a.oldFormatNote(w, b.folder)))
	}
	if ld.err != "" {
		rows = append(rows, layout.Rigid(func(gtx C) D { return u.Placeholder(gtx, ld.err, "--danger") }))
	}
	rows = append(rows, layout.Flexed(1, func(gtx C) D { return b.columns(gtx, p) }))
	if n := len(p.Problems); n > 0 {
		var all []string
		for _, pr := range p.Problems {
			all = append(all, pr.File+": "+pr.Reason)
		}
		text := strconv.Itoa(n) + " files have problems: see the Projects panel."
		if n == 1 {
			text = "1 file has problems: see the Projects panel."
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 12, Bottom: 6, Top: 4}.Layout(gtx, func(gtx C) D {
				return u.Tip(gtx, w.tip.Get("board:problems"), strings.Join(all, "\n"), func(gtx C) D { return u.Text(gtx, text, "--fg-muted", 12) })
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func (b *board) columns(gtx C, p *fp.Project) D {
	a, u, w := b.a, b.a.u, b.w
	groups := GroupByStatus(p.Items)
	var cols []layout.FlexChild
	for _, st := range BoardStatuses {
		items := groups[st]
		list := b.lists[st]
		cols = append(cols, layout.Flexed(1, func(gtx C) D {
			return layout.UniformInset(4).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
							return cards.Row(gtx, 6,
								func(gtx C) D { return u.Bold(gtx, StatusLabel(st), 12) },
								func(gtx C) D { return u.Count(gtx, strconv.Itoa(len(items))) })
						})
					}),
					layout.Flexed(1, func(gtx C) D {
						if len(items) == 0 {
							return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D {
								return u.Wrapped(gtx, "No items: move one here with its Status menu", "--fg-faint", 12)
							})
						}
						return list.Layout(gtx, len(items), func(gtx C, i int) D {
							return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D { return a.itemCard(gtx, w, p, items[i], true) })
						})
					}))
			})
		}))
	}
	return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx C) D { return layout.Flex{}.Layout(gtx, cols...) })
}
