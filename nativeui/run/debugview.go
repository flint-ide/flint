package run

import (
	"fmt"
	"image"
	"path"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/internal/dap"
	"flint/nativeui/editor"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/widgets/split"
)

// debugView is the debug tab (components/debug/DebugView.tsx): stepping
// toolbar, frames and variables, and the console with the expression
// field.
type debugView struct {
	a *Area

	restartB, stopB                     controls.IconButton
	resumeB, pauseB, overB, intoB, outB controls.IconButton
	split                               split.Split
	side                                widget.List
	frameRows, varRows                  clicks
	console                             *editor.Editor
	consoleGen                          int
	eval                                controls.Input
}

func newDebugView(a *Area) *debugView {
	v := &debugView{a: a, frameRows: clicks{}, varRows: clicks{}}
	v.split.Axis = layout.Horizontal
	v.split.Ratio = 0.3 // usePersistentNumber('flint.debugFramesWidth', 300) of ~1000
	v.split.MinFirst, v.split.MinSecond = 180, 200
	v.side.Axis = layout.Vertical
	v.console = editor.New(editor.Config{Theme: a.s.Theme, Face: a.s.MonoFace, Shaper: a.s.MonoShaper, Glyphs: a.s.Glyphs})
	v.console.ReadOnly = true
	v.consoleGen = -1
	return v
}

// RequestClose asks before a debugged program is stopped (EditorArea.tsx).
func (v *debugView) RequestClose(close func()) {
	if !v.a.isDebugging() {
		close()
		return
	}
	v.a.s.Confirm("The debugged program is still running. Stop it and close the tab?", "Stop", func(ok bool) {
		if ok {
			close()
		}
	})
}

// Dispose stops the session when the tab closes.
func (v *debugView) Dispose() { v.a.StopDebug() }

// FocusScope: the console is an editor.
func (v *debugView) FocusScope() shell.Scope {
	if v.console.Focused() {
		return shell.ScopeEditor
	}
	return 0
}

func statusText(s *debugSession) (string, string) {
	switch s.status {
	case statusStarting:
		return "Starting…", "--info"
	case statusRunning:
		return "Running", "--info"
	case statusPaused:
		if s.stopReason != "" {
			return "Paused (" + s.stopReason + ")", "--warn"
		}
		return "Paused", "--warn"
	}
	return "Finished", "--fg-muted"
}

func (v *debugView) Layout(gtx C) D {
	a := v.a
	shell.Fill(gtx, a.s.Color("--bg-editor"), image.Rectangle{Max: gtx.Constraints.Max})
	s := a.dbg.session
	if s == nil {
		return a.placeholder(gtx, "No debug session.")
	}
	if v.consoleGen != a.dbg.outputGen {
		v.consoleGen = a.dbg.outputGen
		v.console.SetText(a.dbg.output)
		v.console.Changed()
		v.console.ScrollToLine(v.console.Doc().Buffer().LineCount())
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return v.layoutToolbar(gtx, s) }),
		layout.Flexed(1, func(gtx C) D {
			return v.split.Layout(gtx, a.s.Theme, func(gtx C) D { return v.layoutSide(gtx, s) },
				func(gtx C) D { return v.layoutConsole(gtx, s) })
		}),
	)
}

func (v *debugView) layoutToolbar(gtx C, s *debugSession) D {
	a := v.a
	paused := s.status == statusPaused
	live := s.status == statusRunning || paused
	ib := func(b *controls.IconButton, icon, tip string, disabled bool, run func()) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			ok, d := a.iconButton(gtx, b, icon, tip, disabled)
			if ok {
				run()
			}
			return d
		})
	}
	text, col := statusText(s)
	return a.toolbar(gtx,
		ib(&v.restartB, "retry", "Restart", false, a.RestartDebug),
		ib(&v.stopB, "stop", "Stop ("+a.s.KeyHint("debug.stop")+")", !live && s.status != statusStarting, a.StopDebug),
		layout.Rigid(func(gtx C) D {
			h := gtx.Dp(18)
			w := gtx.Dp(9)
			shell.Fill(gtx, a.s.Color("--border"), image.Rect(w/2, 0, w/2+1, h))
			return D{Size: image.Pt(w, h)}
		}),
		ib(&v.resumeB, "play", "Resume ("+a.s.KeyHint("debug.resume")+")", !paused, func() { a.DebugStep("continue") }),
		ib(&v.pauseB, "pause", "Pause", s.status != statusRunning, func() { a.DebugStep("pause") }),
		ib(&v.overB, "arrowRight", "Step Over ("+a.s.KeyHint("debug.stepOver")+")", !paused, func() { a.DebugStep("next") }),
		ib(&v.intoB, "arrowDown", "Step Into ("+a.s.KeyHint("debug.stepInto")+")", !paused, func() { a.DebugStep("stepIn") }),
		ib(&v.outB, "arrowUp", "Step Out ("+a.s.KeyHint("debug.stepOut")+")", !paused, func() { a.DebugStep("stepOut") }),
		gap(10),
		layout.Rigid(func(gtx C) D { return a.label(gtx, text, col, textSize) }),
		grow(),
	)
}

// varRow is a row of the variables tree.
type varRow struct {
	key, name, value, typ string
	ref, depth            int
	loading               bool
}

