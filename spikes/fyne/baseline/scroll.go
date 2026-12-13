package main

import (
	"encoding/json"
	"os"
	"runtime/pprof"
	"sort"
	"time"

	"fyne.io/fyne/v2"
)

// runScroll expands every branch, then moves the tree's scroll offset from the
// top to the bottom in fixed steps, one step per interval, from the app's
// goroutine through fyne.DoAndWait (the call returns when the main loop ran it).
//
// Frame completion in Fyne 2.8 (internal/driver/glfw/loop.go): the GL driver runs
// one loop on the main thread, woken by a 60 Hz ticker; on each tick it runs
// animations (fyne.Animation callbacks), then drawSingleFrame, which repaints a
// window only if its canvas is dirty and ends the repaint with SwapBuffers. The
// public API has no after-paint hook, so two things are recorded:
//
//  1. Tick gaps: a never-ending fyne.Animation's callback runs once per loop
//     iteration, before that iteration's drawing, so the gap between two
//     callbacks is the previous iteration's duration, painting included. Works
//     on an unmodified Fyne. Because of the 60 Hz ticker a gap is ~16.7 ms when
//     the loop keeps up and longer when a frame overruns.
//  2. Paint time: a copy of Fyne with two lines added around repaintWindow writes
//     the start and duration of each repaint to $FYNE_FRAMELOG (see REPORT.md);
//     scripts/framestats.py reads it. This is the cost of a frame (layout,
//     painting, SwapBuffers), which is what "frame time <= 16 ms" asks for.
func runScroll(prepare func(), scrollTo func(float32), rows int, rowH float32, step float64, maxSteps int, interval time.Duration) {
	time.Sleep(1500 * time.Millisecond)
	fyne.DoAndWait(prepare)
	time.Sleep(1500 * time.Millisecond)

	var ticks []time.Time
	collect := false
	anim := fyne.NewAnimation(24*time.Hour, func(float32) {
		if collect {
			ticks = append(ticks, time.Now())
		}
	})
	anim.RepeatCount = fyne.AnimationRepeatForever
	anim.Curve = fyne.AnimationLinear
	fyne.DoAndWait(func() { anim.Start() })
	time.Sleep(500 * time.Millisecond)

	// Rows have one height: the template's height plus the separator padding.
	total := float32(rows) * rowH
	if step == 0 && maxSteps > 0 { // spread maxSteps steps over the whole list
		step = float64(total) / float64(maxSteps)
	}
	fyne.DoAndWait(func() { collect = true })
	if p := os.Getenv("BASELINE_CPUPROFILE"); p != "" {
		if f, err := os.Create(p); err == nil {
			pprof.StartCPUProfile(f)
			defer pprof.StopCPUProfile()
		}
	}
	start := time.Now()
	startNS := start.UnixNano()
	steps := 0
	next := start
	for off := float64(0); off < float64(total) && (maxSteps == 0 || steps < maxSteps); off += step {
		o := float32(off)
		fyne.DoAndWait(func() { scrollTo(o) })
		steps++
		next = next.Add(interval)
		if d := time.Until(next); d > 0 {
			time.Sleep(d)
		}
	}
	elapsed := time.Since(start)
	endNS := time.Now().UnixNano()
	fyne.DoAndWait(func() { collect = false; anim.Stop() })
	time.Sleep(700 * time.Millisecond) // let the frame log flush

	gaps := make([]float64, 0, len(ticks))
	for i := 1; i < len(ticks); i++ {
		gaps = append(gaps, float64(ticks[i].Sub(ticks[i-1]).Microseconds())/1000)
	}
	out := map[string]any{
		"rows":         rows,
		"content_dp":   total,
		"steps":        steps,
		"start_ns":     startNS,
		"end_ns":       endNS,
		"step_dp":      step,
		"interval_ms":  float64(interval.Microseconds()) / 1000,
		"elapsed_s":    elapsed.Seconds(),
		"tick_gaps_ms": stats(gaps),
	}
	json.NewEncoder(os.Stdout).Encode(out)
	pprof.StopCPUProfile()
	os.Exit(0) // a.Quit() can panic when inotify instances are exhausted on a shared machine
}

func stats(v []float64) map[string]any {
	if len(v) == 0 {
		return nil
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	q := func(p float64) float64 { return s[int(p*float64(len(s)-1))] }
	over := 0
	for _, x := range s {
		if x > 16 {
			over++
		}
	}
	return map[string]any{"n": len(s), "p50": q(.5), "p95": q(.95), "p99": q(.99), "max": s[len(s)-1], "over_16ms": over}
}
