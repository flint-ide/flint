// Command terminal is a throwaway Gio app: a terminal built from charm.land/cvt (VT parser and
// screen model) and a hand-written Gio renderer, running bash on a pty. It also has benchmark
// modes for the Gio terminal spike (T1-T5). Not linked into Flint.
package main

import (
	"flag"
	"fmt"
	"image"
	"io"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"charm.land/cvt"
	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	uv "github.com/charmbracelet/ultraviolet"
)

var (
	benchCmd   = flag.String("bench", "", "run this shell command, print ms until parsed and until the UI is idle, exit")
	latN       = flag.Int("lat", 0, "keystroke latency test: print N lines first, then inject 200 chars into cat")
	latX       = flag.Int("latx", 0, "like -lat, but wait for 200 real (xdotool) keystrokes")
	command    = flag.String("c", "", "run this shell command interactively (default: bash -l)")
	width      = flag.Float64("w", 1200, "window width")
	height     = flag.Float64("h", 700, "window height")
	fontPx     = flag.Float64("font", 14, "font size in px")
	dump       = flag.String("dump", "", "no window: run this command on a pty, print the screen model")
	parseBench = flag.String("parsebench", "", "no window, no pty: feed 'seq' or a file to the emulator and time it")
	synth      = flag.String("synth", "", "benchmark like -bench but with a built-in byte source and no shell or pty (works on Windows): seq:N | dense:MB | file:PATH")
)

// uiScale is SPIKE_UISCALE (default 1): an extra scale on top of the OS scale, applied to the font
// and the window size, so that a 1x display can draw the workload of a 2x one (phase 0b).
var uiScale = func() float32 {
	if v, err := strconv.ParseFloat(os.Getenv("SPIKE_UISCALE"), 32); err == nil && v > 0 {
		return float32(v)
	}
	return 1
}()

const pad = 4

func main() {
	flag.Parse()
	if *synth != "" && *benchCmd == "" {
		*benchCmd = "(synth) " + *synth // every bench path below keys on -bench
	}
	if *dump != "" {
		runDump(*dump)
		return
	}
	if *parseBench != "" {
		runParseBench(*parseBench)
		return
	}
	go func() {
		run()
		os.Exit(0)
	}()
	app.Main()
}

// frameStat is one rendered frame as seen by the window goroutine.
type frameStat struct {
	start  time.Time
	layout time.Duration // snapshot + ops
	frame  time.Duration // e.Frame: GPU render + present
	// present is the time until a no-op posted with Window.Run ran on the platform thread after
	// e.Frame: on X11/Wayland e.Frame has already swapped (about 0); on Windows and macOS Gio
	// acknowledges the frame before it presents it, so this is the wait for the present call.
	present time.Duration
}

type ptrState struct {
	down      bool
	button    pointer.Buttons
	lastClick time.Time
	lastCell  [2]int
	clicks    int
	selecting bool
	mouseRep  bool
}