// variableRows flattens the scopes and the expanded variables.
func variableRows(s *debugSession) []varRow {
	var rows []varRow
	var add func(name, value, typ string, ref, depth int, key string)
	add = func(name, value, typ string, ref, depth int, key string) {
		rows = append(rows, varRow{key: key, name: name, value: value, typ: typ, ref: ref, depth: depth})
		if ref <= 0 || !s.expanded[ref] {
			return
		}
		children, ok := s.vars[ref]
		if !ok {
			rows = append(rows, varRow{key: key + "/…", name: "Loading…", depth: depth + 1, loading: true})
			return
		}
		for i, c := range children {
			add(c.Name, c.Value, c.Type, c.VariablesReference, depth+1, fmt.Sprintf("%s/%d:%s", key, i, c.Name))
		}
	}
	for _, sc := range s.scopes {
		add(sc.Name, "", "", sc.VariablesReference, 0, fmt.Sprintf("scope:%d", sc.VariablesReference))
	}
	return rows
}

// layoutSide is the frames over the variables.
func (v *debugView) layoutSide(gtx C, s *debugSession) D {
	a := v.a
	shell.Fill(gtx, a.s.Color("--bg-sidebar"), image.Rectangle{Max: gtx.Constraints.Max})
	if s.status != statusPaused {
		msg := "Running…"
		if s.status == statusEnded {
			msg = "Not running"
		}
		return a.placeholder(gtx, msg)
	}
	vars := variableRows(s)
	n := 1 + len(s.frames) + 1 + len(vars)
	return v.side.List.Layout(gtx, n, func(gtx C, i int) D {
		switch {
		case i == 0:
			return a.heading(gtx, "Frames")
		case i <= len(s.frames):
			return v.layoutFrame(gtx, s, s.frames[i-1])
		case i == len(s.frames)+1:
			return a.heading(gtx, "Variables")
		}
		return v.layoutVar(gtx, vars[i-len(s.frames)-2])
	})
}

func (v *debugView) layoutFrame(gtx C, s *debugSession, f dap.StackFrame) D {
	a := v.a
	p := framePath(f)
	g := v.frameRows.get(fmt.Sprint(f.ID))
	col := "--fg"
	if p == "" {
		col = "--fg-muted"
	}
	n, d := a.row(gtx, g, f.ID == s.frameID, func(gtx C) D {
		return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return a.label(gtx, f.Name, col, textSize) }),
				layout.Rigid(func(gtx C) D {
					if p == "" {
						return D{}
					}
					return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D {
						return a.label(gtx, fmt.Sprintf("%s:%d", path.Base(p), f.Line), "--fg-muted", smallSize)
					})
				}),
			)
		})
	})
	if g.Hovered() {
		if p != "" {
			a.s.Tooltip(fmt.Sprintf("%s:%d", p, f.Line))
		} else {
			a.s.Tooltip(f.Name)
		}
	}
	if n > 0 {
		a.SelectFrame(f.ID)
	}
	return d
}

func (v *debugView) layoutVar(gtx C, r varRow) D {
	a := v.a
	if r.loading {
		return layout.Inset{Left: unit.Dp(20) + indentStep*unit.Dp(r.depth-1)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = gtx.Dp(rowH)
			return layout.W.Layout(gtx, func(gtx C) D { return a.label(gtx, r.name, "--fg-muted", textSize) })
		})
	}
	g := v.varRows.get(r.key)
	n, d := a.row(gtx, g, false, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			gap(indentStart+indentStep*unit.Dp(r.depth)),
			layout.Rigid(func(gtx C) D {
				sz := image.Pt(gtx.Dp(14), gtx.Dp(14))
				if r.ref > 0 {
					a.chevron(gtx, a.dbg.session.expanded[r.ref], 14, "--fg-muted")
				}
				return D{Size: sz}
			}),
			layout.Rigid(func(gtx C) D {
				if r.depth == 0 {
					return a.bold(gtx, r.name, "--fg-muted", textSize)
				}
				return a.mono(gtx, r.name, "--syn-property", textSize)
			}),
			layout.Flexed(1, func(gtx C) D {
				if r.value == "" {
					return D{}
				}
				return a.mono(gtx, " = "+r.value, "--fg", textSize)
			}),
		)
	})
	if g.Hovered() {
		if r.typ != "" {
			a.s.Tooltip(r.name + " " + r.typ + " = " + r.value)
		} else if r.value != "" {
			a.s.Tooltip(r.value)
		}
	}
	if n > 0 && r.ref > 0 {
		a.ToggleVariable(r.ref)
	}
	return d
}

// layoutConsole is the console and the expression field.
func (v *debugView) layoutConsole(gtx C, s *debugSession) D {
	a := v.a
	placeholder := "Pause the program to evaluate in a frame"
	if s.status == statusPaused {
		placeholder = "Evaluate expression (Enter)"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, v.console.Layout),
		layout.Rigid(func(gtx C) D {
			return layout.UniformInset(6).Layout(gtx, func(gtx C) D {
				d := v.eval.Layout(gtx, a.kit, controls.InputProps{Size: controls.SM, Placeholder: placeholder, Mono: true, Disabled: s.status == statusEnded})
				if text, ok := v.eval.Submitted(); ok && strings.TrimSpace(text) != "" {
					a.Evaluate(text)
					v.eval.SetText("")
				}
				return d
			})
		}),
	)
}
