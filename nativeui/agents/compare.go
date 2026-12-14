package agents

import (
	"fmt"
	"image"
	"slices"
	"strconv"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/internal/agenttask"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Comparing the tasks of a group (components/tasks/CompareView.tsx,
// store/agentTasks.ts openCompare … setComparePair): the files any of them
// changed with each task's +/−, and the selected file's diff in every task
// side by side (against where the task left its base), or directly
// between two tasks. Go computes all of it (TaskAPI.Compare, CompareFile,
// DiffBetween).

// ComparedTask mirrors main.ComparedTask: a task of a comparison with the
// totals of its changes.
type ComparedTask struct {
	Task TaskView
	// MergeBase is where the task's branch left its base.
	MergeBase             string
	Count, Added, Deleted int
	// Error says why the task's changes could not be read.
	Error string
}

// TaskComparison mirrors main.TaskComparison.
type TaskComparison struct {
	Group string
	Tasks []ComparedTask
	// Files are sorted by path; each row's changes are in the order of
	// Tasks (nil: the task left the file alone).
	Files     []agenttask.FileRow
	Truncated bool
}

// TaskFileDiff mirrors main.TaskFileDiff: one file's diff for one task, or
// between two tasks.
type TaskFileDiff struct {
	TaskID, OrigPath string
	Changed          bool
	// Note says why no lines are shown.
	Note           string
	Lines          []agenttask.DiffLine
	Added, Deleted int
	Truncated      bool
}

// FileComparison mirrors main.FileComparison: one file's diff in every
// task, in the order of TaskComparison.Tasks.
type FileComparison struct {
	Path  string
	Tasks []TaskFileDiff
}

// CompareBackend is implemented by a Backend that can compare the tasks
// of a group (TaskAPI.Compare, CompareFile, DiffBetween); without it the
// Compare button is not shown.
type CompareBackend interface {
	Compare(group string) (TaskComparison, error)
	CompareFile(group, path string) (FileComparison, error)
	DiffBetween(idA, idB, path string) (TaskFileDiff, error)
}

// compareState is the comparison open (CompareState).
type compareState struct {
	group   string
	data    *TaskComparison
	path    string
	file    *FileComparison
	pair    []string // two task ids, or nil
	between *TaskFileDiff
	err     string
	close   func()

	btns  buttons
	clks  clicks
	tips  tips
	lists map[string]*widget.List
	sel   [2]controls.Select
	files widget.List
}

func (c *compareState) list(k string) *widget.List {
	if l := c.lists[k]; l != nil {
		return l
	}
	l := &widget.List{List: layout.List{Axis: layout.Vertical}}
	c.lists[k] = l
	return l
}

// ChangeCell is a file's change in one task: "+a −d", "bin", or "—" for
// none (changeCell).
func ChangeCell(c *agenttask.FileChange) string {
	if c == nil {
		return "—"
	}
	if c.Binary {
		return "bin"
	}
	return fmt.Sprintf("+%d −%d", c.Added, c.Deleted)
}

func (a *Area) compareBackend() (CompareBackend, bool) {
	cb, ok := a.b.(CompareBackend)
	return cb, ok
}

// Comparing is the group whose comparison is open ("" for none).
func (a *Area) Comparing() string {
	if a.compare == nil {
		return ""
	}
	return a.compare.group
}

// OpenCompare opens the comparison of a group of tasks (openCompare).
func (a *Area) OpenCompare(group string) {
	if _, ok := a.compareBackend(); !ok {
		return
	}
	a.CloseCompare()
	c := &compareState{group: group, btns: buttons{}, clks: clicks{}, tips: tips{}, lists: map[string]*widget.List{}}
	c.files.Axis = layout.Vertical
	a.compare = c
	title := "agent tasks"
	for _, t := range a.tasks.list {
		if t.Group == group {
			title = t.Title
			break
		}
	}
	c.close = a.s.OpenModal(shell.Modal{Title: "Compare: " + title, Width: 1100, Content: func(gtx C) D { return a.layoutCompare(gtx, c) },
		OnClose: func() {
			if a.compare == c {
				a.compare = nil
			}
		}})
	a.RefreshCompare()
}

// CloseCompare closes the comparison (closeCompare).
func (a *Area) CloseCompare() {
	if c := a.compare; c != nil {
		a.compare = nil
		c.close()
	}
}

// patchCompare runs change when the comparison of group is still open.
func (a *Area) patchCompare(group string, change func(c *compareState)) {
	if c := a.compare; c != nil && c.group == group {
		change(c)
		a.s.Invalidate()
	}
}

// RefreshCompare reads the open comparison again: the file list, the
// pair (kept while both are live, else the first two live tasks) and the
// selected file (kept while listed, else the first) (refreshCompare).
func (a *Area) RefreshCompare() {
	cb, ok := a.compareBackend()
	c := a.compare
	if !ok || c == nil {
		return
	}
	group := c.group
	shell.Go(a.s, func() (TaskComparison, error) { return cb.Compare(group) }, func(data TaskComparison, err error) {
		now := a.compare
		if now == nil || now.group != group {
			return
		}
		if err != nil {
			a.patchCompare(group, func(c *compareState) { c.err = err.Error() })
			return
		}
		var live []string
		for _, t := range data.Tasks {
			if !t.Task.Stale {
				live = append(live, t.Task.ID)
			}
		}
		pair := now.pair
		if pair == nil || !slices.Contains(live, pair[0]) || !slices.Contains(live, pair[1]) {
			pair = nil
			if len(live) >= 2 {
				pair = []string{live[0], live[1]}
			}
		}
		path := ""
		if now.path != "" && slices.ContainsFunc(data.Files, func(f agenttask.FileRow) bool { return f.Path == now.path }) {
			path = now.path
		} else if len(data.Files) > 0 {
			path = data.Files[0].Path
		}
		a.patchCompare(group, func(c *compareState) { c.data, c.pair, c.err = &data, pair, "" })
		a.SelectCompareFile(path)
	})
}

// SelectCompareFile shows one file of the open comparison: its diff in
// every task, and between the chosen pair ("" for none)
// (selectCompareFile).
func (a *Area) SelectCompareFile(path string) {
	cb, ok := a.compareBackend()
	c := a.compare
	if !ok || c == nil {
		return
	}
	group := c.group
	if path == "" {
		a.patchCompare(group, func(c *compareState) { c.path, c.file, c.between = "", nil, nil })
		return
	}
	if path != c.path {
		a.patchCompare(group, func(c *compareState) { c.path, c.file, c.between = path, nil, nil })
	}
	pair := slices.Clone(c.pair)
	type read struct {
		file    FileComparison
		between *TaskFileDiff
	}
	shell.Go(a.s, func() (read, error) {
		var r read
		var err error
		if r.file, err = cb.CompareFile(group, path); err != nil {
			return r, err
		}
		if pair != nil {
			d, err := cb.DiffBetween(pair[0], pair[1], path)
			if err != nil {
				return r, err
			}
			r.between = &d
		}
		return r, nil
	}, func(r read, err error) {
		if err != nil {
			a.patchCompare(group, func(c *compareState) { c.err = err.Error() })
			return
		}
		a.patchCompare(group, func(c *compareState) {
			if c.path == path {
				c.file, c.between, c.err = &r.file, r.between, ""
			}
		})
	})
}

// SetComparePair chooses the two tasks of the direct diff (setComparePair).
func (a *Area) SetComparePair(x, y string) {
	c := a.compare
	if c == nil || x == y {
		return
	}
	a.patchCompare(c.group, func(c *compareState) { c.pair, c.between = []string{x, y}, nil })
	a.SelectCompareFile(c.path)
}

// --- the view ---

const compareColW = unit.Dp(190)

func (a *Area) layoutCompare(gtx C, c *compareState) D {
	maxH := gtx.Constraints.Max.Y
	if maxH <= 0 || maxH > gtx.Dp(720) {
		maxH = gtx.Dp(720)
	}
	gtx.Constraints.Max.Y = maxH
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	var tasks []ComparedTask
	if c.data != nil {
		tasks = c.data.Tasks
	}
	views := make([]TaskView, len(tasks))
	for i, t := range tasks {
		views[i] = t.Task
	}
	labels := AttemptLabels(views)
	return column(gtx, 8,
		func(gtx C) D {
			if c.err == "" {
				return D{}
			}
			return a.wrapped(gtx, c.err, "--danger", 12)
		},
		func(gtx C) D {
			if c.data != nil || c.err != "" {
				return D{}
			}
			return a.muted(gtx, "Loading…")
		},
		func(gtx C) D {
			if c.data == nil {
				return D{}
			}
			return a.layoutCompareFiles(gtx, c, labels)
		},
		func(gtx C) D {
			if c.data == nil || c.path == "" {
				return D{}
			}
			return a.layoutCompareColumns(gtx, c, labels)
		},
		func(gtx C) D {
			if c.data == nil || c.path == "" || c.pair == nil {
				return D{}
			}
			return a.layoutCompareBetween(gtx, c, labels)
		},
		func(gtx C) D {
			return layout.E.Layout(gtx, func(gtx C) D {
				d, ok := a.btn(gtx, c.btns.get("close"), "Close", controls.Plain, false)
				if ok {
					a.CloseCompare()
				}
				return d
			})
		})
}

// layoutCompareFiles is the table: the files, and per task its state,
// totals, usage and Keep buttons.
func (a *Area) layoutCompareFiles(gtx C, c *compareState, labels map[string]string) D {
	data := c.data
	cell := func(w layout.Widget) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(compareColW), gtx.Dp(compareColW)
			return layout.Inset{Left: 6}.Layout(gtx, w)
		})
	}
	n := len(data.Files)
	files := strconv.Itoa(n) + " files"
	if n == 1 {
		files = "1 file"
	}
	head := []layout.FlexChild{layout.Flexed(1, func(gtx C) D {
		return row(gtx, 6, func(gtx C) D { return a.bold(gtx, files) }, func(gtx C) D {
			d, ok := a.btn(gtx, c.btns.get("refresh"), "Refresh", controls.Ghost, false)
			if ok {
				a.RefreshCompare()
			}
			return d
		})
	})}
	for _, ct := range data.Tasks {
		t := ct.Task
		acts := ActionsOf(t)
		state, label, hint := TaskStateInfo(t.State)
		if t.Stale {
			state, label = "stale", "stale"
		}
		summary := ct.Error
		if summary == "" {
			word := "files"
			if ct.Count == 1 {
				word = "file"
			}
			summary = fmt.Sprintf("%d %s +%d −%d · ↑%d", ct.Count, word, ct.Added, ct.Deleted, t.Ahead)
		}
		busy := a.tasks.busy[t.ID]
		head = append(head, cell(func(gtx C) D {
			return column(gtx, 2,
				func(gtx C) D {
					return row(gtx, 4,
						func(gtx C) D { return a.text(gtx, labels[t.ID], "--fg", controls.TextStyle{Size: 12}) },
						func(gtx C) D { return a.stateBadge(gtx, c.tips.get("st:"+t.ID), state, label, hint) })
				},
				func(gtx C) D { return a.muted(gtx, summary) },
				func(gtx C) D {
					if u := FormatTaskUsage(t); u != "" {
						return a.muted(gtx, u)
					}
					return D{}
				},
				func(gtx C) D {
					var ws []layout.Widget
					if acts.Merge {
						ws = append(ws, func(gtx C) D {
							d, ok := a.btn(gtx, c.btns.get("merge:"+t.ID), "Keep: Merge", controls.Ghost, busy)
							if ok {
								a.KeepTask(t, true)
							}
							return d
						})
					}
					if acts.PR {
						ws = append(ws, func(gtx C) D {
							d, ok := a.btn(gtx, c.btns.get("pr:"+t.ID), "Keep: PR", controls.Ghost, busy)
							if ok {
								a.KeepTask(t, false)
							}
							return d
						})
					}
					return wrapRow(gtx, ws)
				})
		}))
	}
	header := func(gtx C) D {
		return layout.Flex{Alignment: layout.Start}.Layout(gtx, head...)
	}
	rowOf := func(gtx C, f agenttask.FileRow) D {
		click := c.clks.get("file:" + f.Path)
		if click.Clicked(gtx) {
			a.SelectCompareFile(f.Path)
		}
		return a.clickable(gtx, click, func(gtx C) D {
			m := shell.Record(gtx, func(gtx C) D {
				children := []layout.FlexChild{layout.Flexed(1, func(gtx C) D {
					return a.text(gtx, f.Path, "--fg", controls.TextStyle{Size: 12})
				})}
				for _, ch := range f.Changes {
					col := "--fg"
					switch {
					case ch == nil:
						col = "--fg-muted"
					case ch.Untracked:
						col = "--untracked"
					}
					children = append(children, cell(func(gtx C) D {
						return a.text(gtx, ChangeCell(ch), col, controls.TextStyle{Size: 12, Mono: true})
					}))
				}
				return layout.UniformInset(2).Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
				})
			})
			if f.Path == c.path {
				shell.Fill(gtx, a.kit.C("--bg-active"), image.Rectangle{Max: m.Dims.Size})
			}
			m.Call.Add(gtx.Ops)
			return m.Dims
		})
	}
	return column(gtx, 4,
		header,
		func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(200))
			return material.List(a.s.Mat, &c.files).Layout(gtx, n, func(gtx C, i int) D {
				return fullWidth(gtx, func(gtx C) D { return rowOf(gtx, data.Files[i]) })
			})
		},
		func(gtx C) D {
			if n == 0 {
				return a.muted(gtx, "No task changed a file yet.")
			}
			return D{}
		},
		func(gtx C) D {
			if data.Truncated {
				return a.muted(gtx, "More files were changed than are listed.")
			}
			return D{}
		})
}

