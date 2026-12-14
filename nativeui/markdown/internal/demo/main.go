// Command demo shows the markdown package in a window: demo [flags] file...
// Each file gets a pane (side by side): Markdown files in a View, image
// files in an ImageView. Clicked links are reported in the bar at the bottom.
//
//	go run ./markdown/internal/demo ../docs/FEATURES.md ../docs/img/shell-demo.png
//
// It exists to look at the widgets by hand; the tests don't need a window.
package main

import (
	"flag"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"flint/nativeui/markdown"
	"flint/nativeui/theme"
)

type pane struct {
	path   string
	md     *markdown.View
	img    *markdown.ImageView
	waited bool        // the wait for images has been started
	ready  atomic.Bool // images loaded: apply the initial scroll
	done   bool
	scroll float32
	line   int
	anchor string
}

func main() {
	compact := flag.Bool("compact", false, "compact look (.gh-md)")
	light := flag.Bool("light", false, "light palette")
	width := flag.Int("w", 1400, "window width (dp)")
	height := flag.Int("h", 900, "window height (dp)")
	scroll := flag.Float64("scroll", 0, "initial scroll (px) of Markdown panes")
	line := flag.Int("line", 0, "scroll Markdown panes to the section at this source line")
	anchor := flag.String("anchor", "", "scroll Markdown panes to this heading id")
	allowRemote := flag.Bool("remote", false, "allow remote images")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: demo [flags] file.md|image ...")
		os.Exit(2)
	}
	go func() {
		if err := run(flag.Args(), *compact, *light, *width, *height, float32(*scroll), *line, *anchor, *allowRemote); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run(files []string, compact, light bool, wdp, hdp int, scroll float32, line int, anchor string, allowRemote bool) error {
	th := theme.Default(!light)
	th.UIFont = []string{"Go"} // the fonts the theme names aren't installed here
	th.MonoFont = []string{"Go Mono"}
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	mat := material.NewTheme()
	mat.Shaper = shaper

	w := new(app.Window)
	w.Option(app.Title("nativeui markdown demo"), app.Size(unit.Dp(wdp), unit.Dp(hdp)))
	status := "click a link"
	var panes []*pane
	for _, f := range files {
		abs, err := filepath.Abs(f)
		if err != nil {
			return err
		}
		p := &pane{path: abs}
		switch {
		case markdown.IsImage(abs):
			p.img = markdown.NewImageView(abs, w.Invalidate)
			p.img.Active = true
			p.img.OnToggleSource = func() { status = "toggle source" }
		default:
			src, err := os.ReadFile(abs)
			if err != nil {
				return err
			}
			p.md = markdown.New(markdown.Options{
				Compact:    compact,
				Invalidate: w.Invalidate,
				OnLink: func(l markdown.Link) {
					status = fmt.Sprintf("link kind=%d href=%q path=%q", l.Kind, l.Href, l.Path)
					fmt.Fprintln(os.Stderr, status)
				},
			})
			root := filepath.Dir(abs)
			p.md.SetPath(abs, []string{filepath.Dir(root), root})
			p.md.SetSource(string(src))
			if allowRemote {
				p.md.LoadRemote()
			}
			p.scroll, p.line, p.anchor = scroll, line, anchor
		}
		panes = append(panes, p)
	}

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			ops.Reset()
			gtx := app.NewContext(&ops, e)
			barH := gtx.Dp(22)
			size := gtx.Constraints.Max
			n := len(panes)
			for i, p := range panes {
				x0, x1 := size.X*i/n, size.X*(i+1)/n
				paneSize := image.Pt(x1-x0, size.Y-barH)
				st := op.Offset(image.Pt(x0, 0)).Push(gtx.Ops)
				g := gtx
				g.Constraints = layout.Exact(paneSize)
				if p.md != nil {
					p.md.Layout(g, th, shaper)
					// The initial scroll waits for the images, which change the height.
					if !p.waited {
						p.waited = true
						go func(p *pane) {
							p.md.WaitImages()
							p.ready.Store(true)
							w.Invalidate()
						}(p)
					}
					if p.ready.Load() && !p.done {
						p.done = true
						if p.scroll > 0 {
							p.md.ScrollTo(p.scroll)
						}
						if p.line > 0 {
							p.md.ScrollToSourceLine(p.line)
						}
						if p.anchor != "" {
							p.md.ScrollToAnchor(p.anchor)
						}
						w.Invalidate()
					}
				} else {
					p.img.Layout(g, th, shaper)
				}
				st.Pop()
			}
			// Status bar.
			bar := image.Rect(0, size.Y-barH, size.X, size.Y)
			paint.FillShape(gtx.Ops, th.Color("--bg-raised"), clip.Rect(bar).Op())
			msg := status
			for _, p := range panes {
				if p.md != nil && p.md.HoveredLink() != "" {
					msg = "hover: " + p.md.HoveredLink()
				}
			}
			bst := op.Offset(image.Pt(gtx.Dp(8), size.Y-barH+gtx.Dp(2))).Push(gtx.Ops)
			lb := material.Label(mat, 12, strings.ReplaceAll(msg, "\n", " "))
			lb.Color = th.Color("--fg-muted")
			g := gtx
			g.Constraints = layout.Exact(image.Pt(size.X-gtx.Dp(16), barH))
			lb.Layout(g)
			bst.Pop()
			e.Frame(gtx.Ops)
		}
	}
}
