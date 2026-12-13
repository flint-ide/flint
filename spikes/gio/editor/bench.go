package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"math/rand"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type bench struct {
	h    *host
	res  Result
	file string
	text string
	x    *xInput
}

const winTitle = "Gio editor spike"

func benchMain(args []string) {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	mode := fs.String("mode", "open", "open|type|cursors|flow|xtype|scroll|xscroll|gioeditor|e7|shot|ime")
	file := fs.String("file", "testdata/big.go", "file to open")
	n := fs.Int("n", 200, "samples")
	pos := fs.String("pos", "end", "type position: end|mid")
	step := fs.String("step", "wheel", "scroll step: wheel|page|jump")
	shot := fs.String("shot", "", "write a screenshot PNG here")
	winW := fs.Int("w", 1920, "window width in dp (px at scale 1)")
	winH := fs.Int("h", 1080, "window height in dp")
	_ = fs.Parse(args)

	b := &bench{file: *file}
	b.h = newHost(winTitle, *winW, *winH, true)
	b.res.Mode = *mode
	if *mode == "gioeditor" {
		b.setupGioEditor()
	}
	go b.h.loop()
	go func() {
		deadline := time.AfterFunc(20*time.Minute, func() {
			fmt.Fprintln(os.Stderr, "timeout")
			os.Exit(3)
		})
		defer deadline.Stop()
		b.settle(10)
		b.res.Window = fmt.Sprintf("%dx%d", b.h.size.X, b.h.size.Y)
		switch *mode {
		case "open":
			b.open(*n)
		case "type":
			b.typing(*n, *pos, 1)
		case "cursors":
			b.typing(*n, *pos, 100)
		case "flow":
			b.flow(*n)
		case "xtype":
			b.xtype(*n, *pos)
		case "scroll":
			b.scroll(*n, *step)
		case "xscroll":
			b.xscroll(*n)
		case "gioeditor":
			b.gioEditor(*n)
		case "e7":
			b.e7(*shot)
		case "shot":
			b.screenshot(*shot)
		case "ime":
			b.imeTest(*shot)
		}
		if b.res.Values == nil {
			b.res.Values = map[string]float64{}
		}
		b.res.Values["rss_mb"], b.res.Values["rss_peak_mb"] = rss()
		b.res.Values["px_per_dp"] = float64(b.h.pxPerDp)
		b.res.Values["ui_scale"] = float64(uiScale)
		b.res.Values["win_px_w"], b.res.Values["win_px_h"] = float64(b.h.size.X), float64(b.h.size.Y)
		b.res.Notes = append(b.res.Notes, fmt.Sprintf("os=%s/%s draw=%s: %s", runtime.GOOS, runtime.GOARCH, drawModeName(), timingNote()))
		out, _ := json.Marshal(b.res)
		fmt.Println("RESULT " + string(out))
		os.Exit(0)
	}()
	app.Main()
}

// waitFrame returns the first frame that satisfies ok.
func (b *bench) waitFrame(ok func(frameRec) bool, timeout time.Duration) (frameRec, bool) {
	to := time.After(timeout)
	for {
		select {
		case f := <-b.h.frames:
			if ok(f) {
				return f, true
			}
		case <-to:
			return frameRec{}, false
		}
	}
}

func hasAction(id int) func(frameRec) bool {
	return func(f frameRec) bool {
		for _, a := range f.Actions {
			if a == id {
				return true
			}
		}
		return false
	}
}

func (b *bench) drain() {
	for {
		select {
		case <-b.h.frames:
		default:
			return
		}
	}
}

// run posts fn, waits for the frame that ran it and returns the sample.
func (b *bench) run(fn func()) Sample {
	b.drain()
	t0 := time.Now()
	id := b.h.post(fn)
	f, ok := b.waitFrame(hasAction(id), 5*time.Minute)
	if !ok {
		b.res.Notes = append(b.res.Notes, "no frame after action")
		return Sample{}
	}
	return sampleOf(t0, f)
}

func (b *bench) settle(n int) {
	for i := 0; i < n; i++ {
		id := b.h.post(func() {})
		if _, ok := b.waitFrame(hasAction(id), 10*time.Second); !ok {
			return
		}
	}
	time.Sleep(200 * time.Millisecond)
	b.drain()
}

// do runs fn on the frame goroutine and waits until it ran (no sample).
func (b *bench) do(fn func()) {
	b.run(fn)
}

func (b *bench) load() {
	raw, err := os.ReadFile(b.file)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b.text = string(raw)
}