// layoutCompareColumns is the selected file's diff in every task, side by
// side.
func (a *Area) layoutCompareColumns(gtx C, c *compareState, labels map[string]string) D {
	var changes []*agenttask.FileChange
	for _, f := range c.data.Files {
		if f.Path == c.path {
			changes = f.Changes
		}
	}
	var children []layout.FlexChild
	for i, ct := range c.data.Tasks {
		var change *agenttask.FileChange
		if i < len(changes) {
			change = changes[i]
		}
		var d *TaskFileDiff
		if c.file != nil && i < len(c.file.Tasks) {
			d = &c.file.Tasks[i]
		}
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 6}.Layout))
		}
		key := "col:" + ct.Task.ID
		children = append(children, layout.Flexed(1, func(gtx C) D {
			return column(gtx, 2,
				func(gtx C) D {
					return spread(gtx, func(gtx C) D {
						return a.text(gtx, labels[ct.Task.ID]+" · "+c.path, "--fg", controls.TextStyle{Size: 12})
					}, func(gtx C) D { return a.muted(gtx, ChangeCell(change)) })
				},
				func(gtx C) D { return a.layoutDiffLines(gtx, c.list(key), d) })
		}))
	}
	return layout.Flex{}.Layout(gtx, children...)
}

// layoutCompareBetween is the direct diff between the chosen pair.
func (a *Area) layoutCompareBetween(gtx C, c *compareState, labels map[string]string) D {
	var opts []controls.Option
	for _, ct := range c.data.Tasks {
		if !ct.Task.Stale {
			opts = append(opts, controls.Option{Value: ct.Task.ID, Label: labels[ct.Task.ID]})
		}
	}
	sel := func(i int) layout.Widget {
		return func(gtx C) D {
			s := &c.sel[i]
			s.Value = c.pair[i]
			d := s.Layout(gtx, a.kit, controls.SelectProps{Options: opts, Size: controls.SM})
			if s.Changed() {
				p := slices.Clone(c.pair)
				p[i] = s.Value
				a.SetComparePair(p[0], p[1])
			}
			return d
		}
	}
	stat := ""
	if c.between != nil {
		stat = fmt.Sprintf("+%d −%d", c.between.Added, c.between.Deleted)
	}
	return column(gtx, 2,
		func(gtx C) D {
			return row(gtx, 6,
				func(gtx C) D { return a.text(gtx, "Direct diff", "--fg", controls.TextStyle{Size: 12}) },
				sel(0),
				func(gtx C) D { return a.muted(gtx, "→") },
				sel(1),
				func(gtx C) D { return a.muted(gtx, stat) })
		},
		func(gtx C) D { return a.layoutDiffLines(gtx, c.list("between"), c.between) })
}

