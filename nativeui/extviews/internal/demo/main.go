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

	"flint/internal/extensions/host"
	"flint/internal/extensions/manifest"
	"flint/internal/extensions/sandbox"
	"flint/nativeui/extviews"
	"flint/nativeui/theme"
	"flint/nativeui/widgets/split"
)

// demoApp is the Flint side: one trusted project, everything enabled,
// events logged.
type demoApp struct{ root string }

func (a *demoApp) Roots() []string                        { return []string{a.root} }
func (a *demoApp) Trusted(string) bool                    { return true }
func (a *demoApp) OpenURL(string) error                   { return nil }
func (a *demoApp) Confirm(string, string, string) bool    { return true } // running the demo is the consent
func (a *demoApp) Choose(string, string, []string) string { return "" }
func (a *demoApp) Enabled(string) bool                    { return true }
func (a *demoApp) SetEnabled(string, bool) bool           { return true }
func (a *demoApp) Settings(string) json.RawMessage        { return nil }
func (a *demoApp) Version() string                        { return "nativeui-demo" }
func (a *demoApp) Emit(event string, data ...any)         { log.Printf("event %s", event) }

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
	h := host.New(host.Options{Dir: filepath.Join(tmp, "extensions"), App: &demoApp{root: project}, StopTimeout: 2 * time.Second})
	defer h.Close()
	if _, err := h.Install(extDir); err != nil {
		return err
	}
	bh := boundHost{h, m.ID}

	w := new(app.Window)
	w.Option(app.Title("Extension views (native UI demo): "+m.Name), app.Size(unit.Dp(1200), unit.Dp(760)))
	opts := extviews.Options{Invalidate: w.Invalidate}

	var panels []*extviews.Panel
	for _, p := range m.Contributes.Panels {
		panels = append(panels, extviews.NewPanel(bh, extviews.Spec{Ext: m.ID, View: p.ID, Title: p.Title, Kind: p.View}, opts))
	}
	for _, t := range m.Contributes.TabViews {
		panels = append(panels, extviews.NewPanel(bh, extviews.Spec{Ext: m.ID, View: t.ID, Title: t.Title, Kind: t.View, Key: "demo"}, opts))
	}
	if len(panels) == 0 {
		return fmt.Errorf("%s contributes no panels or tab views", m.ID)
	}
	for _, p := range panels {
		p.SetActive(true)
		defer p.Close()
	}

	th := theme.Default(true)
	th.UIFont = []string{"Go"} // font lookup by family isn't done yet
	look := extviews.NewLook(th, text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection())))
	// The first panel on the left, the rest stacked on the right.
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

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			ops.Reset()
			gtx := app.NewContext(&ops, e)
			r := clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops)
			paint.ColorOp{Color: th.Color("--bg-sidebar")}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			r.Pop()
			if len(panels) == 1 {
				panels[0].Layout(gtx, look)
			} else {
				side.Layout(gtx, th,
					func(gtx layout.Context) layout.Dimensions { return panels[0].Layout(gtx, look) },
					func(gtx layout.Context) layout.Dimensions { return stack(gtx, panels[1:], 0) })
			}
			e.Frame(gtx.Ops)
		}
	}
}