func run() {
	w := new(app.Window)
	w.Option(app.Title("terminal spike"), app.Size(unit.Dp(float32(*width)*uiScale), unit.Dp(float32(*height)*uiScale)))
	rend := NewRenderer(float32(*fontPx))
	curScale := float32(1)
	var pxPerDp float32
	var (
		sess      *Session
		ops       op.Ops
		frame     *Frame
		tag       = new(int)
		focused   bool
		first     = true
		ps        ptrState
		lastGen   uint64 = ^uint64(0)
		lastOff          = -1
		lastFoc          = false
		stats     []frameStat
		lastStart time.Time
		maxGap    time.Duration
		finalGen  uint64
		benchDone bool
		pending   []time.Time // latx: keystrokes waiting for their echo frame
		latxVals  []float64
		prevHash  []uint64
		frameGen  atomic.Uint64
		frameEnd  atomic.Int64
		latInit   bool
	)
	mods := key.ModCtrl | key.ModShift | key.ModAlt | key.ModSuper
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return
		case app.FrameEvent:
			t0 := time.Now()
			if !lastStart.IsZero() && sess != nil && !benchDone {
				if g := t0.Sub(lastStart); g > maxGap && len(stats) > 2 {
					maxGap = g
				}
			}
			lastStart = t0
			pxPerDp = e.Metric.PxPerDp
			if sc := e.Metric.PxPerDp * uiScale; sc != curScale && sess == nil {
				// The OS scale is known at the first frame: size the font in dp, not px.
				curScale = sc
				rend = NewRenderer(float32(*fontPx) * sc)
			}
			gtx := app.NewContext(&ops, e)
			cols := int(float32(e.Size.X-2*pad) / rend.CellW)
			rows := (e.Size.Y - 2*pad) / rend.CellH
			if sess == nil {
				var argv []string
				switch {
				case *benchCmd != "":
					argv = []string{"bash", "-c", *benchCmd}
				case *synth != "":
					argv = nil
				case *latN > 0:
					argv = []string{"bash", "-c", fmt.Sprintf("seq 1 %d; echo FILLED; exec cat", *latN)}
				case *latX > 0:
					argv = []string{"bash", "-c", fmt.Sprintf("seq 1 %d; echo FILLED; exec cat", *latX)}
				case *command != "":
					argv = []string{"bash", "-c", *command}
				default:
					argv = []string{"bash", "-l"}
				}
				var err error
				if *synth != "" {
					var src *synthSource
					if src, err = newSynth(*synth); err == nil {
						sess, err = NewSessionSource(cols, rows, src, w.Invalidate)
					}
				} else {
					sess, err = NewSession(cols, rows, argv, w.Invalidate)
				}
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				sess.Start()
				if *benchCmd != "" {
					go benchWatch(sess, &finalGen)
				}
				if *latN > 0 {
					go latencyTest(sess, w, &frameGen, &frameEnd)
				}
			} else {
				sess.Resize(cols, rows)
			}

			// ---- input
			area := clip.Rect(image.Rectangle{Max: e.Size}).Push(gtx.Ops)
			event.Op(gtx.Ops, tag)
			pointer.CursorText.Add(gtx.Ops)
			key.InputHintOp{Tag: tag, Hint: key.HintAny}.Add(gtx.Ops)
			area.Pop()
			if first {
				gtx.Execute(key.FocusCmd{Tag: tag})
				first = false
			}
			filters := []event.Filter{
				key.FocusFilter{Target: tag},
				key.Filter{Focus: tag, Optional: mods},
				key.Filter{Focus: tag, Name: key.NameTab, Optional: mods},
				pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll,
					ScrollY: pointer.ScrollRange{Min: -10000, Max: 10000}},
				transfer.TargetFilter{Target: tag, Type: "application/text"},
			}
			for {
				ev, ok := gtx.Event(filters...)
				if !ok {
					break
				}
				switch ev := ev.(type) {
				case key.FocusEvent:
					focused = ev.Focus
				case key.EditEvent:
					if ev.Text != "" {
						sess.SendText(ev.Text)
						if *latX > 0 {
							pending = append(pending, time.Now())
						}
					}
				case key.Event:
					if ev.State != key.Press {
						continue
					}
					if ev.Modifiers.Contain(key.ModCtrl|key.ModShift) && (ev.Name == "C" || ev.Name == "V") {
						if ev.Name == "C" {
							if t := sess.SelectionText(); t != "" {
								gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(t))})
							}
						} else {
							gtx.Execute(clipboard.ReadCmd{Tag: tag})
						}
						continue
					}
					if k, ok := mapKey(ev); ok {
						sess.SendKey(k)
						if *latX > 0 {
							pending = append(pending, time.Now())
						}
					}
				case transfer.DataEvent:
					if rc := ev.Open(); rc != nil {
						b, _ := io.ReadAll(rc)
						rc.Close()
						sess.Paste(string(b))
					}
				case pointer.Event:
					handlePointer(sess, rend, &ps, ev)
				}
			}

			// ---- draw
			gen := sess.gen.Load()
			if frame == nil || gen != lastGen || frame.Off != lastOff || focused != lastFoc || frame.Cols != cols || frame.Rows != rows {
				frame = sess.Snapshot(frame, true)
				lastGen, lastOff, lastFoc = frame.Gen, frame.Off, focused
			}
			paint.Fill(gtx.Ops, defBg)
			st := op.Offset(image.Pt(pad, pad)).Push(gtx.Ops)
			rend.Layout(gtx.Ops, frame, focused)
			st.Pop()
			drawScrollbar(gtx.Ops, e.Size, frame, rend)
			tl := time.Now()
			e.Frame(gtx.Ops)
			t2 := time.Now()
			var present time.Duration
			if *benchCmd != "" {
				w.Run(func() {})
				present = time.Since(t2)
			}
			stats = append(stats, frameStat{t0, tl.Sub(t0), t2.Sub(tl), present})
			frameGen.Store(frame.Gen)
			frameEnd.Store(t2.UnixNano())

			// latx: attribute a changed frame to the oldest keystroke still waiting
			if *latX > 0 && len(pending) > 0 {
				changed := len(prevHash) != len(frame.Hash)
				for i := range prevHash {
					if !changed && prevHash[i] != frame.Hash[i] {
						changed = true
					}
				}
				if changed && time.Since(pending[0]) > 0 && frame.Gen > 0 {
					for _, p := range pending {
						latxVals = append(latxVals, float64(t2.Sub(p).Microseconds())/1000)
					}
					pending = pending[:0]
				}
			}
			prevHash = append(prevHash[:0], frame.Hash...)
			if *latX > 0 && len(latxVals) >= 150 && !latInit {
				latInit = true
				fmt.Printf("LATX n=%d key_to_frame_done_ms p50=%.1f p95=%.1f max=%.1f\n", len(latxVals), pct(latxVals, 50), pct(latxVals, 95), pct(latxVals, 100))
				os.Exit(0)
			}

			// bench: the UI is idle when a frame showing the final content has been presented
			if *benchCmd != "" && !benchDone && sess.parsedAll.Load() && finalGen != 0 && frame.Gen >= finalGen {
				benchDone = true
				idle := time.Since(sess.startT)
				var fr, ly, pr, gp []float64
				for i, s := range stats {
					fr = append(fr, float64((s.layout+s.frame+s.present).Microseconds())/1000)
					ly = append(ly, float64(s.layout.Microseconds())/1000)
					pr = append(pr, float64(s.present.Microseconds())/1000)
					if i > 0 {
						gp = append(gp, float64(s.start.Sub(stats[i-1].start).Microseconds())/1000)
					}
				}
				fmt.Printf("RESULT ms=%.0f ui_idle_ms=%.0f firstbyte_ms=%.0f bytes=%d cols=%d rows=%d frames=%d frame_ms p50=%.1f p95=%.1f max=%.1f layout_ms p50=%.1f max=%.1f max_frame_gap_ms=%.1f rows_laid=%d rows_replayed_total=%d\n",
					float64(sess.lastParse.Load())/1e6, float64(idle.Microseconds())/1000,
					float64(sess.firstByte.Load())/1e6, sess.bytes.Load(), cols, rows, len(stats),
					pct(fr, 50), pct(fr, 95), pct(fr, 100), pct(ly, 50), pct(ly, 100), float64(maxGap.Microseconds())/1000,
					rend.TotalLaid, rend.TotalFrame*rows-rend.TotalLaid)
				// phase 0b: where and how it ran, and the pacing of the frames
				fmt.Printf("PLATFORM os=%s/%s px_per_dp=%.2f ui_scale=%.2f win=%dx%d font_px=%.0f present_ms p50=%.2f p95=%.2f gap_ms p50=%.1f p95=%.1f source=%q\n",
					runtime.GOOS, runtime.GOARCH, pxPerDp, uiScale, e.Size.X, e.Size.Y, float32(*fontPx)*curScale,
					pct(pr, 50), pct(pr, 95), pct(gp, 50), pct(gp, 95), *benchCmd)
				os.Exit(0)
			}
			if *latN > 0 || *latX > 0 {
				latPtr = &stats
			}
		}
	}
}

