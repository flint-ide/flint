// Command summarize prints the phase 0b results in the formats of the spike's own summaries
// (editor `stats`, the terminal report, baseline/scripts/summarize.py) and checks the 0b criteria.
//
//	summarize RESULTS_DIR
//
// Layout of RESULTS_DIR (written by run.sh / run.ps1):
//
//	machine.txt
//	<tag>/meta.txt                        key=value: tag, scale, uiscale, window sizes
//	<tag>/editor/<draw>-<mode>-<i>.log    "RESULT {json}" lines of `editor bench`
//	<tag>/terminal/<case>-<i>.log         RESULT and PLATFORM lines of `terminal -bench|-synth`
//	<tag>/baseline/<variant>.jsonl        one JSON object per run, the first is the warm-up
//
// Standard library only.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: summarize RESULTS_DIR")
		os.Exit(2)
	}
	dir := os.Args[1]
	if b, err := os.ReadFile(filepath.Join(dir, "machine.txt")); err == nil {
		fmt.Println("== machine (machine.txt, first lines)")
		sc := bufio.NewScanner(strings.NewReader(string(b)))
		for i := 0; sc.Scan() && i < 14; i++ {
			fmt.Println("  " + sc.Text())
		}
		fmt.Println()
	}
	tags, _ := filepath.Glob(filepath.Join(dir, "*", "meta.txt"))
	sort.Strings(tags)
	var checks []check
	for _, m := range tags {
		td := filepath.Dir(m)
		meta := readKV(m)
		fmt.Printf("==================== %s  (%s)\n", filepath.Base(td), meta["note"])
		checks = append(checks, editorSummary(td, meta)...)
		checks = append(checks, terminalSummary(td, meta)...)
		checks = append(checks, baselineSummary(td, meta)...)
		fmt.Println()
	}
	printChecks(checks)
}

func readKV(p string) map[string]string {
	m := map[string]string{}
	b, _ := os.ReadFile(p)
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			m[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return m
}

// ---- statistics, as in editor/main.go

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

func med(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return pct(s, 50)
}

func worst(v []float64) float64 {
	m := 0.0
	for i, x := range v {
		if i == 0 || x > m {
			m = x
		}
	}
	return m
}

func least(v []float64) float64 {
	m := 0.0
	for i, x := range v {
		if i == 0 || x < m {
			m = x
		}
	}
	return m
}

type check struct {
	tag, id, what string
	value, limit  float64
	worst         float64
	info          bool
}

// ---- editor

type sample struct {
	Latency, Wait, Layout, Frame, Present, Swap, Proc, HL, Shape, Gap float64
}

type editorRun struct {
	Mode    string             `json:"mode"`
	Window  string             `json:"window"`
	Lines   int                `json:"lines"`
	Samples []sample           `json:"samples"`
	Values  map[string]float64 `json:"values"`
	Notes   []string           `json:"notes"`
}

func field(s sample, f string) float64 {
	switch f {
	case "latency":
		return s.Latency
	case "proc":
		return s.Proc
	case "layout":
		return s.Layout
	case "frame":
		return s.Frame
	case "present":
		return s.Present
	case "gap":
		return s.Gap
	}
	return 0
}

func editorSummary(td string, meta map[string]string) []check {
	files, _ := filepath.Glob(filepath.Join(td, "editor", "*.log"))
	groups := map[string][]string{}
	for _, f := range files {
		b := filepath.Base(f)
		b = strings.TrimSuffix(b, ".log")
		if i := strings.LastIndex(b, "-"); i > 0 {
			groups[b[:i]] = append(groups[b[:i]], f)
		}
	}
	var names []string
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	var checks []check
	if len(names) > 0 {
		fmt.Println("-- editor (own glyph cache = atlas, stock text = groups); times in ms, median of runs (worst run)")
	}
	for _, g := range names {
		var runs []editorRun
		for _, f := range groups[g] {
			raw, _ := os.ReadFile(f)
			for _, l := range strings.Split(string(raw), "\n") {
				if strings.HasPrefix(l, "RESULT ") {
					var r editorRun
					if json.Unmarshal([]byte(l[7:]), &r) == nil {
						runs = append(runs, r)
					}
				}
			}
		}
		if len(runs) == 0 {
			fmt.Printf("%s: no result (see the .log files)\n", g)
			continue
		}
		r0 := runs[0]
		w, h := runs[0].Values["win_px_w"], runs[0].Values["win_px_h"]
		fmt.Printf("%s: runs=%d window=%s (%.2f Mpx) px/dp=%.2f lines=%d samples/run=%d\n", g, len(runs), r0.Window, w*h/1e6, r0.Values["px_per_dp"], r0.Lines, len(r0.Samples))
		fields := []string{"latency", "layout", "frame", "present"}
		if r0.Mode == "flow" {
			fields = []string{"gap", "latency", "layout", "frame", "present"}
		}
		for _, f := range fields {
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
			if f == "latency" || (f == "gap" && r0.Mode == "flow") {
				draw := strings.SplitN(g, "-", 2)[0]
				mode := strings.TrimPrefix(g, draw+"-")
				id := ""
				switch {
				case strings.HasPrefix(mode, "type-"):
					id = "E2"
				case strings.HasPrefix(mode, "scroll-"):
					id = "E3"
				case mode == "cursors":
					id = "E5"
				case mode == "flow":
					id = "flow"
				}
				if (id == "E2" || id == "E3" || id == "E5") && f == "latency" || id == "flow" && f == "gap" {
					lim := 16.0
					if id == "flow" {
						lim = 20 // a frame gap above this on a 60 Hz display is a missed vblank
					}
					checks = append(checks, check{tag: filepath.Base(td), id: id, what: g + " " + f + " p95", value: pct(p95s, 50), limit: lim, worst: p95s[len(p95s)-1],
						info: id == "flow" || draw == "groups"})
				}
			}
		}
		var keys []string
		for k := range r0.Values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if k == "px_per_dp" || k == "win_px_w" || k == "win_px_h" || k == "ui_scale" {
				continue
			}
			var v []float64
			for _, r := range runs {
				if x, ok := r.Values[k]; ok {
					v = append(v, x)
				}
			}
			fmt.Printf("  %-22s median %9.2f  worst %9.2f  (all %v)\n", k, med(v), worst(v), v)
		}
		seen := map[string]bool{}
		for _, r := range runs {
			for _, n := range r.Notes {
				if !seen[n] {
					seen[n] = true
					fmt.Println("  note:", n)
				}
			}
		}
	}
	return checks
}

