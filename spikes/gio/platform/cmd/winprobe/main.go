// Command winprobe exercises what Gio offers at the window-system level and prints what it
// finds: window config (decorations, scale), clipboard round trip, a second window,
// Decorated(false) with Gio's own decorations, and a desktop notification through gioui.org/x/notify.
//
//	go run ./cmd/winprobe [-secs 6] [-nodeco]
package main

import (
	"flag"
	"fmt"
	"image/color"
	"io"
	"os"
	"strings"
	"time"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"gioui.org/x/notify"
)

func report(f string, a ...any) { fmt.Printf("probe: "+f+"\n", a...) }

func main() {
	secs := flag.Int("secs", 6, "seconds to run")
	nodeco := flag.Bool("nodeco", false, "app.Decorated(false)")
	flag.Parse()
	go func() {
		time.Sleep(time.Duration(*secs) * time.Second)
		os.Exit(0)
	}()
	go run("winprobe", *nodeco, true)
	app.Main()
}

func run(title string, nodeco, first bool) {
	w := new(app.Window)
	opts := []app.Option{app.Title(title), app.Size(unit.Dp(600), unit.Dp(300))}
	if nodeco {
		opts = append(opts, app.Decorated(false))
	}
	w.Option(opts...)
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	var (
		ops      op.Ops
		clipText string
		started  bool
		dropTag  = new(int)
		btn      widget.Clickable
	)
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return
		case app.ConfigEvent:
			report("%s ConfigEvent decorated=%v mode=%v size=%v", title, e.Config.Decorated, e.Config.Mode, e.Config.Size)
		case app.WaylandViewEvent:
			report("%s native: WaylandViewEvent (Display, Surface handles)", title)
		case app.X11ViewEvent:
			report("%s native: X11ViewEvent window=%v", title, e.Window != 0)
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			if !started {
				started = true
				report("%s metric: PxPerDp=%.3f PxPerSp=%.3f", title, e.Metric.PxPerDp, e.Metric.PxPerSp)
				if first {
					go func() {
						time.Sleep(5 * time.Second)
						go run("second window", false, false)
						report("second window opened")
						nt, err := notify.NewNotifier()
						if err != nil {
							report("notify.NewNotifier: %v", err)
							return
						}
						n, err := nt.CreateNotification("Flint", "agent finished")
						report("CreateNotification -> %v, err=%v", n != nil, err)
					}()
				}
			}
			for {
				ev, ok := gtx.Event(transfer.TargetFilter{Target: dropTag, Type: "text/uri-list"}, transfer.TargetFilter{Target: dropTag, Type: "text/plain"})
				if !ok {
					break
				}
				report("transfer event %T", ev)
			}
			for {
				ev, ok := gtx.Event(pointer.Filter{Target: &started, Kinds: pointer.Press | pointer.Enter})
				if !ok {
					break
				}
				report("%s pointer %v", title, ev.(pointer.Event).Kind)
			}
			event.Op(gtx.Ops, &started)
			for btn.Clicked(gtx) && first {
				// the clipboard round trip runs on a click: Wayland needs a focused window (input serial)
				gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader("flint-clip-ß-日本語"))})
				gtx.Execute(clipboard.ReadCmd{Tag: &clipText})
				report("clipboard write+read requested")
			}
			for {
				ev, ok := gtx.Event(transfer.TargetFilter{Target: &clipText, Type: "application/text"})
				if !ok {
					break
				}
				if d, ok := ev.(transfer.DataEvent); ok {
					b, _ := io.ReadAll(d.Open())
					report("clipboard round trip: %q", b)
				}
			}
			_ = event.Tag(nil)
			paint.FillShape(gtx.Ops, color.NRGBA{0x20, 0x20, 0x20, 255}, clip.Rect{Max: gtx.Constraints.Max}.Op())
			layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return material.Button(th, &btn, title).Layout(gtx)
			})
			e.Frame(gtx.Ops)
		}
	}
}
