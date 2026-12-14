// Command gallery shows the control kit (widgets/controls), the icon set
// (widgets/icons) and the data grid (widgets/grid) in one window, so they can
// be tried and photographed by hand: gallery [-scene name] [-open popup].
//
//	-scene  controls | fields | icons | grid        (default controls)
//	-open   select | menu | tooltip | context       (pre-opens a popup)
//	-light  the light palette
//	-w, -h  window size in dp
//
// The scene can also be changed with the segment at the top. It exists for
// looking at the widgets; the tests don't need a window.
package main

import (
	"flag"
	"fmt"
	"image"
	"os"
	"time"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/widgets/internal/draw"
)

var (
	sceneFlag = flag.String("scene", "controls", "controls | fields | icons | grid")
	openFlag  = flag.String("open", "", "select | menu | tooltip | context")
	lightFlag = flag.Bool("light", false, "use the light palette")
	wFlag     = flag.Int("w", 1400, "window width in dp")
	hFlag     = flag.Int("h", 900, "window height in dp")
)

type (
	C = layout.Context
	D = layout.Dimensions
)

func main() {
	flag.Parse()
	go func() {
		if err := run(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run() error {
	th := theme.Default(!*lightFlag)
	// The theme's families aren't installed here: ask for the embedded Go fonts.
	th.UIFont = []string{"Go"}
	th.MonoFont = []string{"Go Mono"}
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	k := controls.NewKit(th, shaper)

	g := newGallery(*sceneFlag, *openFlag)
	w := new(app.Window)
	w.Option(app.Title("flint control kit"), app.Size(unit.Dp(*wFlag), unit.Dp(*hFlag)))
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			ops.Reset()
			gtx := app.NewContext(&ops, e)
			draw.Fill(gtx, th.Color("--bg-editor"), image.Rectangle{Max: gtx.Constraints.Max})
			g.layout(gtx, k)
			e.Frame(gtx.Ops)
		}
	}
}

// ---- layout helpers ----

// hrow lays widgets out left to right with gap dp between, aligned at the start.
func hrow(gtx C, gap int, ws ...layout.Widget) D {
	return hrowAlign(gtx, layout.Start, gap, ws...)
}

func hrowAlign(gtx C, a layout.Alignment, gap int, ws ...layout.Widget) D {
	children := make([]layout.FlexChild, 0, 2*len(ws))
	for i, w := range ws {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(gap)}.Layout))
		}
		children = append(children, layout.Rigid(w))
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: a}.Layout(gtx, children...)
}

func vcol(gtx C, gap int, ws ...layout.Widget) D {
	children := make([]layout.FlexChild, 0, 2*len(ws))
	for i, w := range ws {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Height: unit.Dp(gap)}.Layout))
		}
		children = append(children, layout.Rigid(w))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// heading draws a section title.
func heading(k *controls.Kit, s string) layout.Widget {
	return func(gtx C) D {
		return k.Text(gtx, s, controls.TextStyle{Size: 11, Color: k.C("--fg-muted"), Weight: 600})
	}
}

func inset(l, t, r, b int, w layout.Widget) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Left: unit.Dp(l), Top: unit.Dp(t), Right: unit.Dp(r), Bottom: unit.Dp(b)}.Layout(gtx, w)
	}
}

// fixedW gives w exactly width dp.
func fixedW(width int, w layout.Widget) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Max.X = gtx.Dp(unit.Dp(width))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return w(gtx)
	}
}

func now() time.Time { return time.Now() }
