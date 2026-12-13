// Command baseline is a Gio shell with the layout of Flint's main window:
// activity bar, sidebar with a lazy, virtualized file tree of the real project,
// tab bar, an editor area, a bottom panel and a status bar. It exists to compare
// startup, memory, binary size and file-tree scrolling with Flint today and with
// the Fyne shell (see REPORT.md).
//
//	baseline [-scroll [-rowsperstep 6] [-steps 400]] [-xinput] [-rowh 22] [-sysfonts] [project]
//
// With -scroll it expands the whole tree, scrolls it from the top in programmatic
// steps (one every -interval), prints frame statistics as JSON on stdout and
// quits. With -xinput it expands the tree, prints READY and measures frames
// while an external program (scripts/xwheel.py) sends real wheel events.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func main() {
	var o benchOpts
	flag.BoolVar(&o.scroll, "scroll", false, "expand the whole tree, scroll it programmatically, print frame statistics, quit")
	flag.BoolVar(&o.xinput, "xinput", false, "expand the whole tree, print READY, record frames while real wheel events arrive, print statistics, quit")
	flag.Float64Var(&o.rowsPerStep, "rowsperstep", 6, "rows per scroll step (0: spread -steps steps over the whole list; negative: control, redraw without scrolling)")
	flag.IntVar(&o.steps, "steps", 400, "number of scroll steps")
	flag.DurationVar(&o.interval, "interval", 16666666*time.Nanosecond, "time between scroll steps")
	rowH := flag.Float64("rowh", 22, "tree row height in dp (Flint: 22 px; Fyne's tree: 39.1)")
	winW := flag.Float64("w", 1400, "window width in dp")
	winH := flag.Float64("h", 900, "window height in dp")
	sysFonts := flag.Bool("sysfonts", false, "load the system fonts (default: only the embedded Go fonts, like Fyne)")
	flag.Parse()
	project := flag.Arg(0)
	if project == "" {
		out, err := exec.Command("go", "env", "GOROOT").Output()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		project = filepath.Join(strings.TrimSpace(string(out)), "src")
	}
	go func() {
		if err := run(project, unit.Dp(*rowH), *sysFonts, *winW, *winH, o); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

// uiScale is SPIKE_UISCALE (default 1): an extra scale on top of the OS scale, applied to the
// window size and to every dp and sp, so that a 1x display can draw the workload of a 2x one
// (phase 0b). Leave it unset to measure the real display.
var uiScale = func() float32 {
	if v, err := strconv.ParseFloat(os.Getenv("SPIKE_UISCALE"), 32); err == nil && v > 0 {
		return float32(v)
	}
	return 1
}()

func run(project string, rowH unit.Dp, sysFonts bool, winW, winH float64, o benchOpts) error {
	var w app.Window
	w.Option(app.Title("Flint (Gio baseline)"), app.Size(unit.Dp(float32(winW)*uiScale), unit.Dp(float32(winH)*uiScale)))
	th := material.NewTheme()
	if sysFonts {
		th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	} else {
		th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	}
	th.Palette.Bg = rgb(0x1e1e1e)
	th.Palette.Fg = rgb(0xcccccc)
	th.Palette.ContrastBg = rgb(0x007acc)
	ui := NewUI(th, project, rowH)
	b := newBench(&w, ui, o)
	var ops op.Ops
	first := true
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			t0 := time.Now()
			b.beforeLayout()
			gtx := app.NewContext(&ops, e)
			gtx.Metric.PxPerDp *= uiScale
			gtx.Metric.PxPerSp *= uiScale
			ui.Layout(gtx)
			t1 := time.Now()
			e.Frame(gtx.Ops) // on X11: GPU render + eglSwapBuffers, synchronously (see REPORT.md)
			t2 := time.Now()
			t3 := t2
			if o.scroll || o.xinput {
				// On Windows and macOS Frame returns before the present call; a no-op run on the
				// platform thread afterwards returns once it has been made (0 on X11/Wayland).
				w.Run(func() {})
				t3 = time.Now()
			}
			b.size, b.osPxPerDp = e.Size, e.Metric.PxPerDp
			b.frame(t0, t1, t2, t3, gtx.Metric.PxPerDp)
			if t := os.Getenv("BASELINE_T0_NS"); first && t != "" {
				ns, _ := strconv.ParseInt(t, 10, 64)
				fmt.Printf("FIRSTFRAME %.4f\n", float64(time.Now().UnixNano()-ns)/1e9)
			}
			first = false
		}
	}
}
