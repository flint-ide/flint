package workflows

import (
	"image"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	fw "flint/internal/features/workflows"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/workflows/cards"
)

func filesOpen(path string) files.OpenFileRequest { return files.OpenFileRequest{Path: path} }

// kindTile is a step kind's icon on a tile (KindTile).
func (a *Area) kindTile(gtx C, kind string, size unit.Dp) D {
	u := a.u
	s := gtx.Dp(size)
	shell.FillRRect(gtx, u.K.C("--bg-hover"), image.Rect(0, 0, s, s), gtx.Dp(4))
	inner := size * 6 / 10
	off := (s - gtx.Dp(inner)) / 2
	st := pushOffset(gtx, image.Pt(off, off))
	u.K.Icon(gtx, KindIcon(kind), inner, u.K.C("--fg-muted"))
	st.Pop()
	return D{Size: image.Pt(s, s)}
}

// kindSummary is a workflow's shape: a small tile per step (at most 10).
func (a *Area) kindSummary(gtx C, w widgets, key string, steps []fw.StepView) D {
	if len(steps) == 0 {
		return D{}
	}
	shown := steps
	if len(steps) > 10 {
		shown = steps[:9]
	}
	var lines []string
	for i, s := range steps {
		lines = append(lines, strconv.Itoa(i+1)+". "+s.Title+" ("+StepKindLabel(s.Kind)+")")
	}
	return a.u.Tip(gtx, w.tip.Get(key), strings.Join(lines, "\n"), func(gtx C) D {
		var ws []layout.Widget
		for _, s := range shown {
			ws = append(ws, func(gtx C) D { return a.kindTile(gtx, s.Kind, 18) })
		}
		if rest := len(steps) - len(shown); rest > 0 {
			ws = append(ws, func(gtx C) D { return a.u.Text(gtx, "+"+strconv.Itoa(rest), "--fg-muted", 11) })
		}
		return cards.Row(gtx, 2, ws...)
	})
}

// historyStrip is a workflow's last runs, oldest left (StatusTracker).
func (a *Area) historyStrip(gtx C, w widgets, key string, items []HistoryItem) D {
	if len(items) == 0 {
		return D{}
	}
	var lines []string
	for _, it := range items {
		lines = append(lines, it.Title)
	}
	return a.u.Tip(gtx, w.tip.Get(key), strings.Join(lines, "\n"), func(gtx C) D {
		sz, gap := gtx.Dp(6), gtx.Dp(2)
		for i, it := range items {
			x := i * (sz + gap)
			shell.FillRRect(gtx, a.u.K.C(historyColor(it.State)), image.Rect(x, gtx.Dp(4), x+sz, gtx.Dp(4)+sz*2), gtx.Dp(1))
		}
		return D{Size: image.Pt(len(items)*(sz+gap)-gap, gtx.Dp(4)+sz*2)}
	})
}

func historyColor(state string) string {
	switch state {
	case "ok":
		return "--ok"
	case "failed":
		return "--danger"
	case "warn":
		return "--warn"
	case "running":
		return "--info"
	}
	return "--fg-faint"
}

func pushOffset(gtx C, p image.Point) op.TransformStack { return op.Offset(p).Push(gtx.Ops) }
