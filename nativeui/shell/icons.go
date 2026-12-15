package shell

import (
	"image"
	"sync"

	"image/color"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	mdicons "golang.org/x/exp/shiny/materialdesign/icons"

	"flint/nativeui/extviews"
	"flint/nativeui/widgets/fileicons"
	"flint/nativeui/widgets/icons"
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
		data = mdicons.ActionDashboard
	case "workflow":
		data = mdicons.HardwareDeviceHub
	case "agents":
		data = mdicons.ImageFlare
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

// DrawIcon draws a named icon size dp wide in a theme colour: the web UI's
// Lucide icon of that name (widgets/icons) when there is one, else IconFor's.
func (s *Shell) DrawIcon(gtx C, name string, size float32, colorVar string) D {
	return drawIcon(gtx, name, gtx.Dp(dp(size)), s.Color(colorVar))
}

func drawIcon(gtx C, name string, px int, c color.NRGBA) D {
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	if lic, ok := icons.Get(name); ok {
		return lic.Layout(gtx, icons.Style{Size: unit.Dp(float32(px) / gtx.Metric.PxPerDp), Color: c})
	}
	ic := IconFor(name)
	if ic == nil {
		return D{Size: gtx.Constraints.Min}
	}
	return ic.Layout(gtx, c)
}

// fileIconStyle is the theme's style for package fileicons.
func (s *Shell) fileIconStyle(size float32) fileicons.Style {
	return fileicons.Style{Size: dp(size), Dark: s.Theme.Dark, Muted: s.Color("--fg-muted"), Shaper: s.UIShaper}
}

// FileIcon draws the web UI's 16 dp icon of a file or folder name
// (FileIcon.tsx: a language badge on a page, a tinted folder, open or
// closed).
func (s *Shell) FileIcon(gtx C, name string, isDir, open bool) D {
	if isDir {
		return fileicons.Folder(gtx, s.fileIconStyle(16), name, open)
	}
	return fileicons.File(gtx, s.fileIconStyle(16), name)
}

// KindIcon draws the web UI's 16 dp icon of a tab that isn't a file
// (TabKindIcon: terminal, chat, run, debug, diff, history, settings, …).
func (s *Shell) KindIcon(gtx C, kind string) D {
	return fileicons.Kind(gtx, s.fileIconStyle(16), kind)
}

// ToolDraw is a BarItem.Draw of the run toolbar's icons (fileicons.Tool:
// play, rerun, stop, debug, caret).
func (s *Shell) ToolDraw(name string) func(gtx C, px int, col color.NRGBA) D {
	return func(gtx C, px int, col color.NRGBA) D {
		return fileicons.Tool(gtx, s.fileIconStyle(float32(px)/gtx.Metric.PxPerDp), name, col)
	}
}

// KindDraw is a BarItem.Draw of a tab kind's icon (fileicons.Kind:
// terminal, chat, run, …).
func (s *Shell) KindDraw(kind string) func(gtx C, px int, col color.NRGBA) D {
	return func(gtx C, px int, col color.NRGBA) D {
		return fileicons.Kind(gtx, s.fileIconStyle(float32(px)/gtx.Metric.PxPerDp), kind)
	}
}

// FolderDraw is a BarItem.Draw of the folder icon of name() (the title
// bar's project widget).
func (s *Shell) FolderDraw(name func() string) func(gtx C, px int, col color.NRGBA) D {
	return func(gtx C, px int, col color.NRGBA) D {
		return fileicons.Folder(gtx, s.fileIconStyle(float32(px)/gtx.Metric.PxPerDp), name(), false)
	}
}
