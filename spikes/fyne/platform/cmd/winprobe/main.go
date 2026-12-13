// Command winprobe exercises what Fyne offers at the window-system level and prints what it
// finds: native window context (X11 or Wayland), canvas scale, clipboard round trip, a main
// menu, a second window, a drop callback, a system tray menu and a notification.
//
//	go run ./cmd/winprobe [-secs 4] [-menu]
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"
)

func main() {
	secs := flag.Int("secs", 4, "seconds to run")
	flag.Parse()
	a := app.NewWithID("flint.spike.winprobe")
	w := a.NewWindow("winprobe")

	dropped := widget.NewLabel("drop files here (SetOnDropped)")
	w.SetOnDropped(func(p fyne.Position, uris []fyne.URI) {
		dropped.SetText(fmt.Sprintf("dropped %d at %v", len(uris), p))
	})

	second := func() {
		w2 := a.NewWindow("second window")
		w2.SetContent(widget.NewLabel("second window"))
		w2.Resize(fyne.NewSize(300, 200))
		w2.Show()
	}
	w.SetMainMenu(fyne.NewMainMenu(
		fyne.NewMenu("File",
			fyne.NewMenuItem("New Window", second),
			fyne.NewMenuItemSeparator(),
			&fyne.MenuItem{Label: "Checked", Checked: true, Action: func() {}},
			&fyne.MenuItem{Label: "Disabled", Disabled: true},
		),
		fyne.NewMenu("Edit", fyne.NewMenuItem("Copy", func() {})),
		fyne.NewMenu("Help", fyne.NewMenuItem("Docs", func() {})),
	))
	w.SetContent(container.NewVBox(widget.NewLabel("winprobe"), dropped, widget.NewButton("second window", second)))
	w.Resize(fyne.NewSize(500, 300))

	report := func(f string, args ...any) { fmt.Printf("probe: "+f+"\n", args...) }
	go func() {
		time.Sleep(1500 * time.Millisecond)
		fyne.Do(func() {
			if nw, ok := w.(driver.NativeWindow); ok {
				nw.RunNative(func(c any) { report("native window context: %T", c) })
			}
			report("canvas scale: %v, driver: %T", w.Canvas().Scale(), a.Driver())
			a.Clipboard().SetContent("flint-clip-ß-日本語")
			report("clipboard round trip: %q", a.Clipboard().Content())
			second()
			report("windows open: %d", len(a.Driver().AllWindows()))
			if d, ok := a.(desktop.App); ok {
				d.SetSystemTrayMenu(fyne.NewMenu("tray", fyne.NewMenuItem("Show", func() { w.Show() })))
				report("system tray menu set (desktop.App)")
			}
			a.SendNotification(fyne.NewNotification("Flint", "agent finished"))
			report("notification sent")
		})
		time.Sleep(time.Duration(*secs) * time.Second)
		os.Exit(0)
	}()
	w.ShowAndRun()
}
