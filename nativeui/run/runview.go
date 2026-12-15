package run

import (
	"fmt"
	"gioui.org/io/key"
	"image"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/gesture"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/internal/testrun"
	"flint/nativeui/shell"
	gioterm "flint/nativeui/terminal"
	"flint/nativeui/terminal/vt"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/widgets/split"

	"flint/nativeui/hand"
)

// runScrollback is the console's scrollback (RunView.tsx: scrollback 5000).
const runScrollback = 5000

// runView is a run tab (components/run/RunView.tsx): toolbar, test results
// for test runs, and the console (xterm in the web UI: a terminal here).
type runView struct {
	a   *Area
	key string

	screen *vt.Screen
	term   *gioterm.Terminal
	redraw func()
	// input is the process keystrokes go to: a running configuration's id,
	// "" otherwise (tests take no input). Read by the screen's goroutine.
	input atomic.Pointer[string]

	rerunB, stopB controls.IconButton
	rerunFailedB  controls.Button
	fixB          controls.Button
	fixExitB      controls.Button
	hidePassed    controls.Checkbox

	// The results tree (TestPanel).
	split     split.Split
	list      widget.List
	rows      clicks
	twisty    clicks
	runRow    map[string]*controls.Button
	collapsed map[string]bool
	selected  string
	details   detailsView
	lastRunID string
}

func newRunView(a *Area, key string) *runView {
	v := &runView{a: a, key: key, rows: clicks{}, twisty: clicks{}, runRow: map[string]*controls.Button{}, collapsed: map[string]bool{}}
	v.list.Axis = layout.Vertical
	v.split.Axis = layout.Horizontal
	v.split.Ratio = 0.34 // usePersistentNumber('flint.testTreeWidth', 340) of ~1000
	v.split.MinFirst, v.split.MinSecond = 180, 200
	v.redraw = vt.Throttle(8*time.Millisecond, a.s.Invalidate)
	empty := ""
	v.input.Store(&empty)
	return v
}

// reset starts the console over for a new process of sess (resetConsole):
// a new screen, so nothing of the last run is left.
func (v *runView) reset(sess *session) {
	cols, rows := 120, 30
	if size, ok := v.a.sizes[v.key]; ok {
		cols, rows = size[0], size[1]
	}
	if v.screen != nil {
		_ = v.screen.Close()
	}
	v.screen = vt.New(cols, rows, runInput{v}, vt.Options{Scrollback: runScrollback})
	v.term = &gioterm.Terminal{
		Screen:   v.screen,
		Shaper:   v.a.s.MonoShaper,
		OnResize: func(c, r int) { v.a.resized(v.key, c, r) },
		OnOpenLink: func(link string) {
			go func() {
				if err := v.a.b.OpenURL(link); err != nil {
					v.a.s.Toast(err.Error(), shell.ToastError)
				}
			}()
		},
	}
	id := ""
	if sess.kind == "config" {
		id = sess.runID
	}
	v.input.Store(&id)
	if sess.runID != v.lastRunID {
		v.selected = "" // a new run starts with a fresh tree
		v.lastRunID = sess.runID
	}
}

// ended: the process exited; show the first failure (TestPanel effect).
func (v *runView) ended(sess *session) {
	empty := ""
	v.input.Store(&empty)
	if v.selected == "" {
		if f := FailedNodes(sess.tree); len(f) > 0 {
			v.selected = f[0].ID
		}
	}
	v.redraw()
}

// runInput sends console input to the running configuration.
type runInput struct{ v *runView }

func (r runInput) Write(p []byte) (int, error) {
	r.v.a.sendInput(*r.v.input.Load(), string(p))
	return len(p), nil
}

func (v *runView) session() *session { return v.a.sessions[v.key] }

// Focus focuses the console of a configuration (it takes input).
func (v *runView) Focus() {
	if s := v.session(); s != nil && s.kind == "config" {
		v.term.Focus()
	}
}

// FocusScope: the console keeps the keys a terminal owns.
func (v *runView) FocusScope() shell.Scope {
	if v.term != nil && v.term.Focused() {
		return shell.ScopeTerminal
	}
	return 0
}

// RequestClose asks before a running process is stopped (EditorArea.tsx).
func (v *runView) RequestClose(close func()) {
	s := v.session()
	if s == nil || !s.running {
		close()
		return
	}
	title := s.title
	if t, ok := v.a.s.Tab(RunTabID(v.key)); ok {
		title = t.Title
	}
	v.a.s.Confirm(title+" is still running. Stop it and close the tab?", "Stop", func(ok bool) {
		if ok {
			close()
		}
	})
}