var latPtr *[]frameStat

// benchWatch waits until the pty hit EOF and everything is parsed, then records the generation the
// UI has to reach.
func benchWatch(s *Session, final *uint64) {
	<-s.Done
	atomic.StoreUint64(final, s.gen.Load())
	s.Invalidate()
}

// latencyTest mirrors the Fyne spike: after the output of N lines has gone quiet it injects 200
// characters one at a time into cat and reports keystroke -> echo parsed and keystroke -> frame presented.
func latencyTest(s *Session, w *app.Window, frameGen *atomic.Uint64, frameEnd *atomic.Int64) {
	last := int64(-1)
	for {
		time.Sleep(500 * time.Millisecond)
		b := s.bytes.Load()
		if b == last && b > 0 {
			break
		}
		last = b
	}
	td := time.Now()
	waitFrame := func(minGen uint64, limit time.Duration) time.Time {
		dl := time.Now().Add(limit)
		for time.Now().Before(dl) {
			if frameGen.Load() >= minGen {
				return time.Unix(0, frameEnd.Load())
			}
			time.Sleep(100 * time.Microsecond)
		}
		return time.Now()
	}
	w.Invalidate()
	waitFrame(s.gen.Load(), 60*time.Second)
	drain := time.Since(td)
	var parse, frame []float64
	for i := 0; i < 200; i++ {
		time.Sleep(50 * time.Millisecond)
		g0 := s.gen.Load()
		t0 := time.Now()
		s.SendText("x")
		for s.gen.Load() == g0 {
			time.Sleep(50 * time.Microsecond)
		}
		t1 := time.Now()
		g1 := s.gen.Load()
		t2 := waitFrame(g1, 10*time.Second)
		parse = append(parse, float64(t1.Sub(t0).Microseconds())/1000)
		frame = append(frame, float64(t2.Sub(t0).Microseconds())/1000)
	}
	fmt.Printf("LATDRAIN ms=%.0f (UI still busy after the output went quiet)\n", float64(drain.Microseconds())/1000)
	fmt.Printf("LAT lines=%d echo_parsed_ms p50=%.1f p95=%.1f max=%.1f | key_to_frame_done_ms p50=%.1f p95=%.1f max=%.1f\n",
		*latN, pct(parse, 50), pct(parse, 95), pct(parse, 100), pct(frame, 50), pct(frame, 95), pct(frame, 100))
	os.Exit(0)
}

