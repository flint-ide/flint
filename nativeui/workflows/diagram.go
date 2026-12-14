package workflows

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	fw "flint/internal/features/workflows"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/workflows/cards"
)

// diagram is the workflow tab (WorkflowView.tsx): one workflow of a folder
// as its steps (read only), the text of the picked step below.
type diagram struct {
	a         *Area
	dir, name string
	picked    int // -1: none
	w         widgets
	list      widget.List
	detail    detailState
}

func newDiagram(a *Area, dir, name string) *diagram {
	d := &diagram{a: a, dir: dir, name: name, picked: -1, w: newWidgets()}
	d.list.Axis = layout.Vertical
	return d
}

// Dispose is the tab closed.
func (d *diagram) Dispose() {
	id := WorkflowTabID(d.dir, d.name)
	if d.a.diagrams[id] == d {
		delete(d.a.diagrams, id)
	}
}

// ViewState is what the tab shows: "loading", "error", "missing" or
// "ready" (with the workflow and why it can't run).
func ViewState(l *fw.Listing, readErr, name string) (state, text string, w *fw.WorkflowView) {
	if l != nil {
		for i := range l.Workflows {
			if x := &l.Workflows[i]; x.Name == name {
				problem := x.Problem
				if problem == "" && len(x.Steps) == 0 {
					problem = "It has no steps."
				}
				return "ready", problem, x
			}
		}
		return "missing", WorkflowGone, nil
	}
	if readErr != "" {
		return "error", readErr, nil
	}
	return "loading", "", nil
}

func (d *diagram) Layout(gtx C) D {
	a, u, w := d.a, d.a.u, d.w
	l, lerr := a.Listed(d.dir)
	state, text, wf := ViewState(l, lerr, d.name)
	msg := func(s, color string) D {
		return layout.UniformInset(16).Layout(gtx, func(gtx C) D { return u.Wrapped(gtx, s, color, 13) })
	}
	switch state {
	case "loading":
		return msg("Loading the workflow…", "--fg-muted")
	case "error":
		return msg(text, "--danger")
	case "missing":
		return msg(text, "--fg-muted")
	}
	flow := *wf
	if d.picked >= len(flow.Steps) {
		d.picked = -1
	}
	ok := Usable(flow)
	runHint := "Run " + flow.Name + ": you say what to do, then pick the agent"
	if !ok {
		runHint = "Can't run: " + text
	}
	acts := []layout.Widget{w.act(u, "run", "Run…", runHint, controls.Primary, !ok, func() { a.OpenRunDialog(flow.Name, d.dir) })}
	if flow.Path != "" {
		path := flow.Path
		acts = append(acts, w.act(u, "file", "Open file", "Open "+path, controls.Plain, false, func() { a.openFile(path) }))
	}
	srcTone := cards.Tone("")
	if flow.Problem != "" {
		srcTone = "error"
	}
	rows := []layout.Widget{
		func(gtx C) D {
			return cards.Spread(gtx, func(gtx C) D {
				return cards.Column(gtx, 4,
					func(gtx C) D { return u.Bold(gtx, flow.Name, 16) },
					func(gtx C) D {
						return cards.Wrap(gtx, 10, w.marker(u, "src", SourceLabel(flow.Source), srcTone, ""),
							func(gtx C) D { return u.Text(gtx, StepCount(len(flow.Steps)), "--fg-muted", 12) },
							func(gtx C) D { return a.kindSummary(gtx, w, "kinds", flow.Steps) })
					})
			}, func(gtx C) D { return cards.Row(gtx, 6, acts...) })
		},
	}
	if desc := strings.TrimSpace(flow.Description); desc != "" {
		rows = append(rows, func(gtx C) D { return u.Wrapped(gtx, desc, "--fg-muted", 13) })
	}
	if text != "" {
		rows = append(rows, func(gtx C) D { return u.Placeholder(gtx, text, "--danger") })
	}
	rows = append(rows, func(gtx C) D {
		return a.stepFlow(gtx, w, "flow", flow.Steps, "", nil, d.picked, nil, func(i int) { d.picked = i })
	})
	if d.picked >= 0 {
		rows = append(rows, func(gtx C) D {
			return a.stepDetail(gtx, w, &d.detail, stepCtx{steps: flow.Steps, index: d.picked})
		})
	} else if len(flow.Steps) > 0 {
		rows = append(rows, func(gtx C) D { return u.Text(gtx, "Choose a step to read what it is told.", "--fg-muted", 12) })
	}
	return d.list.Layout(gtx, len(rows), func(gtx C, i int) D {
		return layout.Inset{Left: 16, Right: 16, Top: 6, Bottom: 6}.Layout(gtx, rows[i])
	})
}