// Dispose stops the process and forgets the session (closeRunSession).
func (v *runView) Dispose() {
	v.a.closeSession(v.key)
	if v.screen != nil {
		_ = v.screen.Close()
	}
}

func (v *runView) Layout(gtx C) D {
	s := v.session()
	if s == nil {
		return D{Size: gtx.Constraints.Max}
	}
	shell.Fill(gtx, v.a.s.Color("--bg-editor"), image.Rectangle{Max: gtx.Constraints.Max})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return v.layoutToolbar(gtx, s) }),
		layout.Flexed(1, func(gtx C) D {
			if s.kind != "tests" {
				return v.term.Layout(gtx, v.a.s.Theme)
			}
			return v.split.Layout(gtx, v.a.s.Theme, func(gtx C) D { return v.layoutTests(gtx, s) },
				func(gtx C) D { return v.term.Layout(gtx, v.a.s.Theme) })
		}),
	)
}

func (v *runView) layoutToolbar(gtx C, s *session) D {
	a := v.a
	tests := s.kind == "tests"
	noFailures := len(FailedNodes(s.tree)) == 0
	fixExit := canFixRunExit(s)
	rerunIcon := "play"
	if s.running {
		rerunIcon = "retry"
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			ok, d := a.iconButton(gtx, &v.rerunB, rerunIcon, "Rerun ("+a.s.KeyHint("run.selected")+")", false)
			if ok {
				a.Rerun(v.key)
			}
			return d
		}),
		layout.Rigid(func(gtx C) D {
			ok, d := a.iconButton(gtx, &v.stopB, "stop", "Stop ("+a.s.KeyHint("run.stop")+")", !s.running)
			if ok {
				a.Stop(v.key)
			}
			return d
		}),
	}
	if tests {
		children = append(children,
			gap(4),
			layout.Rigid(func(gtx C) D {
				ok, d := a.button(gtx, &v.rerunFailedB, "Rerun Failed", controls.Ghost, s.running || noFailures, "Rerun failed tests")
				if ok {
					a.RerunFailedTests()
				}
				return d
			}),
			gap(4),
			layout.Rigid(func(gtx C) D {
				if noFailures && fixExit {
					return v.fixExitButton(gtx)
				}
				mods, ok, d := a.buttonWith(gtx, &v.fixB, "Fix with agent", controls.Plain, s.running || noFailures, "Send the failures to the agent chat ("+altName(a.s)+"-click sends right away)")
				if ok {
					a.FixFailedTestsWithAgent(mods.Contain(key.ModAlt)) // ⌥-click sends them right away (RunView.tsx)
				}
				return d
			}),
			gap(8),
			layout.Rigid(func(gtx C) D {
				return v.hidePassed.Layout(gtx, a.kit, controls.CheckboxProps{Label: "Hide passed"})
			}),
		)
	}
	if !tests && fixExit {
		children = append(children, gap(4), layout.Rigid(v.fixExitButton))
	}
	children = append(children, grow())
	if tests {
		c := CountTests(s.tree)
		if c.Total > 0 {
			children = append(children, layout.Rigid(func(gtx C) D { return v.layoutCounts(gtx, c) }), gap(12))
		}
	}
	children = append(children, layout.Rigid(func(gtx C) D { return v.layoutStatus(gtx, s) }))
	return a.toolbar(gtx, children...)
}

// fixExitButton is FixExitButton: "Fix with agent" for a run that failed
// without a failed test (a configuration's exit, a build error).
func (v *runView) fixExitButton(gtx C) D {
	a := v.a
	mods, ok, d := a.buttonWith(gtx, &v.fixExitB, "Fix with agent", controls.Plain, false,
		"Send the command, how it ended and the end of its output to the agent chat ("+altName(a.s)+"-click sends right away)")
	if ok {
		a.FixRunExitWithAgent(v.key, mods.Contain(key.ModAlt))
	}
	return d
}

// layoutCounts is TestCountsView: failed, passed, skipped of total.
func (v *runView) layoutCounts(gtx C, c Counts) D {
	a := v.a
	var kids []layout.FlexChild
	part := func(icon, colorVar string, n int) {
		kids = append(kids, layout.Rigid(func(gtx C) D { return a.icon(gtx, icon, 13, colorVar) }), gap(3),
			layout.Rigid(func(gtx C) D { return a.label(gtx, strconv.Itoa(n), colorVar, textSize) }), gap(8))
	}
	if c.Failed > 0 {
		part("close", "--danger", c.Failed)
	}
	part("check", "--ok", c.Passed)
	if c.Skipped > 0 {
		part("minus", "--fg-muted", c.Skipped)
	}
	kids = append(kids, layout.Rigid(func(gtx C) D { return a.label(gtx, fmt.Sprintf("of %d", c.Total), "--fg-muted", textSize) }))
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
}