func pct(v []float64, p int) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	i := (len(s)*p + 99) / 100
	if i >= len(s) {
		i = len(s) - 1
	}
	if i < 0 {
		i = 0
	}
	return s[i]
}

func cellAt(r *Renderer, f32p f32.Point, cols, rows int) (int, int) {
	x := int((f32p.X - pad) / r.CellW)
	y := int((f32p.Y - pad) / float32(r.CellH))
	x = max(0, min(cols-1, x))
	y = max(0, min(rows-1, y))
	return x, y
}

func handlePointer(s *Session, r *Renderer, ps *ptrState, ev pointer.Event) {
	s.mu.Lock()
	cols, rows := s.cols, s.rows
	sbLen := s.em.ScrollbackLen()
	off := s.off
	s.mu.Unlock()
	cx, cy := cellAt(r, ev.Position, cols, rows)
	tracking, alt, _ := s.ModeInfo()
	shift := ev.Modifiers.Contain(key.ModShift)
	report := tracking && !shift
	btn := func(b pointer.Buttons) cvt.MouseButton {
		switch {
		case b.Contain(pointer.ButtonPrimary):
			return cvt.MouseLeft
		case b.Contain(pointer.ButtonTertiary):
			return cvt.MouseMiddle
		case b.Contain(pointer.ButtonSecondary):
			return cvt.MouseRight
		}
		return cvt.MouseNone
	}
	abs := sbLen - off + cy
	switch ev.Kind {
	case pointer.Scroll:
		n := int(ev.Scroll.Y / float32(r.CellH))
		if n == 0 {
			if ev.Scroll.Y > 0 {
				n = 1
			} else if ev.Scroll.Y < 0 {
				n = -1
			}
		}
		if os.Getenv("GIO_TERM_LOG") != "" {
			fmt.Fprintf(os.Stderr, "scroll raw=%v lines=%d\n", ev.Scroll.Y, n)
		}
		if report {
			b := cvt.MouseWheelUp
			if n > 0 {
				b = cvt.MouseWheelDown
			}
			for i := 0; i < abs32(n); i++ {
				s.SendMouse(cvt.MouseWheel{X: cx, Y: cy, Button: b})
			}
		} else if alt { // alternate screen without mouse reporting: wheel becomes cursor keys, like xterm
			code := uv.KeyUp
			if n > 0 {
				code = uv.KeyDown
			}
			for i := 0; i < abs32(n)*3; i++ {
				s.SendKey(uv.KeyPressEvent{Code: code})
			}
		} else {
			s.Scroll(-n * 3)
		}
	case pointer.Press:
		ps.down, ps.button = true, ev.Buttons
		if report {
			ps.mouseRep = true
			s.SendMouse(cvt.MouseClick{X: cx, Y: cy, Button: btn(ev.Buttons)})
			return
		}
		ps.mouseRep = false
		// ctrl+click opens a link
		if ev.Modifiers.Contain(key.ModCtrl) {
			if u := s.linkAt(abs, cx); u != "" {
				fmt.Fprintln(os.Stderr, "OPEN LINK", u)
				return
			}
		}
		if !ev.Buttons.Contain(pointer.ButtonPrimary) {
			return
		}
		now := time.Now()
		if now.Sub(ps.lastClick) < 400*time.Millisecond && ps.lastCell == [2]int{cx, abs} {
			ps.clicks++
		} else {
			ps.clicks = 1
		}
		ps.lastClick, ps.lastCell = now, [2]int{cx, abs}
		switch ps.clicks {
		case 1:
			s.SetSel(Selection{Active: false, A: [2]int{abs, cx}, B: [2]int{abs, cx}})
			ps.selecting = true
		case 2:
			a, b := s.WordAt(abs, cx)
			s.SetSel(Selection{Active: true, A: [2]int{abs, a}, B: [2]int{abs, b}})
			ps.selecting = false
		default:
			s.SetSel(Selection{Active: true, A: [2]int{abs, 0}, B: [2]int{abs, cols - 1}})
			ps.selecting = false
		}
	case pointer.Release:
		if ps.mouseRep {
			s.SendMouse(cvt.MouseRelease{X: cx, Y: cy, Button: btn(ps.button)})
		}
		ps.down, ps.selecting, ps.mouseRep = false, false, false
	case pointer.Drag, pointer.Move:
		if ps.mouseRep && ps.down {
			s.SendMouse(cvt.MouseMotion{X: cx, Y: cy, Button: btn(ps.button)})
			return
		}
		if ps.selecting && ps.down {
			sel := s.Sel()
			sel.Active = true
			sel.B = [2]int{abs, cx}
			s.SetSel(sel)
			return
		}
		if tracking && !shift && ev.Kind == pointer.Move {
			s.SendMouse(cvt.MouseMotion{X: cx, Y: cy, Button: cvt.MouseNone})
			return
		}
		if u := s.linkAt(abs, cx); u != "" && ev.Modifiers.Contain(key.ModCtrl) {
			s.SetHover(u, true)
		} else {
			s.SetHover("", false)
		}
	}
}