var diffMark = map[string]string{"add": "+", "del": "−", "ctx": " ", "hunk": ""}

// layoutDiffLines is one diff as Go made it: unified lines, or the note why
// there are none (DiffLines).
func (a *Area) layoutDiffLines(gtx C, l *widget.List, d *TaskFileDiff) D {
	if d == nil {
		return a.muted(gtx, "Loading…")
	}
	var head []layout.Widget
	if d.Note != "" {
		head = append(head, func(gtx C) D { return a.muted(gtx, d.Note) })
	}
	n := len(d.Lines)
	extra := 0
	if d.Truncated {
		extra = 1
	}
	num := func(gtx C, v int) D {
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(36), gtx.Dp(36)
		s := ""
		if v != 0 {
			s = strconv.Itoa(v)
		}
		return a.text(gtx, s, "--fg-faint", controls.TextStyle{Size: 11, Mono: true})
	}
	return column(gtx, 2,
		func(gtx C) D { return column(gtx, 2, head...) },
		func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(220))
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return material.List(a.s.Mat, l).Layout(gtx, n+extra, func(gtx C, i int) D {
				if i == n {
					return a.muted(gtx, "The diff is longer: open it in the diff view.")
				}
				ln := d.Lines[i]
				col := "--fg"
				if ln.Kind == "hunk" {
					col = "--fg-muted"
				}
				m := shell.Record(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return num(gtx, ln.A) }),
						layout.Rigid(func(gtx C) D { return num(gtx, ln.B) }),
						layout.Rigid(func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Dp(14)
							return a.text(gtx, diffMark[ln.Kind], col, controls.TextStyle{Size: 12, Mono: true})
						}),
						layout.Flexed(1, func(gtx C) D { return a.text(gtx, ln.Text, col, controls.TextStyle{Size: 12, Mono: true}) }))
				})
				switch ln.Kind {
				case "add":
					shell.Fill(gtx, a.kit.C("--diff-ins-bg"), image.Rectangle{Max: m.Dims.Size})
				case "del":
					shell.Fill(gtx, a.kit.C("--diff-del-bg"), image.Rectangle{Max: m.Dims.Size})
				}
				m.Call.Add(gtx.Ops)
				return m.Dims
			})
		})
}
