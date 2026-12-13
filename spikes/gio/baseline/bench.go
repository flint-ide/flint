package main

import (
	"encoding/json"
	"image"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
)

type benchOpts struct {
	scroll, xinput bool
	rowsPerStep    float64
	steps          int
	interval       time.Duration
}

// frameRec is one FrameEvent: t0 when the application received it, t1 after
// layout, t2 after e.Frame returned. On X11 e.Frame runs the GPU frame and
// eglSwapBuffers before it returns (app/window.go validateAndProcess, called
// through x11Window.Frame with a nil ack channel), so t2 is "frame submitted
// and swapped". first/last are the scroll steps this frame applied (0: none).
type frameRec struct {
	t0, t1, t2  time.Time
	t3          time.Time // after the Window.Run marker that follows e.Frame (== t2 when not used)
	first, last int64
}

type bench struct {
	w  *app.Window
	ui *UI
	o  benchOpts

	expand  atomic.Bool
	step    atomic.Int64 // latest requested step
	req     []time.Time  // req[k]: when step k was requested (written before step.Store(k))
	applied int64
	pending frameRec // set by beforeLayout, completed by frame

	pxPerDp   float32
	osPxPerDp float32     // Gio's metric before SPIKE_UISCALE
	size      image.Point // window size in px
	rowsSeen  atomic.Int64
	firstRow  atomic.Int64

	mu     sync.Mutex
	rec    bool
	frames []frameRec
	last   atomic.Int64 // unix ns of the last frame
}

func newBench(w *app.Window, ui *UI, o benchOpts) *bench {
	b := &bench{w: w, ui: ui, o: o, req: make([]time.Time, o.steps+2)}
	if o.scroll || o.xinput {
		go b.drive()
	}
	return b
}

// beforeLayout runs on the UI goroutine at the start of a frame: it does what the
// benchmark driver asked (expand everything, scroll to the latest requested step).
func (b *bench) beforeLayout() {
	b.pending = frameRec{}
	if b.expand.Swap(false) {
		b.ui.tree.ExpandAll()
		b.rowsSeen.Store(int64(len(b.ui.tree.rows)))
	}
	if s := b.step.Load(); s > b.applied {
		rowH := float64(b.ui.tree.rowH) * float64(b.pxPerDp)
		pos := float64(s) * b.o.rowsPerStep
		switch {
		case b.o.rowsPerStep == 0:
			pos = float64(s) * float64(len(b.ui.tree.rows)) / float64(b.o.steps)
		case b.o.rowsPerStep < 0: // control: redraw at the same rate without moving
			pos = 0
		}
		first := int(pos)
		p := &b.ui.tree.list.Position
		p.First, p.Offset, p.BeforeEnd = first, int((pos-float64(first))*rowH), true
		b.pending.first, b.pending.last = b.applied+1, s
		b.applied = s
	}
}

func (b *bench) frame(t0, t1, t2, t3 time.Time, pxPerDp float32) {
	b.pxPerDp = pxPerDp
	b.firstRow.Store(int64(b.ui.tree.list.Position.First))
	b.last.Store(t2.UnixNano())
	r := b.pending
	r.t0, r.t1, r.t2, r.t3 = t0, t1, t2, t3
	b.mu.Lock()
	if b.rec {
		b.frames = append(b.frames, r)
	}
	b.mu.Unlock()
}

func (b *bench) setRec(on bool) {
	b.mu.Lock()
	b.rec = on
	b.mu.Unlock()
}

