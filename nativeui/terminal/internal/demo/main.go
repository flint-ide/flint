//go:build !windows

// Command demo runs a shell in the terminal widget with Flint's dark
// palette: demo [shell]. It exists to look at the widget by hand; the tests
// don't need a window.
package main

import (
	"log"
	"os"
	"os/exec"
	"time"

	"gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/creack/pty"

	"flint/nativeui/terminal"
	"flint/nativeui/terminal/vt"
	"flint/nativeui/theme"
)

func main() {
	shell := os.Getenv("SHELL")
	if len(os.Args) > 1 {
		shell = os.Args[1]
	}
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		w := new(app.Window)
		w.Option(app.Title("Flint terminal demo"), app.Size(unit.Dp(900), unit.Dp(560)))
		if err := run(w, f); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run(w *app.Window, f *os.File) error {
	th := theme.Default(true)
	scr := vt.New(80, 24, f, vt.Options{})
	defer scr.Close()
	go func() {
		_ = vt.Pump(f, scr, vt.Throttle(8*time.Millisecond, w.Invalidate))
	}()
	term := &terminal.Terminal{
		Screen: scr,
		OnResize: func(c, r int) {
			_ = pty.Setsize(f, &pty.Winsize{Cols: uint16(c), Rows: uint16(r)})
		},
	}
	term.Focus()
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			term.Layout(gtx, th)
			e.Frame(gtx.Ops)
		}
	}
}
