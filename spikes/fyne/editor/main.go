// Command editor is a phase-0 spike: a code editor widget for Fyne, plus the
// benchmark harness that measures it (criteria E1-E5, E7 in ../CRITERIA.md).
//
//	go run . gen -out testdata/big.go            # 50,000-line Go file
//	go run . run -file testdata/big.go           # interactive
//	xvfb-run ... ./editor-bench bench -mode open -file testdata/big.go
//
// Timing modes need the frame hooks of a patched Fyne: see bench/patch-fyne.sh
// and bench/run.sh.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/widget"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: editor gen|run|bench|stats [flags]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "gen":
		fs := flag.NewFlagSet("gen", flag.ExitOnError)
		out := fs.String("out", "testdata/big.go", "output file")
		lines := fs.Int("lines", 50000, "number of lines")
		_ = fs.Parse(os.Args[2:])
		if err := generate(*out, *lines); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		file := fs.String("file", "", "file to open")
		_ = fs.Parse(os.Args[2:])
		interactive(*file)
	case "bench":
		benchMain(os.Args[2:])
	case "stats":
		statsMain(os.Args[2:])
	default:
		fmt.Fprintln(os.Stderr, "unknown command", os.Args[1])
		os.Exit(2)
	}
}

// generate concatenates Go standard library sources into one file of n lines.
func generate(out string, n int) error {
	root := filepath.Join(runtime.GOROOT(), "src")
	var lines []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || len(lines) >= n {
			return filepath.SkipDir
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "vendor") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "package ") && len(lines) > 0 {
				l = "// " + l
			}
			lines = append(lines, l)
		}
		return nil
	})
	if err != nil && err != filepath.SkipDir {
		return err
	}
	if len(lines) > n {
		lines = lines[:n]
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	return os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

func interactive(file string) {
	a := app.NewWithID("dev.flint.spike.editor")
	w := a.NewWindow("Fyne editor spike")
	text := sampleText
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		text = string(b)
	}
	ed := NewEditor(text)
	w.SetContent(ed)
	w.SetPadded(false)
	w.Resize(fyne.NewSize(1200, 800))
	w.Canvas().Focus(ed)
	w.ShowAndRun()
}

const sampleText = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\") // say hi\n}\n"

// --- harness ----------------------------------------------------------------

type frame struct {
	Tick, Paint, SwapStart, SwapEnd time.Time
}

type frameHooks struct {
	cur    frame
	frames chan frame
}

func (h *frameHooks) beforeTick()  { h.cur.Tick = time.Now() }
func (h *frameHooks) beforePaint() { h.cur.Paint = time.Now() }
func (h *frameHooks) beforeSwap()  { h.cur.SwapStart = time.Now() }
func (h *frameHooks) afterSwap() {
	h.cur.SwapEnd = time.Now()
	select {
	case h.frames <- h.cur:
	default:
	}
}

// Sample is one measured interaction: an action and the first frame painted
// after it. All durations in ms.
type Sample struct {
	Latency   float64 `json:"latency"`   // action start -> swap done
	Handler   float64 `json:"handler"`   // the input handler (edit + layout)
	Wait      float64 `json:"wait"`      // handler end -> paint start (tick wait)
	Paint     float64 `json:"paint"`     // GL command issue for the whole window
	Swap      float64 `json:"swap"`      // SwapBuffers (llvmpipe raster + present)
	Proc      float64 `json:"proc"`      // Handler + Paint + Swap: work, no tick wait
	Layout    float64 `json:"layout"`    // editor layout (part of Handler)
	HL        float64 `json:"hl"`        // re-highlighting (part of Layout)
	HLLines   int     `json:"hl_lines"`  // lines re-tokenized
	EditApply float64 `json:"edit"`      // buffer edit (part of Handler)
	TextObjs  int     `json:"text_objs"` // canvas.Text objects drawn
}

