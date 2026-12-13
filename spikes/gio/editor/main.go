// Command editor is a phase-0 spike: a code editor widget for Gio, plus the
// benchmark harness that measures it (criteria E1-E7 in ../../fyne/CRITERIA.md).
//
//	go run . gen -out testdata/big.go            # 50,000-line Go file
//	go run . run -file testdata/big.go           # interactive
//	xvfb-run -a -s "-screen 0 1920x1080x24" ./editor bench -mode open
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: editor gen|run|imetest|bench|stats [flags]")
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
		h := newHost("Gio editor spike", 1200, 800, false)
		text := sampleText
		if *file != "" {
			b, err := os.ReadFile(*file)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			text = string(b)
		}
		h.ed.SetText(text)
		h.ed.Focus()
		go func() { h.loop(); os.Exit(0) }()
		app.Main()
	case "imetest":
		imeTestMain(os.Args[2:])
	case "bench":
		benchMain(os.Args[2:])
	case "stats":
		statsMain(os.Args[2:])
	default:
		fmt.Fprintln(os.Stderr, "unknown command", os.Args[1])
		os.Exit(2)
	}
}

const sampleText = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\") // say hi\n}\n"

// generate concatenates Go standard library sources into one file of n lines
// (same generator as the Fyne spike).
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

// --- host: window, frame loop, timing ----------------------------------------

// frameRec is one frame as seen by the client goroutine.
//
//	Start     FrameEvent received (Layout begins)
//	LayoutEnd ops recorded
//	FrameEnd  e.Frame returned: Gio has run gpu.Frame (op decoding, GL command
//	          issue) and released the client; Present has NOT happened yet
//	Present   a no-op posted with w.Run after e.Frame ran on the window's
//	          platform thread: that thread is busy in ctx.Present() (EGL
//	          SwapBuffers) until the frame is handed to the X server, so this
//	          is the first moment after the swap returned
type frameRec struct {
	Gap                                 time.Duration // since the previous frame's start (0 for the first)
	Start, LayoutEnd, FrameEnd, Present time.Time
	Swap                                time.Duration // eglSwapBuffers inside e.Frame (needs the shim)
	Actions                             []int
	Stats                               Stats
	Edits                               int
}

type pending struct {
	id int
	fn func()
}

type host struct {
	w       *app.Window
	ed      *Editor
	sh      *text.Shaper
	ops     op.Ops
	measure bool
	custom  func(gtx app.FrameEvent, ops *op.Ops) // replaces the editor (reference widget)

	mu      sync.Mutex
	pending []pending
	nextID  int
	frames  chan frameRec
	size    image.Point

	pxPerDp   float32 // Gio's metric for the window (OS scale), as of the last frame
	lastGap   time.Duration
	prevFrame time.Time
	// OnFrame, when set, is called on the frame goroutine after every frame
	// with its record (the IME test screen).
	OnFrame func(frameRec)
}

func newHost(title string, w, h int, measure bool) *host {
	sh := text.NewShaper(text.WithCollection(gofont.Collection()))
	ho := &host{sh: sh, measure: measure, frames: make(chan frameRec, 256)}
	ho.ed = NewEditor(sh, font.Font{Typeface: font.Typeface(editorFont())}, 14)
	ho.w = new(app.Window)
	// SPIKE_UISCALE multiplies the window size and the font on top of the OS
	// scale: it lets a 1x display draw the workload of a 2x one (phase 0b).
	ho.w.Option(app.Title(title), app.Size(unit.Dp(float32(w)*uiScale), unit.Dp(float32(h)*uiScale)))
	return ho
}

// editorFont is the family list. go-text's fallback (fontscan) picks fonts
// by script and fontconfig substitutions, not by rune coverage alone, so
// emoji and some CJK need explicit fallbacks: with plain "Go Mono" they come
// out as tofu (see REPORT.md, E7). SPIKE_FONT overrides.
func editorFont() string {
	if f := os.Getenv("SPIKE_FONT"); f != "" {
		return f
	}
	switch runtime.GOOS {
	case "darwin": // phase 0b: untested names; override with SPIKE_FONT if CJK or emoji show as tofu
		return "Go Mono, Apple Color Emoji, PingFang SC, Hiragino Sans"
	case "windows": // phase 0b: untested names; override with SPIKE_FONT
		return "Go Mono, Segoe UI Emoji, Microsoft YaHei, Yu Gothic"
	}
	return "Go Mono, Noto Color Emoji, WenQuanYi Micro Hei"
}

// uiScale is SPIKE_UISCALE (default 1): an extra scale factor on top of the OS
// scale. Leave it unset to measure the real display.
var uiScale = func() float32 {
	if v, err := strconv.ParseFloat(os.Getenv("SPIKE_UISCALE"), 32); err == nil && v > 0 {
		return float32(v)
	}
	return 1
}()