// E1: open the file in an editor that is already on screen.
func (b *bench) open(n int) {
	b.res.Values = map[string]float64{}
	for i := 0; i < n; i++ {
		var tRead, tSplit time.Duration
		s := b.run(func() {
			t := time.Now()
			raw, err := os.ReadFile(b.file)
			if err != nil {
				panic(err)
			}
			tRead = time.Since(t)
			t = time.Now()
			b.h.ed.SetText(string(raw))
			tSplit = time.Since(t)
		})
		if i == 0 {
			b.res.Values["read_ms"] = ms(tRead)
			b.res.Values["split_ms"] = ms(tSplit)
			b.res.Values["cold_latency_ms"] = s.Latency
		}
		b.res.Lines = len(b.h.ed.buf.Lines)
		b.res.Samples = append(b.res.Samples, s)
		time.Sleep(100 * time.Millisecond)
		if i+1 < n {
			b.do(func() { b.h.ed.SetText("") })
			b.settle(2)
		}
	}
}

func (b *bench) placeCaret(pos string, cursors int) {
	b.do(func() {
		ed := b.h.ed
		ed.SetText(b.text)
		b.res.Lines = len(ed.buf.Lines)
		lines := ed.buf.Lines
		start := len(lines) - 1
		if pos == "mid" {
			for start = len(lines) / 2; start < len(lines); start++ {
				if strings.HasPrefix(lines[start], "\t") && strings.Contains(lines[start], " := ") && strings.Contains(lines[start], "(") {
					break
				}
			}
		} else if cursors > 1 {
			start = len(lines) - cursors - 10
		}
		var cs []Cursor
		for i := 0; i < cursors; i++ {
			l := start + i
			p := Pos{l, len(lines[l])}
			cs = append(cs, Cursor{Anchor: p, Head: p, Goal: -1})
		}
		cs = append(cs[1:], cs[0])
		ed.SetCursors(cs)
		ed.scrollY = max(0, float32(start-10)*ed.lineH)
		ed.Focus()
	})
	b.settle(10)
}

// E2/E5: typing driven in-process; each keystroke is posted at a random
// moment, so Latency includes the wait for the frame like a real key.
func (b *bench) typing(n int, pos string, cursors int) {
	b.load()
	b.placeCaret(pos, cursors)
	word := "x := foo(bar, 42) // typed "
	for i := 0; i < n; i++ {
		c := string(word[i%len(word)])
		var s Sample
		if i%40 == 39 {
			s = b.run(func() { b.h.ed.Newline() })
		} else {
			s = b.run(func() { b.h.ed.Insert(c) })
		}
		b.res.Samples = append(b.res.Samples, s)
		time.Sleep(time.Duration(20+rand.Intn(17)) * time.Millisecond)
	}
	b.do(func() { b.res.Values = map[string]float64{"cursors": float64(len(b.h.ed.cursors))} })
}

func (b *bench) xopen() bool {
	x, err := openXInput()
	if err != nil {
		b.res.Notes = append(b.res.Notes, err.Error())
		return false
	}
	b.x = x
	x.Move(900, 500)
	time.Sleep(200 * time.Millisecond)
	return true
}

// E2 with real X key events (XTest): latency = event flushed to the X server
// -> present of the frame that handled it.
func (b *bench) xtype(n int, pos string) {
	b.load()
	b.placeCaret(pos, 1)
	if !b.xopen() {
		return
	}
	defer b.x.Close()
	keys := "abcdefghij"
	before := b.h.ed.ime.EditEvents
	for i := 0; i < n; i++ {
		b.drain()
		k := string(keys[i%len(keys)])
		t0 := b.x.Key(k)
		f, ok := b.waitFrame(func(f frameRec) bool { return f.Edits > before }, 5*time.Second)
		if !ok {
			b.res.Notes = append(b.res.Notes, "key not seen")
			continue
		}
		before = f.Edits
		b.res.Samples = append(b.res.Samples, sampleOf(t0, f))
		time.Sleep(time.Duration(20+rand.Intn(17)) * time.Millisecond)
	}
	var line string
	b.do(func() {
		ed := b.h.ed
		line = ed.buf.Lines[ed.cursors[ed.primary].Head.Line]
	})
	b.res.Values = map[string]float64{"inputs_seen": float64(len(b.res.Samples))}
	b.res.Notes = append(b.res.Notes, "line after typing ends with "+fmt.Sprintf("%q", line[max(0, len(line)-20):]))
}