type Result struct {
	Mode    string             `json:"mode"`
	Window  string             `json:"window"`
	Lines   int                `json:"lines"`
	Samples []Sample           `json:"samples,omitempty"`
	Values  map[string]float64 `json:"values,omitempty"`
	Notes   []string           `json:"notes,omitempty"`
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

type bench struct {
	a     fyne.App
	w     fyne.Window
	ed    *Editor
	hooks *frameHooks
	res   Result
	file  string
	text  string

	inputStart, inputEnd time.Time
	inputs               chan [2]time.Time
	frameWait            time.Duration
}

func benchMain(args []string) {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	mode := fs.String("mode", "open", "open|type|xtype|scroll|xscroll|cursors|entry|e7|shot")
	file := fs.String("file", "testdata/big.go", "file to open")
	n := fs.Int("n", 200, "samples")
	pos := fs.String("pos", "end", "type position: end|mid")
	step := fs.String("step", "wheel", "scroll step: wheel|page|jump")
	shot := fs.String("shot", "", "write a screenshot PNG here")
	_ = fs.Parse(args)

	b := &bench{hooks: &frameHooks{frames: make(chan frame, 1)}, file: *file}
	b.inputs = make(chan [2]time.Time, 64)
	b.frameWait = time.Minute
	if !installHooks(b.hooks) && *mode != "e7" && *mode != "shot" && *mode != "xcommit" {
		fmt.Fprintln(os.Stderr, "timing needs the patched Fyne: run bench/patch-fyne.sh and build with -tags fynehook")
		os.Exit(2)
	}
	b.res.Mode = *mode
	b.a = app.NewWithID("dev.flint.spike.editor")
	b.w = b.a.NewWindow("Fyne editor spike")
	b.w.SetPadded(false)
	b.w.Resize(fyne.NewSize(1920, 1080))

	var content fyne.CanvasObject
	if *mode == "entry" {
		content = widget.NewMultiLineEntry()
	} else {
		b.ed = NewEditor("")
		b.ed.OnInput = func(kind string, s, e time.Time) {
			if kind == "key" { // a letter key gives TypedKey (no-op here) then TypedRune
				return
			}
			select {
			case b.inputs <- [2]time.Time{s, e}:
			default:
			}
		}
		content = b.ed
	}
	b.w.SetContent(content)

	go func() {
		deadline := time.AfterFunc(20*time.Minute, func() {
			fmt.Fprintln(os.Stderr, "timeout")
			os.Exit(3)
		})
		defer deadline.Stop()
		b.settle(20)
		fyne.DoAndWait(func() {
			b.res.Window = fmt.Sprintf("%.0fx%.0f", b.w.Canvas().Size().Width, b.w.Canvas().Size().Height)
		})
		switch *mode {
		case "open":
			b.open(*n)
		case "type":
			b.typing(*n, *pos, 1)
		case "cursors":
			b.typing(*n, *pos, 100)
		case "xtype":
			b.xtype(*n, *pos)
		case "scroll":
			b.scroll(*n, *step)
		case "xscroll":
			b.xscroll(*n)
		case "entry":
			b.entry(content.(*widget.Entry), *n)
		case "e7":
			b.e7(*shot)
		case "xcommit":
			b.xcommit()
		case "shot":
			b.screenshot(*shot)
		}
		if b.res.Values == nil {
			b.res.Values = map[string]float64{}
		}
		b.res.Values["rss_mb"], b.res.Values["rss_peak_mb"] = rss()
		out, _ := json.Marshal(b.res)
		fmt.Println("RESULT " + string(out))
		os.Exit(0) // not a.Quit: with inotify exhausted Fyne 2.8.4 panics closing a nil settings watcher
	}()
	b.w.ShowAndRun()
}

// settle waits for n frames (or 2 s when nothing is being painted).
func (b *bench) settle(n int) {
	for i := 0; i < n; i++ {
		fyne.Do(func() { b.w.Canvas().Refresh(b.w.Content()) })
		select {
		case <-b.hooks.frames:
		case <-time.After(2 * time.Second):
			return
		}
	}
	time.Sleep(200 * time.Millisecond)
	b.drain()
}

func (b *bench) drain() {
	for {
		select {
		case <-b.hooks.frames:
		case <-b.inputs:
		default:
			return
		}
	}
}

// frameAfter waits for the first frame whose painting started after t.
func (b *bench) frameAfter(t time.Time) (frame, bool) {
	timeout := time.After(b.frameWait)
	for {
		select {
		case f := <-b.hooks.frames:
			if f.Paint.After(t) {
				return f, true
			}
		case <-timeout:
			return frame{}, false
		}
	}
}

// measure runs act on the main goroutine and times it to the next frame.
func (b *bench) measure(act func()) Sample {
	b.drain()
	var t0, t1 time.Time
	var st struct {
		layout, hl, edit time.Duration
		hlLines, objs    int
	}
	fyne.DoAndWait(func() {
		t0 = time.Now()
		act()
		t1 = time.Now()
		if b.ed != nil {
			st.layout, st.hl, st.edit = b.ed.Stats.Layout, b.ed.Stats.HL, b.ed.Stats.EditApply
			st.hlLines, st.objs = b.ed.Stats.HLLines, b.ed.Stats.TextObjs
		}
	})
	f, ok := b.frameAfter(t1)
	if !ok {
		b.res.Notes = append(b.res.Notes, "no frame after action")
		return Sample{}
	}
	s := Sample{
		Latency: ms(f.SwapEnd.Sub(t0)), Handler: ms(t1.Sub(t0)), Wait: ms(f.Paint.Sub(t1)),
		Paint: ms(f.SwapStart.Sub(f.Paint)), Swap: ms(f.SwapEnd.Sub(f.SwapStart)),
		Layout: ms(st.layout), HL: ms(st.hl), HLLines: st.hlLines, EditApply: ms(st.edit), TextObjs: st.objs,
	}
	s.Proc = s.Handler + s.Paint + s.Swap
	return s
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
		s := b.measure(func() {
			t := time.Now()
			raw, err := os.ReadFile(b.file)
			if err != nil {
				panic(err)
			}
			tRead = time.Since(t)
			t = time.Now()
			b.ed.SetText(string(raw))
			tSplit = time.Since(t)
			b.ed.Refresh()
		})
		if i == 0 {
			b.res.Values["read_ms"] = ms(tRead)
			b.res.Values["split_ms"] = ms(tSplit)
			b.res.Values["cold_latency_ms"] = s.Latency
		}
		b.res.Lines = len(b.ed.buf.Lines)
		b.res.Samples = append(b.res.Samples, s)
		time.Sleep(100 * time.Millisecond)
		if i+1 < n {
			b.measure(func() { b.ed.SetText(""); b.ed.Refresh() })
		}
	}
}

