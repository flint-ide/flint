// Command views draws Flint's declarative extension views (tree, list, table, form, chart,
// message) from JSON fixtures with Fyne widgets.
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
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"flint/spikes/fyne/platform/ext"
	"flint/spikes/fyne/platform/fixtures"
)

var names = []string{"tree-stats", "tree-docker", "list", "message", "table", "form", "chart-line", "chart-bar", "chart-area"}

func main() {
	only := flag.String("view", "", "one fixture name; default all as tabs")
	th := flag.String("theme", "dark", "dark or light")
	w := flag.Float64("w", 900, "window width")
	h := flag.Float64("h", 640, "window height")
	flag.Parse()

	a := app.New()
	colors := ext.Dark
	if *th == "light" {
		colors = ext.Light
	}
	ft := &ext.FlintTheme{Base: theme.DefaultTheme(), Colors: colors}
	a.Settings().SetTheme(ft)
	win := a.NewWindow("Flint extension views (Fyne prototype)")

	logLabel := widget.NewLabel("events: (right-click rows, expand nodes, press buttons)")
	logf := func(f string, args ...any) {
		fyne.Do(func() { logLabel.SetText("event: " + fmt.Sprintf(f, args...)) })
	}
	build := func(name string) fyne.CanvasObject {
		b, err := fixtures.FS.ReadFile(name + ".json")
		if err != nil {
			return widget.NewLabel(err.Error())
		}
		host := ext.Host{
			Action:  func(item, action string) { logf("view/action item=%q action=%q", item, action) },
			Command: func(c ext.Command) { logf("command %s %s", c.ID, c.Args) },
			Log:     logf,
			Submit:  fakeSubmit,
		}
		if strings.HasPrefix(name, "tree") {
			var byParent map[string]ext.View
			if err := json.Unmarshal(b, &byParent); err != nil {
				return widget.NewLabel(err.Error())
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
			return widget.NewLabel(err.Error())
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
	var content fyne.CanvasObject
	if *only != "" {
		content = build(*only)
	} else {
		tabs := container.NewAppTabs()
		for _, n := range names {
			tabs.Append(container.NewTabItem(n, build(n)))
		}
		content = tabs
	}
	win.SetContent(container.NewBorder(nil, logLabel, nil, nil, content))
	win.Resize(fyne.NewSize(float32(*w), float32(*h)))
	win.ShowAndRun()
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