// post queues fn to run at the start of the next frame's Layout and returns
// its id.
func (h *host) post(fn func()) int {
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	h.pending = append(h.pending, pending{id, fn})
	h.mu.Unlock()
	h.w.Invalidate()
	return id
}

func (h *host) loop() {
	for {
		switch e := h.w.Event().(type) {
		case app.DestroyEvent:
			if e.Err != nil {
				fmt.Fprintln(os.Stderr, e.Err)
			}
			return
		case app.FrameEvent:
			var fr frameRec
			fr.Start = time.Now()
			if !h.prevFrame.IsZero() {
				fr.Gap = fr.Start.Sub(h.prevFrame)
			}
			h.prevFrame = fr.Start
			h.size = e.Size
			h.pxPerDp = e.Metric.PxPerDp
			if sc := e.Metric.PxPerDp * uiScale; sc != h.ed.scale {
				h.ed.SetScale(sc)
			}
			h.mu.Lock()
			ps := h.pending
			h.pending = nil
			h.mu.Unlock()
			for _, p := range ps {
				h.ed.actions = append(h.ed.actions, p.fn)
				fr.Actions = append(fr.Actions, p.id)
			}
			h.ops.Reset()
			if h.custom != nil {
				for _, p := range ps {
					p.fn()
				}
				h.custom(e, &h.ops)
			} else {
				gtx := app.NewContext(&h.ops, e)
				h.ed.Layout(gtx)
				fr.Stats = h.ed.Stats
				fr.Edits = h.ed.ime.EditEvents
			}
			fr.LayoutEnd = time.Now()
			sw0 := swapTotal()
			e.Frame(&h.ops)
			if sw0 >= 0 {
				fr.Swap = swapTotal() - sw0
			} else {
				fr.Swap = -1
			}
			fr.FrameEnd = time.Now()
			if h.measure {
				h.w.Run(func() {})
			}
			fr.Present = time.Now()
			select {
			case h.frames <- fr:
			default:
			}
			if h.OnFrame != nil {
				h.OnFrame(fr)
			}
		}
	}
}

// Sample is one measured interaction, in ms.
type Sample struct {
	Latency float64 `json:"latency"` // action posted (or X event flushed) -> present returned
	Wait    float64 `json:"wait"`    // action posted -> frame start
	Layout  float64 `json:"layout"`  // editor Layout: events, edit, highlight, shaping, op recording
	Frame   float64 `json:"frame"`   // e.Frame: Gio GPU frame (ops -> GL commands)
	Present float64 `json:"present"` // after e.Frame until the w.Run marker ran (0 on X11: Frame is synchronous there)
	Swap    float64 `json:"swap"`    // eglSwapBuffers, part of Frame (-1 without bench/swapshim.so)
	Proc    float64 `json:"proc"`    // Layout + Frame + Present: work, no wait
	HL      float64 `json:"hl"`
	Shape   float64 `json:"shape"`
	Shaped  int     `json:"shaped"`
	Groups  int     `json:"groups"`
	Gap     float64 `json:"gap"` // start of the previous frame -> start of this one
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

func sampleOf(t0 time.Time, f frameRec) Sample {
	return Sample{
		Latency: ms(f.Present.Sub(t0)), Wait: ms(f.Start.Sub(t0)),
		Layout: ms(f.LayoutEnd.Sub(f.Start)), Frame: ms(f.FrameEnd.Sub(f.LayoutEnd)),
		Present: ms(f.Present.Sub(f.FrameEnd)), Proc: ms(f.Present.Sub(f.Start)),
		Swap: ms(f.Swap), HL: ms(f.Stats.HL), Shape: ms(f.Stats.Shape), Shaped: f.Stats.Shaped, Groups: f.Stats.Groups, Gap: ms(f.Gap),
	}
}

// --- stats --------------------------------------------------------------------

func statsMain(args []string) {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	fields := fs.String("fields", "latency,proc,wait,layout,frame,swap,hl,shape,groups", "fields")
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
		fmt.Printf("  %-8s p50 %7.2f (worst run %7.2f)   p95 %7.2f (worst run %7.2f)   max %7.2f (worst run %7.2f)\n", f,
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
		fmt.Printf("  %-22s median %9.2f  worst %9.2f  (all %v)\n", k, pct(v, 50), v[len(v)-1], v)
	}
}

func field(s Sample, f string) float64 {
	switch f {
	case "latency":
		return s.Latency
	case "proc":
		return s.Proc
	case "wait":
		return s.Wait
	case "layout":
		return s.Layout
	case "frame":
		return s.Frame
	case "present":
		return s.Present
	case "swap":
		return s.Swap
	case "hl":
		return s.HL
	case "shape":
		return s.Shape
	case "shaped":
		return float64(s.Shaped)
	case "groups":
		return float64(s.Groups)
	case "gap":
		return s.Gap
	}
	return 0
}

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

func savePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
