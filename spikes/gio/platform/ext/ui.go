package ext

import (
	"image"
	"image/color"
	"sync"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// Widget is a drawn view model. Layout runs on the UI goroutine every frame.
type Widget interface {
	Layout(gtx C, t *Theme) D
}

var (
	iconMu    sync.Mutex
	iconCache = map[string]*widget.Icon{}
)

// IconFor maps Flint's panel icon names (protocol.md, contributes.panels) to Material Design
// icons (golang.org/x/exp/shiny/materialdesign/icons). The bool says whether the icon is a
// faithful match: branch, fork and helm have none, terminal has only ActionCode.
func IconFor(name string) (*widget.Icon, bool) {
	data, exact := []byte(nil), true
	switch name {
	case "files":
		data = icons.ActionDescription
	case "search":
		data = icons.ActionSearch
	case "updown":
		data = icons.NavigationUnfoldMore
	case "database":
		data = icons.DeviceStorage
	case "pencil":
		data = icons.ImageEdit
	case "checkbox":
		data = icons.ToggleCheckBox
	case "ship":
		data = icons.MapsDirectionsBoat
	case "cloud":
		data = icons.FileCloud
	case "sum":
		data = icons.EditorFunctions
	case "puzzle":
		data = icons.ActionExtension
	case "terminal":
		data, exact = icons.ActionCode, false
	case "helm":
		data, exact = icons.ActionSettings, false
	case "branch", "fork":
		data, exact = icons.CommunicationCallMerge, false // no branch/fork glyph in the set
	default:
		data, exact = icons.ActionExtension, false // unknown names show "puzzle" in Flint
	}
	iconMu.Lock()
	defer iconMu.Unlock()
	ic, ok := iconCache[name]
	if !ok {
		ic, _ = widget.NewIcon(data)
		iconCache[name] = ic
	}
	return ic, exact
}

func fill(gtx C, col color.NRGBA, r image.Rectangle) {
	paint.FillShape(gtx.Ops, col, clip.Rect(r).Op())
}

func fillRR(gtx C, col color.NRGBA, r image.Rectangle, radius int) {
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(r, radius).Op(gtx.Ops))
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = uint8(uint32(c.A) * uint32(a) / 255)
	return c
}

func lbl(t *Theme, s string, col color.NRGBA) material.LabelStyle {
	l := material.Body2(t.Theme, s)
	l.Color = col
	return l
}

func dp(v float32) unit.Dp { return unit.Dp(v) }

func hline(gtx C, col color.NRGBA) D {
	h := gtx.Dp(1)
	fill(gtx, col, image.Rect(0, 0, gtx.Constraints.Max.X, h))
	return D{Size: image.Pt(gtx.Constraints.Max.X, h)}
}

// NewMessage draws {kind: message, text, actions}: text with buttons (item is "" in view/action).
type Message struct {
	v    ViewModel
	h    Host
	btns []widget.Clickable
}

// ViewModel is the decoded answer of view/resolve (alias used by the renderers).
type ViewModel = View

func NewMessage(v View, h Host) *Message {
	return &Message{v: v, h: h, btns: make([]widget.Clickable, len(v.Actions))}
}

func (m *Message) Layout(gtx C, t *Theme) D {
	for i := range m.btns {
		for m.btns[i].Clicked(gtx) {
			m.h.Action("", m.v.Actions[i].ID)
		}
	}
	return layout.UniformInset(dp(12)).Layout(gtx, func(gtx C) D {
		kids := []layout.FlexChild{layout.Rigid(func(gtx C) D {
			l := material.Body1(t.Theme, m.v.Text)
			return layout.Inset{Bottom: dp(10)}.Layout(gtx, l.Layout)
		})}
		for i := range m.v.Actions {
			i := i
			kids = append(kids, layout.Rigid(func(gtx C) D {
				b := material.Button(t.Theme, &m.btns[i], m.v.Actions[i].Label)
				return layout.Inset{Bottom: dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.W.Layout(gtx, b.Layout)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}