func abs32(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (s *Session) linkAt(abs, col int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	sbLen := s.em.ScrollbackLen()
	var c *uv.Cell
	if abs < sbLen {
		c = s.em.Scrollback().CellAt(col, abs)
	} else {
		c = s.em.CellAt(col, abs-sbLen)
	}
	if c == nil {
		return ""
	}
	return c.Link.URL
}

func drawScrollbar(ops *op.Ops, size image.Point, f *Frame, r *Renderer) {
	if f.SbLen == 0 || f.Alt {
		return
	}
	total := f.SbLen + f.Rows
	h := size.Y
	th := max(20, h*f.Rows/total)
	top := (h - th) * (f.SbLen - f.Off) / f.SbLen
	r.rect(ops, size.X-6, top, size.X-2, top+th, defFgAlpha)
}

func mapKey(e key.Event) (uv.KeyPressEvent, bool) {
	var m uv.KeyMod
	if e.Modifiers.Contain(key.ModCtrl) {
		m |= uv.ModCtrl
	}
	if e.Modifiers.Contain(key.ModShift) {
		m |= uv.ModShift
	}
	if e.Modifiers.Contain(key.ModAlt) {
		m |= uv.ModAlt
	}
	special := map[key.Name]rune{
		key.NameLeftArrow: uv.KeyLeft, key.NameRightArrow: uv.KeyRight, key.NameUpArrow: uv.KeyUp, key.NameDownArrow: uv.KeyDown,
		key.NameReturn: uv.KeyEnter, key.NameEnter: uv.KeyEnter, key.NameEscape: uv.KeyEscape, key.NameHome: uv.KeyHome,
		key.NameEnd: uv.KeyEnd, key.NameDeleteBackward: uv.KeyBackspace, key.NameDeleteForward: uv.KeyDelete,
		key.NamePageUp: uv.KeyPgUp, key.NamePageDown: uv.KeyPgDown, key.NameTab: uv.KeyTab,
	}
	if c, ok := special[e.Name]; ok {
		return uv.KeyPressEvent{Code: c, Mod: m}, true
	}
	if len(e.Name) >= 2 && e.Name[0] == 'F' {
		var n int
		if _, err := fmt.Sscanf(string(e.Name), "F%d", &n); err == nil && n >= 1 && n <= 12 {
			return uv.KeyPressEvent{Code: uv.KeyF1 + rune(n-1), Mod: m}, true
		}
	}
	if e.Name == key.NameSpace {
		if m&uv.ModCtrl != 0 {
			return uv.KeyPressEvent{Code: ' ', Mod: m}, true
		}
		return uv.KeyPressEvent{}, false
	}
	rs := []rune(string(e.Name))
	if len(rs) == 1 && m&(uv.ModCtrl|uv.ModAlt) != 0 {
		r := rs[0]
		if m&uv.ModCtrl == 0 && m&uv.ModShift != 0 {
			// alt+shift+letter: keep the capital
			m &^= uv.ModShift
			return uv.KeyPressEvent{Code: unicode.ToUpper(r), Text: string(unicode.ToUpper(r)), Mod: m}, true
		}
		return uv.KeyPressEvent{Code: unicode.ToLower(r), Mod: m}, true
	}
	return uv.KeyPressEvent{}, false
}