// placeCaret puts the caret(s) for the typing tests.
func (b *bench) placeCaret(pos string, cursors int) {
	fyne.DoAndWait(func() {
		b.ed.SetText(b.text)
		b.res.Lines = len(b.ed.buf.Lines)
		lines := b.ed.buf.Lines
		start := len(lines) - 1
		if pos == "mid" {
			// A line inside a function body near the middle.
			for start = len(lines) / 2; start < len(lines); start++ {
				// Real Go code (the middle of the generated file is a cgo C preamble).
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
		// Primary is the first cursor, so the view shows the start of the block.
		cs = append(cs[1:], cs[0])
		b.ed.SetCursors(cs)
		b.ed.revealHead()
		b.ed.scrollY = max(0, float32(start-10)*b.ed.lineH)
		b.w.Canvas().Focus(b.ed)
		b.ed.Refresh()
	})
	b.settle(10)
}

// E2/E5: typing driven in-process. Each keystroke is posted to the main loop
// at a random phase of the 60 Hz tick, so Latency includes the wait for the
// next tick like a real key would, and Proc is the work alone.
func (b *bench) typing(n int, pos string, cursors int) {
	b.load()
	b.placeCaret(pos, cursors)
	word := "x := foo(bar, 42) // typed "
	for i := 0; i < n; i++ {
		c := rune(word[i%len(word)])
		var s Sample
		if i%40 == 39 {
			s = b.measure(func() { b.ed.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn}) })
		} else {
			s = b.measure(func() { b.ed.TypedRune(c) })
		}
		b.res.Samples = append(b.res.Samples, s)
		time.Sleep(time.Duration(20+rand.Intn(17)) * time.Millisecond)
	}
	fyne.DoAndWait(func() { b.res.Values = map[string]float64{"cursors": float64(len(b.ed.cursors))} })
}

