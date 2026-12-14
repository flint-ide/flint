// Command demo runs an installed-from-folder extension through Flint's real
// extension host (internal/extensions/host) and draws its declarative panels
// and tab views with package extviews:
//
//	demo <extension folder> [project folder]
//
// The extension folder must already contain its built program (run.command).
// It is installed into a temporary config folder, removed on exit. The
// project folder (default: the current directory) is the one trusted root
// the extension sees. It exists to look at the views by hand.
//
// Panels are drawn on the left. Tab views are drawn on the right as tabs: one
// per tab view with the key "demo" (unless DEMO_NO_TABS is set) and one for
// every window/openTab the extension sends. A tab's title is the one its view
// model gives (Panel.Title) and a form with unsaved changes shows a dot
// (Panel.Dirty).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"log"
	"os"
	"path/filepath"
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

	"flint/internal/extensions/host"
	"flint/internal/extensions/manifest"
	"flint/internal/extensions/sandbox"
	"flint/nativeui/extviews"
	"flint/nativeui/theme"
	"flint/nativeui/widgets/split"
)

// demoApp is the Flint side: one trusted project, everything enabled,
// events logged; window/openTab and view/refresh are passed on to the window.
type demoApp struct {
	root   string
	events chan any // host.OpenTabEvent, host.RefreshEvent
	wake   func()
}

func (a *demoApp) Roots() []string                        { return []string{a.root} }
func (a *demoApp) Trusted(string) bool                    { return true }
func (a *demoApp) OpenURL(string) error                   { return nil }
func (a *demoApp) Confirm(string, string, string) bool    { return true } // running the demo is the consent
func (a *demoApp) Choose(string, string, []string) string { return "" }
func (a *demoApp) Enabled(string) bool                    { return true }
func (a *demoApp) SetEnabled(string, bool) bool           { return true }
func (a *demoApp) Settings(string) json.RawMessage        { return nil }
func (a *demoApp) Version() string                        { return "nativeui-demo" }
func (a *demoApp) Emit(event string, data ...any) {
	log.Printf("event %s", event)
	if (event != host.EventOpenTab && event != host.EventRefresh) || len(data) == 0 {
		return
	}
	select {
	case a.events <- data[0]:
		a.wake()
	default:
	}
}

// boundHost adapts host.Host to extviews.Host for one extension.
type boundHost struct {
	h  *host.Host
	id string
}

func (b boundHost) ResolveView(ctx context.Context, view, key string, data json.RawMessage, parent string) (extviews.View, error) {
	return b.h.ResolveView(ctx, b.id, view, key, data, parent)
}
func (b boundHost) ViewAction(ctx context.Context, view, key, item, action string) error {
	return b.h.ViewAction(ctx, b.id, view, key, item, action)
}
func (b boundHost) ViewControl(ctx context.Context, view, key, control, value string) error {
	return b.h.ViewControl(ctx, b.id, view, key, control, value)
}
func (b boundHost) Execute(ctx context.Context, command string, args json.RawMessage) error {
	return b.h.Execute(ctx, b.id, command, args)
}
func (b boundHost) SubmitForm(ctx context.Context, view, key string, values map[string]any) (extviews.FormResult, error) {
	raw, err := json.Marshal(values)
	if err != nil {
		return extviews.FormResult{}, err
	}
	return b.h.SubmitForm(ctx, b.id, view, key, raw)
}
func (b boundHost) SetViewVisible(view, key string, visible bool) error {
	return b.h.SetViewVisible(b.id, view, key, visible)
}

