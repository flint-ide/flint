package shell

import (
	"image"
	"sync"

	"gioui.org/layout"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"

	"flint/nativeui/extviews"
)

// Icon names are the web UI's (frontend/src/components/ui/icons.ts): panels,
// tab kinds and extensions name icons by these strings. They are drawn with
// Material Design icons (extviews.IconFor, which maps the names extensions
// may use); the three names only Flint's own panels use are mapped here.
// Not every glyph is a faithful match (see extviews.IconFor).

var (
	ownIconMu sync.Mutex
	ownIcons  = map[string]*widget.Icon{}
)

// IconFor returns the icon for a name; an unknown name gets "puzzle", as in
// the web UI's panels.
func IconFor(name string) *widget.Icon {
	var data []byte
	switch name {
	case "board":
		data = icons.ActionDashboard
	case "workflow":
		data = icons.HardwareDeviceHub
	case "agents":
		data = icons.ImageFlare
	default:
		if ic, _, ok := extviews.IconFor(name); ok && ic != nil {
			return ic
		}
		ic, _, _ := extviews.IconFor("puzzle")
		return ic
	}
	ownIconMu.Lock()
	defer ownIconMu.Unlock()
	if ic := ownIcons[name]; ic != nil {
		return ic
	}
	ic, err := widget.NewIcon(data)
	if err != nil {
		return nil
	}
	ownIcons[name] = ic
	return ic
}

// DrawIcon draws a named icon size dp wide in a theme colour.
func (s *Shell) DrawIcon(gtx C, name string, size float32, colorVar string) D {
	ic := IconFor(name)
	px := gtx.Dp(dp(size))
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	if ic == nil {
		return D{Size: gtx.Constraints.Min}
	}
	return ic.Layout(gtx, s.Color(colorVar))
}