// layoutStatus is RunStatus.
func (v *runView) layoutStatus(gtx C, s *session) D {
	if s.running {
		return v.a.label(gtx, "Running…", "--info", textSize)
	}
	if s.exit == nil {
		return D{}
	}
	text, ok := ExitLabel(*s.exit)
	col := "--danger"
	if ok {
		col = "--ok"
	}
	return v.a.label(gtx, text, col, textSize)
}

// statusIcon is a test's icon and colour (STATUS_ICON: ◌ ✓ ✗ ↷ ⊘, drawn
// with the kit's icons).
func statusIcon(st testrun.Status) (string, string) {
	switch st {
	case testrun.Passed:
		return "check", "--ok"
	case testrun.Failed:
		return "close", "--danger"
	case testrun.Skipped:
		return "minus", "--fg-muted"
	case testrun.Cancelled:
		return "stop", "--warn"
	}
	return "circle", "--fg-muted"
}

// layoutTests is TestPanel: the results tree over the selected test's
// details.
func (v *runView) layoutTests(gtx C, s *session) D {
	a := v.a
	shell.Fill(gtx, a.s.Color("--bg-sidebar"), image.Rectangle{Max: gtx.Constraints.Max})
	rows := VisibleRows(s.tree, v.collapsed, v.hidePassed.Checked)
	sel, hasSel := s.tree.Nodes[v.selected]
	showDetails := hasSel && (sel.Output != "" || sel.Location != nil)
	tree := func(gtx C) D {
		if len(rows) == 0 {
			if s.running {
				return a.placeholder(gtx, "Waiting for results…")
			}
			return a.placeholder(gtx, "No tests reported.")
		}
		return material(gtx, &v.list, len(rows), func(gtx C, i int) D { return v.layoutRow(gtx, s, rows[i]) })
	}
	if !showDetails {
		return tree(gtx)
	}
	h := gtx.Constraints.Max.Y
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, tree),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.Y = h * 45 / 100
			gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
			shell.Fill(gtx, a.s.Color("--border"), image.Rect(0, 0, gtx.Constraints.Max.X, 1))
			return v.details.layout(gtx, a, v.key, sel)
		}),
	)
}

// material lays out n rows of a scrolling list.
func material(gtx C, l *widget.List, n int, row layout.ListElement) D {
	return l.List.Layout(gtx, n, row)
}

func (v *runView) layoutRow(gtx C, s *session, r Row) D {
	a := v.a
	n := r.Node
	g := v.rows.get(n.ID)
	tw := v.twisty.get(n.ID)
	for {
		e, ok := tw.Update(gtx.Source)
		if !ok {
			break
		}
		if e.Kind == gesture.KindClick && r.HasChildren {
			v.collapsed[n.ID] = !v.collapsed[n.ID]
		}
	}
	btn := v.runRow[n.ID]
	if btn == nil {
		btn = new(controls.Button)
		v.runRow[n.ID] = btn
	}
	clicked, d := a.row(gtx, g, n.ID == v.selected, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			gap(indentStart+indentStep*unit.Dp(r.Depth)),
			layout.Rigid(func(gtx C) D {
				sz := image.Pt(gtx.Dp(14), gtx.Dp(rowH))
				if r.HasChildren {
					offset(gtx, 0, (sz.Y-gtx.Dp(14))/2, func(gtx C) D { return a.chevron(gtx, !v.collapsed[n.ID], 14, "--fg-muted") })
				}
				defer clipRect(gtx, sz).Pop()
				tw.Add(gtx.Ops)
				return D{Size: sz}
			}),
			layout.Rigid(func(gtx C) D { ic, col := statusIcon(n.Status); return a.icon(gtx, ic, 13, col) }),
			gap(6),
			layout.Flexed(1, func(gtx C) D { return a.label(gtx, n.Name, "--fg", textSize) }),
			layout.Rigid(func(gtx C) D {
				if n.ElapsedMs == 0 {
					return D{}
				}
				return layout.Inset{Left: 6, Right: 4}.Layout(gtx, func(gtx C) D {
					return a.label(gtx, FormatElapsed(n.ElapsedMs), "--fg-faint", smallSize)
				})
			}),
			layout.Rigid(func(gtx C) D {
				if !g.Hovered() && !btn.Hovered() {
					return D{Size: image.Pt(gtx.Dp(24), 0)}
				}
				name := n.Test
				if name == "" {
					name = n.Name
				}
				if a.iconButtonSmall(gtx, btn, "Run "+name, s.running) {
					a.RunTestNode(n)
				}
				return D{Size: image.Pt(gtx.Dp(24), gtx.Dp(rowH))}
			}),
		)
	})
	if hover := g.Hovered(); hover {
		name := n.Test
		if name == "" {
			name = n.Name
		}
		a.s.Tooltip(name)
	}
	switch clicked {
	case 1:
		v.selected = n.ID
	case 2:
		v.selected = n.ID
		if n.Location != nil {
			a.OpenLink(v.key, n.Location.Path, n.Location.Line, "")
		}
	}
	return d
}

