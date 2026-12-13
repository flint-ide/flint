// Command views draws Flint's declarative extension views (tree, list, table, form, chart,
// message) from JSON fixtures with Gio.
//
//	go run ./cmd/views [-view name] [-theme dark|light] [-w 900 -h 640]
//
// Names: tree-stats tree-docker list message table form chart-line chart-bar chart-area.
// Without -view every view is a tab.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"os"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/spikes/gio/platform/ext"
	"flint/spikes/gio/platform/fixtures"
)

var names = []string{"tree-stats", "tree-docker", "list", "message", "table", "form", "chart-line", "chart-bar", "chart-area"}

func main() {
	only := flag.String("view", "", "one fixture name; default all as tabs")
	th := flag.String("theme", "dark", "dark or light")
	w := flag.Float64("w", 900, "window width")
	h := flag.Float64("h", 640, "window height")
	flag.Parse()
	go func() {
		win := new(app.Window)
		win.Option(app.Title("Flint extension views (Gio prototype)"), app.Size(unit.Dp(*w), unit.Dp(*h)))
		if err := loop(win, *only, *th); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(0)
	}()
	app.Main()
}

func loop(win *app.Window, only, themeName string) error {
	base := material.NewTheme()
	base.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	colors := ext.Dark
	if themeName == "light" {
		colors = ext.Light
	}
	th := ext.NewTheme(base, colors)

	var mu sync.Mutex
	logLine := "events: (right-click rows, expand nodes, press buttons)"
	logf := func(f string, args ...any) {
		mu.Lock()
		logLine = "event: " + fmt.Sprintf(f, args...)
		mu.Unlock()
		win.Invalidate()
	}
	build := func(name string) ext.Widget {
		b, err := fixtures.FS.ReadFile(name + ".json")
		if err != nil {
			return ext.NewMessage(ext.View{Text: err.Error()}, ext.Host{})
		}
		host := ext.Host{
			Action:     func(item, action string) { logf("view/action item=%q action=%q", item, action) },
			Command:    func(c ext.Command) { logf("command %s %s", c.ID, c.Args) },
			Log:        logf,
			Submit:     fakeSubmit,
			Invalidate: win.Invalidate,
		}
		if strings.HasPrefix(name, "tree") {
			var byParent map[string]ext.View
			if err := json.Unmarshal(b, &byParent); err != nil {
				return ext.NewMessage(ext.View{Text: err.Error()}, host)
			}
			host.Resolve = func(parent string) ext.View {
				logf("view/resolve parent=%q", parent)
				time.Sleep(150 * time.Millisecond) // the extension takes a moment
				return byParent[parent]
			}
			return ext.NewTree(byParent[""], host)
		}
		v, err := ext.Decode(b)
		if err != nil {
			return ext.NewMessage(ext.View{Text: err.Error()}, host)
		}
		switch v.Kind {
		case "list":
			return ext.NewList(v, host)
		case "table":
			return ext.NewTable(v, host)
		case "form":
			return ext.NewForm(v, host)
		case "chart":
			return ext.NewChart(v, host)
		case "message":
			return ext.NewMessage(v, host)
		}
		return ext.NewMessage(ext.View{Text: "kind " + v.Kind + " is not drawn"}, host)
	}
	shown := names
	if only != "" {
		shown = []string{only}
	}
	views := make([]ext.Widget, len(shown))
	for i, n := range shown {
		views[i] = build(n)
	}
	tabs := make([]widget.Clickable, len(shown))
	cur := 0
	var ops op.Ops
	for {
		switch e := win.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			for i := range tabs {
				for tabs[i].Clicked(gtx) {
					cur = i
				}
			}
			paintBg(gtx, th)
			mu.Lock()
			line := logLine
			mu.Unlock()
			layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx ext.C) ext.D {
					if len(shown) == 1 {
						return ext.D{}
					}
					var kids []layout.FlexChild
					for i, n := range shown {
						i, n := i, n
						kids = append(kids, layout.Rigid(func(gtx ext.C) ext.D {
							b := material.Button(th.Theme, &tabs[i], n)
							if i != cur {
								b.Background = th.C("--bg-raised")
								b.Color = th.C("--fg")
							}
							b.TextSize = 12
							return layout.UniformInset(2).Layout(gtx, b.Layout)
						}))
					}
					return layout.Flex{}.Layout(gtx, kids...)
				}),
				layout.Flexed(1, func(gtx ext.C) ext.D {
					return views[cur].Layout(gtx, th)
				}),
				layout.Rigid(func(gtx ext.C) ext.D {
					return layout.UniformInset(6).Layout(gtx, material.Caption(th.Theme, line).Layout)
				}),
			)
			e.Frame(gtx.Ops)
		}
	}
}

func paintBg(gtx ext.C, th *ext.Theme) {
	paint.FillShape(gtx.Ops, th.C("--bg-editor"), clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Op())
}

// fakeSubmit plays the extension's form/submit.
func fakeSubmit(v map[string]any) ext.SubmitResult {
	time.Sleep(100 * time.Millisecond)
	if s, _ := v["comment"].(string); strings.Contains(s, "@bob") {
		return ext.SubmitResult{Errors: map[string]string{"comment": "mentions a user who can't see this issue"}, Error: "The issue is locked."}
	}
	b, _ := json.Marshal(v)
	return ext.SubmitResult{Message: "Sent " + string(b)}
}
