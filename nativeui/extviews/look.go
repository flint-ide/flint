package extviews

import (
	"image"
	"image/color"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"

	"flint/nativeui/hand"
	"flint/nativeui/theme"
)

type (
	// C is Gio's layout context, shortened.
	C = layout.Context
	// D is Gio's layout dimensions, shortened.
	D = layout.Dimensions
)

// Look is what the widgets draw with: Flint's theme variables and a Gio
// material theme (for its text shaper and stock widgets) built from them.
// Colours are only ever read from the theme by variable name.
type Look struct {
	// Theme is the resolved palette.
	Theme *theme.Theme
	// Mat is the material theme the stock widgets are made from.
	Mat *material.Theme
}

// defaultTextSize is used when the theme sets none.
const defaultTextSize = 13

// NewLook makes a Look for a theme. shaper shapes all the text and must be
// the one of the window the widgets are drawn in (Gio: one text.Shaper per
// window).
func NewLook(t *theme.Theme, shaper *text.Shaper) *Look {
	m := material.NewTheme()
	m.Shaper = shaper
	m.Palette = material.Palette{
		Bg:         t.Color("--bg-editor"),
		Fg:         t.Color("--fg"),
		ContrastBg: t.Color("--accent"),
		ContrastFg: t.Color("--accent-fg"),
	}
	m.TextSize = unit.Sp(defaultTextSize)
	if t.UISize > 0 {
		m.TextSize = unit.Sp(t.UISize)
	}
	if len(t.UIFont) > 0 {
		quoted := make([]string, len(t.UIFont))
		for i, f := range t.UIFont {
			quoted[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(f) + `"`
		}
		m.Face = font.Typeface(strings.Join(quoted, ", "))
	}
	return &Look{Theme: t, Mat: m}
}

// C returns a theme variable's colour ("--fg").
func (l *Look) C(name string) color.NRGBA { return l.Theme.Color(name) }

// Severity is the colour of a badge's severity: info, ok, warning or error
// ("" is neutral).
func (l *Look) Severity(s string) color.NRGBA {
	switch s {
	case "ok":
		return l.C("--ok")
	case "warning":
		return l.C("--warn")
	case "error":
		return l.C("--danger")
	case "info":
		return l.C("--info")
	}
	return l.C("--fg-muted")
}

// PillBackground is the theme variable behind a badge of a severity
// (style.css .ext-badge.*).
func PillBackground(severity string) string {
	switch severity {
	case "ok":
		return "--ok-bg"
	case "info":
		return "--info-bg"
	case "error":
		return "--danger-bg"
	}
	return "--bg-active"
}

// seriesVars are the theme variables of a chart's series, in order
// (frontend/src/style.css, .ext-chart .s0 … .s9).
var seriesVars = [...]string{"--accent", "--ok", "--warn", "--danger", "--info", "--syn-keyword", "--syn-string", "--syn-number", "--syn-type", "--syn-function"}

// SeriesColor gives chart series their colours from the theme, in order.
func (l *Look) SeriesColor(i int) color.NRGBA { return l.C(seriesVars[i%len(seriesVars)]) }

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

func dp(v float32) unit.Dp { return unit.Dp(v) }

// label is body text in a theme colour.
func (l *Look) label(s string, col string) material.LabelStyle {
	lb := material.Label(l.Mat, l.Mat.TextSize, s)
	lb.Color = l.C(col)
	return lb
}

// caption is small text in a theme colour.
func (l *Look) caption(s string, col string) material.LabelStyle {
	lb := material.Label(l.Mat, l.Mat.TextSize*0.85, s)
	lb.Color = l.C(col)
	return lb
}

// button is a material button with the hand cursor over it.
type button struct{ material.ButtonStyle }

// Layout lays out the button (hand.Over).
func (b button) Layout(gtx C) D { return hand.Over(gtx, b.ButtonStyle.Layout) }

// button is a quiet button (the web UI's "ghost" variant).
func (l *Look) button(c *widget.Clickable, s string) button {
	b := material.Button(l.Mat, c, s)
	b.Background = l.C("--bg-raised")
	b.Color = l.C("--fg")
	b.TextSize = l.Mat.TextSize
	b.Inset = layout.Inset{Top: 5, Bottom: 5, Left: 10, Right: 10}
	return button{b}
}

// primary is the form's submit button.
func (l *Look) primary(c *widget.Clickable, s string) button {
	b := l.button(c, s)
	b.Background = l.C("--accent")
	b.Color = l.C("--accent-fg")
	return b
}

var (
	iconMu    sync.Mutex
	iconCache = map[string]*widget.Icon{}
)

// IconFor maps the icon names of protocol.md (contributes.panels: files,
// search, branch, fork, updown, database, pencil, checkbox, ship, cloud, helm,
// terminal, sum, puzzle and, since contract 2, dot, star, plus, alert,
// sparkles) to Material Design icons
// (golang.org/x/exp/shiny/materialdesign/icons). exact says whether the glyph
// is a faithful match: branch, fork, helm, terminal and sparkles have none in
// that set (phase-0 report, spikes/gio/platform/REPORT.md, "What is not
// faithful"). ok
// is false for a name that is not in the set: a panel then shows "puzzle" and
// an item no icon (protocol.md, "icon").
//
// TODO: the web UI also knows board, workflow and agents (frontend/src/
// components/ui/icons.ts) for Flint's own panels; extensions can't name them
// by protocol.md, so they are not mapped.
func IconFor(name string) (ic *widget.Icon, exact, ok bool) {
	var data []byte
	exact, ok = true, true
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
	case "dot":
		data = icons.AVFiberManualRecord
	case "star":
		data = icons.ToggleStar
	case "plus":
		data = icons.ContentAdd
	case "alert":
		data = icons.AlertWarning
	case "sparkles":
		data, exact = icons.ImageFlare, false
	case "terminal":
		data, exact = icons.ActionCode, false
	case "helm":
		data, exact = icons.ActionSettings, false
	case "branch", "fork":
		data, exact = icons.CommunicationCallMerge, false
	default:
		data, exact, ok = icons.ActionExtension, false, false
		name = "puzzle?"
	}
	iconMu.Lock()
	defer iconMu.Unlock()
	ic = iconCache[name]
	if ic == nil {
		ic, _ = widget.NewIcon(data)
		iconCache[name] = ic
	}
	return ic, exact, ok
}

// pill draws text as a rounded badge in a severity's colour (.ext-badge: the
// text in the severity's colour on --info-bg, --ok-bg or --danger-bg; a
// warning and "" keep --bg-active, "" with muted text). Table badge cells and
// tree badges both use it.
func (l *Look) pill(gtx C, txt, severity string) D {
	fg := l.Severity(severity)
	bg := l.C(PillBackground(severity))
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx C) D {
			fillRR(gtx, bg, image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(8))
			return D{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx C) D {
			return layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
				lb := l.caption(txt, "--fg-muted")
				lb.Color = fg
				lb.MaxLines = 1
				lb.Truncator = "…"
				return lb.Layout(gtx)
			})
		}),
	)
}