// E2 with real X key events from xdotool: the handler runs inside the tick's
// event poll, so Latency here = handler start -> swap (no tick wait visible).
func (b *bench) xtype(n int, pos string) {
	b.load()
	b.placeCaret(pos, 1)
	b.xfocus()
	b.drain()
	text := strings.Repeat("abcdefghij", n/10+1)[:n]
	cmd := exec.Command("xdotool", "type", "--delay", "45", text)
	if err := cmd.Start(); err != nil {
		b.res.Notes = append(b.res.Notes, "xdotool: "+err.Error())
		return
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	b.collectInputs(n, done)
}

func (b *bench) xfocus() {
	_ = exec.Command("xdotool", "search", "--name", "Fyne editor spike", "windowactivate", "--sync").Run()
	_ = exec.Command("xdotool", "search", "--name", "Fyne editor spike", "windowfocus", "--sync").Run()
	_ = exec.Command("xdotool", "mousemove", "900", "500").Run()
	time.Sleep(300 * time.Millisecond)
}

// collectInputs pairs input handler calls (from OnInput) with the frame after.
func (b *bench) collectInputs(n int, done chan struct{}) {
	var pending [][2]time.Time
	var frames []frame
	for {
		select {
		case in := <-b.inputs:
			pending = append(pending, in)
		case f := <-b.hooks.frames:
			frames = append(frames, f)
			for len(pending) > 0 && f.Paint.After(pending[0][1]) {
				in := pending[0]
				pending = pending[1:]
				s := Sample{
					Latency: ms(f.SwapEnd.Sub(in[0])), Handler: ms(in[1].Sub(in[0])), Wait: ms(f.Paint.Sub(in[1])),
					Paint: ms(f.SwapStart.Sub(f.Paint)), Swap: ms(f.SwapEnd.Sub(f.SwapStart)),
				}
				s.Proc = s.Handler + s.Paint + s.Swap
				b.res.Samples = append(b.res.Samples, s)
			}
		case <-done:
			time.Sleep(300 * time.Millisecond)
			b.res.Values = map[string]float64{"inputs_seen": float64(len(b.res.Samples))}
			return
		}
	}
}

// E3: scrolling, one step per frame, driven in-process.
func (b *bench) scroll(n int, step string) {
	b.load()
	fyne.DoAndWait(func() { b.ed.SetText(b.text); b.res.Lines = len(b.ed.buf.Lines); b.ed.Refresh() })
	b.settle(5)
	var lh, h float32
	fyne.DoAndWait(func() { lh, h = b.ed.LineHeight(), b.ed.Size().Height })
	blank := 0
	checks := 0
	for i := 0; i < n; i++ {
		var s Sample
		switch step {
		case "wheel": // 3 lines per notch, one notch per frame
			s = b.measure(func() { b.ed.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.Delta{DY: -3 * lh}}) })
		case "page": // a whole new screen every frame
			s = b.measure(func() { b.ed.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.Delta{DY: -h}}) })
		case "jump": // scrollbar drag to random places
			y := rand.Float32() * float32(b.res.Lines) * lh
			s = b.measure(func() { b.ed.ScrollTo(y) })
		}
		b.res.Samples = append(b.res.Samples, s)
		if i%25 == 24 {
			checks++
			blank += b.blankRows()
		}
	}
	b.res.Values = map[string]float64{"blank_rows": float64(blank), "blank_checks": float64(checks)}
}