func main() {
	sandbox.Main() // the extensions' sandbox launcher is this program
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: demo <extension folder> [project folder]")
		os.Exit(2)
	}
	project, _ := os.Getwd()
	if len(os.Args) > 2 {
		project, _ = filepath.Abs(os.Args[2])
	}
	go func() {
		if err := run(os.Args[1], project); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

// tab is an open tab view.
type tab struct {
	ev    host.OpenTabEvent
	p     *extviews.Panel
	click widget.Clickable
}

func run(extDir, project string) error {
	m, err := manifest.Load(extDir)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "nativeui-extviews-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	w := new(app.Window)
	w.Option(app.Title("Extension views (native UI demo): "+m.Name), app.Size(unit.Dp(1300), unit.Dp(820)))
	da := &demoApp{root: project, events: make(chan any, 64), wake: w.Invalidate}
	h := host.New(host.Options{Dir: filepath.Join(tmp, "extensions"), App: da, StopTimeout: 2 * time.Second})
	defer h.Close()
	if _, err := h.Install(extDir); err != nil {
		return err
	}
	bh := boundHost{h, m.ID}
	opts := extviews.Options{Invalidate: w.Invalidate}

	var panels []*extviews.Panel
	for _, p := range m.Contributes.Panels {
		panels = append(panels, extviews.NewPanel(bh, extviews.Spec{Ext: m.ID, View: p.ID, Title: p.Title, Kind: p.View}, opts))
	}
	var tabs []*tab
	active := -1
	openTab := func(ev host.OpenTabEvent) {
		for i, t := range tabs {
			if t.ev.View == ev.View && t.ev.Key == ev.Key {
				active = i
				return
			}
		}
		tv, ok := m.TabView(ev.View)
		if !ok {
			return
		}
		p := extviews.NewPanel(bh, extviews.Spec{Ext: m.ID, View: ev.View, Title: ev.Title, Kind: tv.View, Key: ev.Key, Data: ev.Data}, opts)
		tabs = append(tabs, &tab{ev: ev, p: p})
		active = len(tabs) - 1
	}
	if os.Getenv("DEMO_NO_TABS") == "" {
		for _, t := range m.Contributes.TabViews {
			openTab(host.OpenTabEvent{Extension: m.ID, View: t.ID, Key: "demo", Title: t.Title})
		}
	}
	if len(panels) == 0 && len(tabs) == 0 && os.Getenv("DEMO_NO_TABS") == "" {
		return fmt.Errorf("%s contributes no panels or tab views", m.ID)
	}
	for _, p := range panels {
		p.SetActive(true)
		defer p.Close()
	}
	defer func() {
		for _, t := range tabs {
			t.p.Close()
		}
	}()

	th := theme.Default(true)
	th.UIFont = []string{"Go"} // font lookup by family isn't done yet
	look := extviews.NewLook(th, text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection())))
	side := &split.Split{Axis: layout.Horizontal, Ratio: 0.35, MinFirst: 200, MinSecond: 300}
	stacks := make([]*split.Split, len(panels))
	for i := range stacks {
		stacks[i] = &split.Split{Axis: layout.Vertical, Ratio: 0.5, MinFirst: 80, MinSecond: 80}
	}
	var stack func(gtx layout.Context, ps []*extviews.Panel, i int) layout.Dimensions
	stack = func(gtx layout.Context, ps []*extviews.Panel, i int) layout.Dimensions {
		if len(ps) == 1 {
			return ps[0].Layout(gtx, look)
		}
		return stacks[i].Layout(gtx, th,
			func(gtx layout.Context) layout.Dimensions { return ps[0].Layout(gtx, look) },
			func(gtx layout.Context) layout.Dimensions { return stack(gtx, ps[1:], i+1) })
	}
	// tabArea is the tab strip (title from the view model, a dot while a form
	// has unsaved changes) and the active tab.
	tabArea := func(gtx layout.Context) layout.Dimensions {
		if len(tabs) == 0 {
			return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lb := material.Label(look.Mat, look.Mat.TextSize, "No tab open: the extension opens tabs with window/openTab.")
				lb.Color = th.Color("--fg-muted")
				return lb.Layout(gtx)
			})
		}
		kids := make([]layout.FlexChild, len(tabs))
		for i, t := range tabs {
			if t.click.Clicked(gtx) {
				active = i
			}
			kids[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				title := t.p.Title()
				if title == "" {
					title = t.ev.Title
				}
				if t.p.Dirty() {
					title = "● " + title
				}
				return t.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lb := material.Label(look.Mat, look.Mat.TextSize, title)
						lb.Color = th.Color("--fg-muted")
						if i == active {
							lb.Color = th.Color("--fg")
						}
						return lb.Layout(gtx)
					})
				})
			})
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx, kids...)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return tabs[active].p.Layout(gtx, look) }),
		)
	}

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			for drained := false; !drained; {
				select {
				case ev := <-da.events:
					switch ev := ev.(type) {
					case host.OpenTabEvent:
						openTab(ev)
					case host.RefreshEvent: // view/refresh: resolve the panel or tab again
						for _, p := range panels {
							if p.Spec().View == ev.View {
								p.Refresh()
							}
						}
						for _, t := range tabs {
							if t.ev.View == ev.View && (ev.Key == "" || ev.Key == t.ev.Key) {
								t.p.Refresh()
							}
						}
					}
				default:
					drained = true
				}
			}
			ops.Reset()
			gtx := app.NewContext(&ops, e)
			r := clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops)
			paint.ColorOp{Color: th.Color("--bg-sidebar")}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			r.Pop()
			switch {
			case len(panels) == 0:
				tabArea(gtx)
			default:
				side.Layout(gtx, th,
					func(gtx layout.Context) layout.Dimensions { return stack(gtx, panels, 0) },
					tabArea)
			}
			e.Frame(gtx.Ops)
		}
	}
}
