// Command a11y opens a Gio window with the widgets an IDE needs (button, check box, editor,
// list) all carrying Gio's semantic ops, for probing with AT-SPI (tools/atspi.sh).
package main

import (
	"os"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func main() {
	go func() {
		w := new(app.Window)
		w.Option(app.Title("a11y probe"))
		th := material.NewTheme()
		th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
		var (
			ops  op.Ops
			btn  widget.Clickable
			chk  widget.Bool
			ed   widget.Editor
			list widget.List
		)
		list.Axis = layout.Vertical
		ed.SetText("package main\n\nfunc main() {}\n")
		for {
			switch e := w.Event().(type) {
			case app.DestroyEvent:
				os.Exit(0)
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(material.Button(th, &btn, "Run tests").Layout),
					layout.Rigid(material.CheckBox(th, &chk, "Notify watchers").Layout),
					layout.Rigid(material.Editor(th, &ed, "editor").Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return material.List(th, &list).Layout(gtx, 50, func(gtx layout.Context, i int) layout.Dimensions {
							return material.Body1(th, "list item").Layout(gtx)
						})
					}),
				)
				e.Frame(gtx.Ops)
			}
		}
	}()
	app.Main()
}