// blankRows captures the window and counts visible rows that should show text
// but have no non-background pixels in the text area.
func (b *bench) blankRows() int {
	blank := 0
	img := b.grab()
	if img == nil {
		return -1
	}
	fyne.DoAndWait(func() {
		scale := float32(img.Bounds().Dx()) / b.w.Canvas().Size().Width
		e := b.ed
		first := int(e.scrollY / e.lineH)
		for l := first; l < len(e.buf.Lines); l++ {
			y0 := float32(l)*e.lineH - e.scrollY
			if y0+e.lineH > e.Size().Height {
				break
			}
			if y0 < 0 || strings.TrimSpace(e.buf.Lines[l]) == "" {
				continue
			}
			// Only the part of the line that is visible horizontally.
			x0 := e.textOriginX() + e.colX(e.buf.Lines[l], len(e.buf.Lines[l])-len(strings.TrimLeft(e.buf.Lines[l], " \t")))
			if x0 > e.Size().Width-20 {
				continue
			}
			if !inked(img, int(x0*scale), int(y0*scale), int(e.Size().Width*scale), int((y0+e.lineH)*scale)) {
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

// E3 with real wheel events from xdotool (button 5 = wheel down).
func (b *bench) xscroll(n int) {
	b.load()
	fyne.DoAndWait(func() { b.ed.SetText(b.text); b.res.Lines = len(b.ed.buf.Lines); b.ed.Refresh() })
	b.settle(5)
	b.xfocus()
	b.drain()
	cmd := exec.Command("xdotool", "click", "--repeat", fmt.Sprint(n), "--delay", "16", "5")
	if err := cmd.Start(); err != nil {
		b.res.Notes = append(b.res.Notes, "xdotool: "+err.Error())
		return
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	b.collectInputs(n, done)
	b.res.Values["blank_rows"] = float64(b.blankRows())
}

// Reference: Fyne's own widget.Entry with the same file. It is slow enough
// that each step is logged to stderr and the run is capped (-n keystrokes).
func (b *bench) entry(en *widget.Entry, n int) {
	b.load()
	b.frameWait = 8 * time.Minute
	logf := func(f string, a ...any) { fmt.Fprintf(os.Stderr, "entry: "+f+"\n", a...) }
	s := b.measure(func() { en.SetText(b.text) })
	logf("SetText handler %.0f ms, first frame after %.0f ms (paint %.0f, swap %.0f)", s.Handler, s.Latency, s.Paint, s.Swap)
	b.res.Values = map[string]float64{"open_latency_ms": s.Latency, "open_handler_ms": s.Handler, "open_paint_ms": s.Paint}
	fyne.DoAndWait(func() {
		b.w.Canvas().Focus(en)
		en.CursorRow = 25000
		en.CursorColumn = 0
		en.Refresh()
	})
	for i := 0; i < n; i++ {
		s := b.measure(func() { en.TypedRune('x') })
		logf("keystroke %d: latency %.0f ms (handler %.0f, paint %.0f)", i, s.Latency, s.Handler, s.Paint)
		b.res.Samples = append(b.res.Samples, s)
	}
	var lines int
	fyne.DoAndWait(func() { lines = strings.Count(en.Text, "\n") + 1 })
	b.res.Lines = lines
}

func (b *bench) screenshot(path string) {
	b.load()
	fyne.DoAndWait(func() {
		e := b.ed
		e.SetText(b.text)
		b.res.Lines = len(e.buf.Lines)
		// Find a function with a few lines to select and put cursors on.
		l := 1200
		for ; l < len(e.buf.Lines); l++ {
			if strings.HasPrefix(e.buf.Lines[l], "func ") {
				break
			}
		}
		e.scrollY = float32(l-5) * e.lineH
		var cs []Cursor
		for i := 1; i <= 4; i++ {
			p := Pos{l + i, len(e.buf.Lines[l+i])}
			cs = append(cs, Cursor{Anchor: p, Head: p, Goal: -1})
		}
		cs = append(cs, Cursor{Anchor: Pos{l + 8, 1}, Head: Pos{l + 10, 6}, Goal: -1})
		e.SetCursors(cs)
		b.w.Canvas().Focus(e)
		e.Refresh()
	})
	b.settle(5)
	b.capture(path)
}

func (b *bench) capture(path string) {
	if path == "" {
		return
	}
	img := b.grab()
	if img == nil {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		b.res.Notes = append(b.res.Notes, err.Error())
		return
	}
	defer f.Close()
	_ = png.Encode(f, img)
}

// grab takes a screenshot of the window from the X server with ImageMagick's
// import. Fyne's Canvas.Capture reads the GL front buffer, which is black
// under Xvfb + llvmpipe. Must not be called on the main goroutine.
func (b *bench) grab() image.Image {
	out, err := exec.Command("sh", "-c", `import -window "$(xdotool search --name 'Fyne editor spike' | head -1)" png:-`).Output()
	if err != nil {
		b.res.Notes = append(b.res.Notes, "import: "+err.Error())
		return nil
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		b.res.Notes = append(b.res.Notes, "decode: "+err.Error())
		return nil
	}
	return img
}

// --- stats --------------------------------------------------------------------

// statsMain reads RESULT lines (one per run) and prints, for each field, the
// median across runs of the per-run p50/p95/max, and the worst run.
func statsMain(args []string) {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	fields := fs.String("fields", "latency,proc,handler,paint,swap,layout,hl,objs", "fields")
	_ = fs.Parse(args)
	var runs []Result
	for _, p := range fs.Args() {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(l, "RESULT ") {
				var r Result
				if json.Unmarshal([]byte(l[7:]), &r) == nil {
					runs = append(runs, r)
				}
			}
		}
	}
	if len(runs) == 0 {
		fmt.Println("no runs")
		return
	}
	fmt.Printf("mode=%s runs=%d window=%s lines=%d samples/run=%d\n", runs[0].Mode, len(runs), runs[0].Window, runs[0].Lines, len(runs[0].Samples))
	for _, f := range strings.Split(*fields, ",") {
		var p50s, p95s, maxs []float64
		for _, r := range runs {
			var v []float64
			for _, s := range r.Samples {
				v = append(v, field(s, f))
			}
			if len(v) == 0 {
				continue
			}
			sort.Float64s(v)
			p50s = append(p50s, pct(v, 50))
			p95s = append(p95s, pct(v, 95))
			maxs = append(maxs, v[len(v)-1])
		}
		if len(p50s) == 0 {
			continue
		}
		sort.Float64s(p50s)
		sort.Float64s(p95s)
		sort.Float64s(maxs)
		fmt.Printf("  %-8s p50 %7.2f (worst run %7.2f)   p95 %7.2f (worst run %7.2f)   max %7.2f (worst run %7.2f) ms\n", f,
			pct(p50s, 50), p50s[len(p50s)-1], pct(p95s, 50), p95s[len(p95s)-1], pct(maxs, 50), maxs[len(maxs)-1])
	}
	keys := map[string][]float64{}
	for _, r := range runs {
		for k, v := range r.Values {
			keys[k] = append(keys[k], v)
		}
		for _, n := range r.Notes {
			fmt.Println("  note:", n)
		}
	}
	var names []string
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		v := keys[k]
		sort.Float64s(v)
		fmt.Printf("  %-16s median %8.2f  worst %8.2f  (all %v)\n", k, pct(v, 50), v[len(v)-1], v)
	}
}

func field(s Sample, f string) float64 {
	switch f {
	case "latency":
		return s.Latency
	case "proc":
		return s.Proc
	case "handler":
		return s.Handler
	case "wait":
		return s.Wait
	case "paint":
		return s.Paint
	case "swap":
		return s.Swap
	case "layout":
		return s.Layout
	case "hl":
		return s.HL
	case "edit":
		return s.EditApply
	case "objs":
		return float64(s.TextObjs)
	}
	return 0
}

// pct is the nearest-rank percentile of sorted v.
func pct(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	i := int(float64(len(v))*p/100+0.5) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(v) {
		i = len(v) - 1
	}
	return v[i]
}

// rss returns the current and peak resident set size in MB (Linux).
func rss() (cur, peak float64) {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, 0
	}
	for _, l := range strings.Split(string(raw), "\n") {
		var kb float64
		if n, _ := fmt.Sscanf(l, "VmRSS: %f kB", &kb); n == 1 {
			cur = kb / 1024
		}
		if n, _ := fmt.Sscanf(l, "VmHWM: %f kB", &kb); n == 1 {
			peak = kb / 1024
		}
	}
	return cur, peak
}