// ---- terminal

var (
	reRes  = regexp.MustCompile(`RESULT ms=(\d+) ui_idle_ms=(\d+) firstbyte_ms=(\d+) bytes=(\d+) cols=(\d+) rows=(\d+) frames=(\d+) frame_ms p50=([\d.]+) p95=([\d.]+) max=([\d.]+) layout_ms p50=([\d.]+) max=([\d.]+) max_frame_gap_ms=([\d.]+)`)
	rePlat = regexp.MustCompile(`PLATFORM os=(\S+) px_per_dp=([\d.]+) ui_scale=([\d.]+) win=(\d+)x(\d+) font_px=(\d+) present_ms p50=([\d.]+) p95=([\d.]+) gap_ms p50=([\d.]+) p95=([\d.]+)`)
)

func num(s string) float64 { f, _ := strconv.ParseFloat(s, 64); return f }

func terminalSummary(td string, meta map[string]string) []check {
	files, _ := filepath.Glob(filepath.Join(td, "terminal", "*.log"))
	groups := map[string][]string{}
	for _, f := range files {
		b := strings.TrimSuffix(filepath.Base(f), ".log")
		if i := strings.LastIndex(b, "-"); i > 0 {
			groups[b[:i]] = append(groups[b[:i]], f)
		}
	}
	var names []string
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	var checks []check
	if len(names) > 0 {
		fmt.Println("-- terminal under bulk output: ms until the last frame is presented; median (worst)")
	}
	for _, g := range names {
		var parse, idle, p50, p95, fmax, gap95, pres95, win, font []float64
		var plat string
		n := 0
		for _, f := range groups[g] {
			raw, _ := os.ReadFile(f)
			m := reRes.FindStringSubmatch(string(raw))
			if m == nil {
				continue
			}
			n++
			parse = append(parse, num(m[1]))
			idle = append(idle, num(m[2]))
			p50 = append(p50, num(m[8]))
			p95 = append(p95, num(m[9]))
			fmax = append(fmax, num(m[13]))
			if pm := rePlat.FindStringSubmatch(string(raw)); pm != nil {
				plat = fmt.Sprintf("%s px/dp %s window %sx%s font %spx", pm[1], pm[2], pm[4], pm[5], pm[6])
				gap95 = append(gap95, num(pm[10]))
				pres95 = append(pres95, num(pm[8]))
				win = append(win, num(pm[4]))
				font = append(font, num(pm[6]))
			}
		}
		if n == 0 {
			fmt.Printf("%s: no result (see the .log files)\n", g)
			continue
		}
		fmt.Printf("%s: n=%d | parsed %.0f (%.0f) ms | UI idle %.0f (%.0f) ms | frame p50 %.1f (%.1f) p95 %.1f (%.1f) | max frame gap %.0f (%.0f) | gap p95 %.1f | present p95 %.2f | %s\n",
			g, n, med(parse), worst(parse), med(idle), worst(idle), med(p50), worst(p50), med(p95), worst(p95), med(fmax), worst(fmax), med(gap95), med(pres95), plat)
		// T2: within 2x of xterm.js on the spike's machine (1.97 s and 3.70 s parse only): 3.9 s and 7.4 s.
		lim := 0.0
		switch {
		case strings.Contains(g, "seq2M"):
			lim = 3940
		case strings.Contains(g, "50"):
			lim = 7400
		}
		if lim > 0 {
			checks = append(checks, check{tag: filepath.Base(td), id: "T2", what: g + " UI idle ms", value: med(idle), limit: lim, worst: worst(idle)})
		}
		checks = append(checks, check{tag: filepath.Base(td), id: "T2b", what: g + " max frame gap ms (UI never frozen)", value: med(fmax), limit: 250, worst: worst(fmax), info: true})
	}
	return checks
}