func (b *bench) drive() {
	time.Sleep(1500 * time.Millisecond)
	b.expand.Store(true)
	b.w.Invalidate()
	for b.rowsSeen.Load() == 0 {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond)
	b.w.Invalidate()
	time.Sleep(500 * time.Millisecond)
	rows := int(b.rowsSeen.Load())

	if b.o.xinput {
		os.Stdout.WriteString("READY\n")
		b.setRec(true)
		for b.firstRow.Load() == 0 { // wait for the first wheel event to take effect
			time.Sleep(20 * time.Millisecond)
		}
		for time.Now().UnixNano()-b.last.Load() < int64(time.Second) {
			time.Sleep(50 * time.Millisecond)
		}
		b.setRec(false)
		b.report(rows, time.Time{}, 0, true)
		os.Exit(0)
	}

	b.setRec(true)
	start := time.Now()
	next := start
	for k := 1; k <= b.o.steps; k++ {
		b.req[k] = time.Now()
		b.step.Store(int64(k))
		b.w.Invalidate()
		next = next.Add(b.o.interval)
		if d := time.Until(next); d > 0 {
			time.Sleep(d)
		}
	}
	el := time.Since(start)
	time.Sleep(500 * time.Millisecond)
	b.setRec(false)
	b.report(rows, start, el, false)
	os.Exit(0)
}

func q(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[int(p*float64(len(s)-1))]
}

func st(v []float64) map[string]any {
	over := 0
	mx := 0.0
	for _, x := range v {
		if x > 16 {
			over++
		}
		mx = max(mx, x)
	}
	return map[string]any{"n": len(v), "p50": q(v, .5), "p95": q(v, .95), "p99": q(v, .99), "max": mx, "over_16ms": over}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func (b *bench) report(rows int, start time.Time, el time.Duration, x bool) {
	b.mu.Lock()
	fr := b.frames
	b.mu.Unlock()
	var cost, layout, present, gaps, lat, costP, marker []float64
	scrolled := 0
	for i, f := range fr {
		cost = append(cost, ms(f.t2.Sub(f.t0)))
		costP = append(costP, ms(f.t3.Sub(f.t0)))
		marker = append(marker, ms(f.t3.Sub(f.t2)))
		layout = append(layout, ms(f.t1.Sub(f.t0)))
		present = append(present, ms(f.t2.Sub(f.t1)))
		if i > 0 {
			gaps = append(gaps, ms(f.t0.Sub(fr[i-1].t0)))
		}
		if f.last > 0 {
			scrolled++
			for k := f.first; k <= f.last; k++ {
				lat = append(lat, ms(f.t3.Sub(b.req[k])))
			}
		}
	}
	out := map[string]any{
		"rows": rows, "steps": b.o.steps, "rows_per_step": b.o.rowsPerStep, "row_dp": float64(b.ui.tree.rowH),
		"frames": len(fr), "frames_with_scroll": scrolled, "final_first_row": b.firstRow.Load(),
		"frame_cost_ms": st(cost),   // FrameEvent received -> e.Frame returned (layout + GPU frame + swap)
		"layout_ms":     st(layout), // widgets, building ops
		"e_frame_ms":    st(present),
		// phase 0b: FrameEvent -> after the Window.Run marker that follows e.Frame. Equal to
		// frame_cost_ms on X11/Wayland; on Windows it also contains the wait for the present call
		// (D3D11 Present(1,0) can block for vsync); on macOS the GPU may still be running.
		"frame_cost_presented_ms": st(costP),
		"present_marker_ms":       st(marker),
		"platform": map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH, "px_per_dp_os": b.osPxPerDp,
			"px_per_dp_used": b.pxPerDp, "ui_scale": uiScale, "win_w": b.size.X, "win_h": b.size.Y},
		"frame_gap_ms": st(gaps), // between two FrameEvents
	}
	if !x {
		out["elapsed_s"] = el.Seconds()
		out["input_to_present_ms"] = st(lat) // step requested -> frame that applied it, after the present marker
		out["ms_per_step"] = el.Seconds() * 1000 / float64(b.o.steps)
	} else if len(fr) > 1 {
		out["elapsed_s"] = fr[len(fr)-1].t2.Sub(fr[0].t0).Seconds()
	}
	json.NewEncoder(os.Stdout).Encode(out)
}
