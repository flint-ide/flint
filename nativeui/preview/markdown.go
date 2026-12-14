package preview

import (
	"image"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"flint/nativeui/editor"
	"flint/nativeui/markdown"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// modes are the switch's options (FileView.tsx MD_MODES).
var modes = []controls.SegmentOption{
	{Value: string(markdown.ModeEditor), Label: "Editor"},
	{Value: string(markdown.ModeSplit), Label: "Split"},
	{Value: string(markdown.ModePreview), Label: "Preview"},
}

// mdTab is the Markdown part of a file tab: the mode switch at the top
// right, the editor (kept in Preview mode, so undo and cursors survive:
// it is just not drawn) and the rendering.
type mdTab struct {
	a    *Area
	path string
	ed   *editor.Editor
	edit layout.Widget
	view *markdown.View
	seg  controls.Segment

	pulled bool        // the view has the editor's text (it is pulled when shown)
	timer  *time.Timer // the debounced pull after typing
	top    int         // the editor's top line the view was last scrolled to
	gen    int         // bumps with every pull
	topGen int
}

// pull gives the view the editor's text.
func (t *mdTab) pull() {
	t.view.SetSource(t.ed.Text())
	t.pulled = true
	t.gen++
}

// edited: the text reaches the preview once typing pauses, and only while
// the preview is shown (FileView.tsx onDocChange).
func (t *mdTab) edited() {
	if t.a.store.Mode(t.path) == markdown.ModeEditor {
		t.pulled = false
		return
	}
	t.stop()
	t.timer = time.AfterFunc(PreviewDelay, func() {
		t.a.s.Post(func() {
			if t.a.md[t.path] == t {
				t.pull()
				t.a.s.Invalidate()
			}
		})
	})
}

func (t *mdTab) stop() {
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

// TopLine is the editor's first visible line, 1-based (the split mode's
// lineBlockAtHeight(scrollTop)).
func TopLine(ed *editor.Editor) int {
	lh := ed.LineHeight()
	if lh <= 0 {
		return 1
	}
	return lineOfRow(int(ed.ScrollY()/lh), ed.Folds()) + 1
}

// lineOfRow is the 0-based line drawn at visual row row, with the folds
// given as (first, last) line pairs whose lines first+1..last are hidden.
func lineOfRow(row int, folds [][2]int) int {
	l := row
	for _, f := range folds {
		if f[0] < l {
			l += f[1] - f[0]
		} else {
			break
		}
	}
	return l
}

func (t *mdTab) Layout(gtx C) D {
	a := t.a
	mode := a.store.Mode(t.path)
	t.seg.Value = string(mode)
	if mode != markdown.ModeEditor && !t.pulled {
		t.pull()
	}
	size := gtx.Constraints.Max
	gtx.Constraints.Min = size
	preview := func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return t.view.Layout(gtx, a.s.Theme, a.s.UIShaper)
	}
	switch mode {
	case markdown.ModeSplit:
		if top := TopLine(t.ed); top != t.top || t.gen != t.topGen {
			t.top, t.topGen = top, t.gen
			t.view.ScrollToSourceLine(top)
		}
		layout.Flex{}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { gtx.Constraints.Min = gtx.Constraints.Max; return t.edit(gtx) }),
			layout.Rigid(func(gtx C) D {
				w := gtx.Dp(1)
				shell.Fill(gtx, a.s.Color("--border"), image.Rect(0, 0, w, gtx.Constraints.Max.Y))
				return D{Size: image.Pt(w, gtx.Constraints.Max.Y)}
			}),
			layout.Flexed(1, preview),
		)
	case markdown.ModePreview:
		preview(gtx)
	default:
		t.edit(gtx)
	}
	// The switch floats at the top right (.md-modes: top 6, right 14).
	m := shell.Record(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return t.seg.Layout(gtx, a.kit, controls.SegmentProps{Options: modes, Size: controls.SegXS})
	})
	off := op.Offset(image.Pt(size.X-m.Dims.Size.X-gtx.Dp(14), gtx.Dp(6))).Push(gtx.Ops)
	m.Call.Add(gtx.Ops)
	off.Pop()
	if t.seg.Changed() {
		a.SetMode(t.path, markdown.Mode(t.seg.Value)) // drawn at the next frame
	}
	return D{Size: size}
}