// ---- baseline

func baselineSummary(td string, meta map[string]string) []check {
	files, _ := filepath.Glob(filepath.Join(td, "baseline", "*.jsonl"))
	sort.Strings(files)
	var checks []check
	if len(files) > 0 {
		fmt.Println("-- file tree (B3): 400 steps every 16.7 ms; median of runs / worst run, ms")
	}
	for _, f := range files {
		var rs []map[string]any
		sc := bufio.NewScanner(mustOpen(f))
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "{") {
				var m map[string]any
				if json.Unmarshal([]byte(sc.Text()), &m) == nil {
					rs = append(rs, m)
				}
			}
		}
		if len(rs) > 1 {
			rs = rs[1:] // the first run is the warm-up
		}
		name := strings.TrimSuffix(filepath.Base(f), ".jsonl")
		if len(rs) == 0 {
			fmt.Printf("%s: no result\n", name)
			continue
		}
		g := func(k, s string) []float64 {
			var v []float64
			for _, r := range rs {
				if o, ok := r[k].(map[string]any); ok {
					if x, ok := o[s].(float64); ok {
						v = append(v, x)
					}
				}
			}
			return v
		}
		fr := g("frame_cost_presented_ms", "n")
		line := fmt.Sprintf("%s: n=%d rows=%v frames %.0f / %.0f", name, len(rs), rs[0]["rows"], med(fr), least(fr))
		for _, kl := range [][2]string{{"frame_cost_ms", "frame cost (to e.Frame)"}, {"frame_cost_presented_ms", "frame cost (to present marker)"}, {"e_frame_ms", "e.Frame"}, {"layout_ms", "layout"}, {"frame_gap_ms", "gap"}, {"input_to_present_ms", "input->present"}} {
			if v := g(kl[0], "p95"); len(v) > 0 {
				line += fmt.Sprintf(" | %s p50 %.3g / %.3g p95 %.3g / %.3g max %.3g / %.3g >16ms %.3g / %.3g", kl[1],
					med(g(kl[0], "p50")), worst(g(kl[0], "p50")), med(v), worst(v), med(g(kl[0], "max")), worst(g(kl[0], "max")), med(g(kl[0], "over_16ms")), worst(g(kl[0], "over_16ms")))
			}
		}
		if p, ok := rs[0]["platform"].(map[string]any); ok {
			line += fmt.Sprintf(" | window %vx%v px, px/dp %v (OS %v)", p["win_w"], p["win_h"], p["px_per_dp_used"], p["px_per_dp_os"])
		}
		fmt.Println(line)
		if v := g("frame_cost_presented_ms", "p95"); len(v) > 0 && (strings.HasPrefix(name, "wheel") || strings.HasPrefix(name, "sweep")) {
			checks = append(checks, check{tag: filepath.Base(td), id: "B3", what: name + " frame cost p95", value: med(v), limit: 16, worst: worst(v)})
		}
		if v := g("frame_gap_ms", "p95"); len(v) > 0 && strings.HasPrefix(name, "control") {
			checks = append(checks, check{tag: filepath.Base(td), id: "B3", what: name + " frame cost p95 (nothing scrolling)", value: med(g("frame_cost_presented_ms", "p95")), limit: 16, worst: worst(g("frame_cost_presented_ms", "p95")), info: true})
		}
	}
	return checks
}

func mustOpen(p string) *os.File {
	f, err := os.Open(p)
	if err != nil {
		f, _ = os.Open(os.DevNull)
	}
	return f
}

// ---- criteria

func printChecks(cs []check) {
	if len(cs) == 0 {
		return
	}
	fmt.Println("==================== phase 0b criteria (README: pass/fail). median of runs; worst run in brackets; limits in ms")
	for _, c := range cs {
		verdict := "pass"
		if c.value > c.limit {
			verdict = "FAIL"
		}
		if c.info {
			verdict = "info (" + verdict + ")"
		}
		fmt.Printf("  %-12s %-5s %-62s %9.2f (%9.2f)  limit %7.1f  %s\n", c.tag, c.id, c.what, c.value, c.worst, c.limit, verdict)
	}
	fmt.Println("  E6 (IME) is not measured here: see IME-TEST.md and the ime-log files.")
}