// E3: scrolling, one step per frame, driven in-process.
func (b *bench) scroll(n int, step string) {
	b.load()
	b.do(func() { b.h.ed.SetText(b.text); b.res.Lines = len(b.h.ed.buf.Lines) })
	b.settle(5)
	ed := b.h.ed
	blank, checks := 0, 0
	grabOK := canGrab()
	for i := 0; i < n; i++ {
		var s Sample
		switch step {
		case "wheel":
			s = b.run(func() { ed.ScrollBy(3 * ed.lineH) })
		case "page":
			s = b.run(func() { ed.ScrollBy(float32(ed.size.Y)) })
		case "jump":
			y := rand.Float32() * float32(b.res.Lines) * ed.lineH
			s = b.run(func() { ed.ScrollTo(y) })
		}
		b.res.Samples = append(b.res.Samples, s)
		if i%25 == 24 && grabOK {
			checks++
			blank += b.blankRows()
		}
	}
	b.res.Values = map[string]float64{"blank_rows": float64(blank), "blank_checks": float64(checks)}
	if checks == 0 {
		b.res.Values["blank_rows"] = -1 // not measured: no screen capture on this platform
	}
}

// E3 with real wheel events (XTest button 5).
func (b *bench) xscroll(n int) {
	b.load()
	b.do(func() { b.h.ed.SetText(b.text); b.res.Lines = len(b.h.ed.buf.Lines) })
	b.settle(5)
	if !b.xopen() {
		return
	}
	defer b.x.Close()
	ed := b.h.ed
	for i := 0; i < n; i++ {
		b.drain()
		var y0 float32
		b.do(func() { y0 = ed.scrollY })
		b.drain()
		t0 := b.x.Button(5)
		f, ok := b.waitFrame(func(f frameRec) bool { return f.Stats.Scrolls > 0 }, 5*time.Second)
		if !ok {
			b.res.Notes = append(b.res.Notes, "wheel not seen")
			continue
		}
		_ = y0
		b.res.Samples = append(b.res.Samples, sampleOf(t0, f))
		time.Sleep(time.Duration(5+rand.Intn(10)) * time.Millisecond)
	}
	b.res.Values = map[string]float64{"blank_rows": float64(b.blankRows())}
}

// blankRows screenshots the screen and counts visible rows whose line has
// text but whose text area has no ink.
func (b *bench) blankRows() int {
	time.Sleep(30 * time.Millisecond)
	img, err := grab()
	if err != nil {
		b.res.Notes = append(b.res.Notes, "import: "+err.Error())
		return -1
	}
	blank := 0
	b.do(func() {
		ed := b.h.ed
		first := int(ed.scrollY / ed.lineH)
		for l := first; l < len(ed.buf.Lines); l++ {
			y0 := float32(l)*ed.lineH - ed.scrollY
			if y0+ed.lineH > float32(ed.size.Y) || int(y0+ed.lineH) > img.Bounds().Dy() {
				break // below the window, or off the captured screen
			}
			s := ed.buf.Lines[l]
			if y0 < 0 || strings.TrimSpace(s) == "" {
				continue
			}
			x0 := ed.textX() + ed.colX(l, len(s)-len(strings.TrimLeft(s, " \t")))
			if x0 > float32(ed.size.X)-20 || int(x0) >= img.Bounds().Dx() {
				continue
			}
			if !inked(img, int(x0), int(y0), min(ed.size.X, img.Bounds().Dx()), int(y0+ed.lineH)) {
				blank++
			}
		}
	})
	return blank
}

func inked(img image.Image, x0, y0, x1, y1 int) bool {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r>>8 > 0x60 || g>>8 > 0x60 || bl>>8 > 0x60 {
				return true
			}
		}
	}
	return false
}

// --- reference: Gio's own widget.Editor -------------------------------------

type gioEd struct {
	th    *material.Theme
	ed    widget.Editor
	focus bool
}

var refEd *gioEd

func (b *bench) setupGioEditor() {
	g := &gioEd{th: material.NewTheme()}
	g.th.Shaper = b.h.sh
	refEd = g
	b.h.custom = func(e app.FrameEvent, ops *op.Ops) {
		gtx := app.NewContext(ops, e)
		if g.focus {
			g.focus = false
			gtx.Execute(key.FocusCmd{Tag: &g.ed})
		}
		material.Editor(g.th, &g.ed, "").Layout(gtx)
	}
}

