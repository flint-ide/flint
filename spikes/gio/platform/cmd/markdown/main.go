// Command markdown renders a Markdown fixture with gioui.org/x/markdown (goldmark -> richtext spans).
//
//	go run ./cmd/markdown [-file fixtures/markdown.md] [-theme dark|light]
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"gioui.org/x/markdown"
	"gioui.org/x/richtext"

	"flint/spikes/gio/platform/ext"
)

func main() {
	file := flag.String("file", "fixtures/markdown.md", "Markdown file")
	th := flag.String("theme", "dark", "dark or light")
	flag.Parse()
	b, err := os.ReadFile(*file)
	if err != nil {
		panic(err)
	}
	img, _ := filepath.Abs(filepath.Join(filepath.Dir(*file), "sample.png"))
	src := strings.ReplaceAll(string(b), "{{img}}", img)
	go func() {
		w := new(app.Window)
		w.Option(app.Title("x/markdown"), app.Size(unit.Dp(760), unit.Dp(1000)))
		base := material.NewTheme()
		shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
		base.Shaper = shaper
		colors := ext.Dark
		if *th == "light" {
			colors = ext.Light
		}
		t := ext.NewTheme(base, colors)
		r := markdown.NewRenderer()
		r.Config.DefaultFont = font.Font{}
		r.Config.MonospaceFont = font.Font{Typeface: "Go Mono"}
		r.Config.DefaultSize = 14
		r.Config.DefaultColor = t.C("--fg")
		r.Config.InteractiveColor = t.C("--accent")
		spans, err := r.Render([]byte(src))
		if err != nil {
			panic(err)
		}
		fmt.Println("spans:", len(spans))
		var (
			ops   op.Ops
			state richtext.InteractiveText
			list  widget.List
		)
		list.Axis = layout.Vertical
		for {
			switch e := w.Event().(type) {
			case app.DestroyEvent:
				os.Exit(0)
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				paint.FillShape(gtx.Ops, t.C("--bg-editor"), clip.Rect{Max: gtx.Constraints.Max}.Op())
				for {
					span, ev, ok := state.Update(gtx)
					if !ok {
						break
					}
					if ev.Type == richtext.Click {
						c, _ := span.Content()
						fmt.Println("link clicked:", span.Get(markdown.MetadataURL), c)
					}
				}
				material.List(t.Theme, &list).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
					return layout.UniformInset(12).Layout(gtx, richtext.Text(&state, shaper, spans...).Layout)
				})
				e.Frame(gtx.Ops)
			}
		}
	}()
	app.Main()
}