// iconButtonSmall is the ▶ of a results row.
func (a *Area) iconButtonSmall(gtx C, b *controls.Button, tip string, disabled bool) bool {
	gtx.Constraints.Max = image.Pt(gtx.Dp(24), gtx.Dp(rowH))
	b.Layout(gtx, a.kit, controls.ButtonProps{Icon: "play", Variant: controls.Ghost, Size: controls.SM, Disabled: disabled})
	if b.Hovered() {
		a.s.Tooltip(tip)
	}
	return b.Clicked() && !disabled
}

// detailsView is TestDetails: the location and the output of a failed or
// skipped test, with clickable file:line references.
type detailsView struct {
	list  widget.List
	loc   controls.Button
	links map[string]*widget.Clickable
	node  string
	lines []string
}

func (dv *detailsView) layout(gtx C, a *Area, key string, n testrun.Node) D {
	if dv.node != n.ID || dv.lines == nil {
		dv.node = n.ID
		dv.lines = strings.Split(n.Output, "\n")
		dv.links = map[string]*widget.Clickable{}
		dv.list.Axis = layout.Vertical
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if n.Location == nil {
				return D{}
			}
			gtx.Constraints.Min.X = 0
			return layout.Inset{Left: 6, Top: 4}.Layout(gtx, func(gtx C) D {
				label := fmt.Sprintf("%s:%d", path.Base(n.Location.Path), n.Location.Line)
				ok, d := a.button(gtx, &dv.loc, label, controls.Link, false, "")
				if ok {
					a.OpenLink(key, n.Location.Path, n.Location.Line, "")
				}
				return d
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Left: 8, Right: 8, Top: 4}.Layout(gtx, func(gtx C) D {
				return dv.list.List.Layout(gtx, len(dv.lines), func(gtx C, i int) D {
					return dv.layoutLine(gtx, a, key, n, i)
				})
			})
		}),
	)
}

// layoutLine is one output line, its path links clickable (linkify).
func (dv *detailsView) layoutLine(gtx C, a *Area, key string, n testrun.Node, i int) D {
	line := dv.lines[i]
	links := FindPathLinks(line)
	if len(links) == 0 {
		if line == "" {
			line = " "
		}
		return a.mono(gtx, line, "--fg", smallSize)
	}
	var kids []layout.FlexChild
	pos := 0
	for j, l := range links {
		before := line[pos:l.Start]
		if before != "" {
			kids = append(kids, layout.Rigid(func(gtx C) D { return a.mono(gtx, before, "--fg", smallSize) }))
		}
		k := fmt.Sprintf("%d:%d", i, j)
		c := dv.links[k]
		if c == nil {
			c = new(widget.Clickable)
			dv.links[k] = c
		}
		text, link := line[l.Start:l.End], l
		kids = append(kids, layout.Rigid(func(gtx C) D {
			if c.Clicked(gtx) {
				a.OpenLink(key, link.Path, link.Line, n.Dir)
			}
			return hand.Layout(gtx, c, func(gtx C) D { return a.mono(gtx, text, "--accent", smallSize) })
		}))
		pos = l.End
	}
	if rest := line[pos:]; rest != "" {
		kids = append(kids, layout.Rigid(func(gtx C) D { return a.mono(gtx, rest, "--fg", smallSize) }))
	}
	return layout.Flex{}.Layout(gtx, kids...)
}

// altName is the Alt key as the platform calls it (lib/platform.ts modifierName).
func altName(s *shell.Shell) string {
	if s.Mac {
		return "⌥"
	}
	return "Alt"
}