func (b *bench) gioEditor(n int) {
	b.load()
	logf := func(f string, a ...any) { fmt.Fprintf(os.Stderr, "gioeditor: "+f+"\n", a...) }
	var tSet time.Duration
	s := b.run(func() {
		t := time.Now()
		refEd.ed.SetText(b.text)
		tSet = time.Since(t)
	})
	logf("SetText %.0f ms, first frame after %.0f ms (layout %.0f, frame %.0f, present %.0f)", ms(tSet), s.Latency, s.Layout, s.Frame, s.Present)
	b.res.Values = map[string]float64{"settext_ms": ms(tSet), "open_latency_ms": s.Latency, "open_layout_ms": s.Layout}
	// Caret to the middle of the file, then type.
	mid := len(b.text) / 2
	runes := len([]rune(b.text[:mid]))
	s = b.run(func() {
		refEd.ed.SetCaret(runes, runes)
		refEd.focus = true
	})
	logf("caret to middle: %.0f ms", s.Latency)
	for i := 0; i < n; i++ {
		s := b.run(func() { refEd.ed.Insert("x") })
		logf("keystroke %d: latency %.1f ms (layout %.1f, frame %.1f, present %.1f)", i, s.Latency, s.Layout, s.Frame, s.Present)
		b.res.Samples = append(b.res.Samples, s)
		time.Sleep(30 * time.Millisecond)
	}
	b.res.Lines = strings.Count(b.text, "\n") + 1
}

// canGrab reports whether the program can capture the screen (X11 only).
func canGrab() bool {
	// The check assumes the editor's window sits at the root window's origin and is fully on screen, which
	// is true under Xvfb without a window manager. On a real desktop it is not: SPIKE_BLANKCHECK=0 turns it off.
	if os.Getenv("SPIKE_BLANKCHECK") == "0" {
		return false
	}
	_, err := grab()
	return err == nil
}

func drawModeName() string {
	if drawMode == "" {
		return "groups"
	}
	return drawMode
}

// timingNote says what the Latency/Proc numbers of this platform contain
// (REPORT.md, "How keystroke -> frame presented is timed").
func timingNote() string {
	switch runtime.GOOS {
	case "windows":
		return "Frame returns after the GPU commands are issued but BEFORE the D3D11 swap chain Present(1,0); the present marker (w.Run) runs after Present returned, and Present may wait for vsync, so latency can include up to one refresh interval of waiting: read gap in mode flow for throughput"
	case "darwin":
		return "Frame returns before presentDrawable and the GPU has not necessarily finished when the present marker runs: latency is CPU-side (layout + command encoding + present call), NOT GPU execution; mode flow gap is the honest throughput figure (the drawable pool blocks when the GPU is behind)"
	}
	return "Linux: with the EGL backend Frame is synchronous (eglSwapBuffers has returned when it returns); with the Vulkan backend, which Gio tries FIRST when a Vulkan driver exists (build tag novulkan turns it off), vkQueuePresent can return before the GPU is done: then latency is CPU-side and mode flow gap is the honest figure. On a real display the swap may wait for vsync"
}

// flow: closed-loop scrolling for cadence. The next scroll step is posted as
// soon as the previous frame has been presented (Window.Run marker), with no
// sleeps, so on a vsynced platform the frame gap settles at the refresh
// interval if the GPU keeps up and grows if it does not. This is the only
// measure on macOS/Windows that includes the pacing of the real swap chain.
func (b *bench) flow(n int) {
	b.load()
	b.do(func() { b.h.ed.SetText(b.text); b.res.Lines = len(b.h.ed.buf.Lines) })
	b.settle(5)
	ed := b.h.ed
	dir := float32(1)
	for i := 0; i < n; i++ {
		d := dir * 3 * ed.lineH
		if i%100 == 99 {
			dir = -dir
		}
		s := b.run(func() { ed.ScrollBy(d) })
		if i > 0 { // the first gap spans the settle sleep
			b.res.Samples = append(b.res.Samples, s)
		}
	}
	var gaps []float64
	for _, s := range b.res.Samples {
		gaps = append(gaps, s.Gap)
	}
	b.res.Values = map[string]float64{
		"gap_p50_ms": pct(sorted(gaps), 50), "gap_p95_ms": pct(sorted(gaps), 95),
		"fps_median": 1000 / max(pct(sorted(gaps), 50), 0.001),
	}
	over := 0
	for _, g := range gaps {
		if g > 20 {
			over++
		}
	}
	b.res.Values["frames_over_20ms"] = float64(over)
}

func sorted(v []float64) []float64 {
	c := append([]float64(nil), v...)
	sort.Float64s(c)
	return c
}
