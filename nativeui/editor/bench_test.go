package editor

// Benchmarks of the hot paths the phase-0 spike measured (criteria E1, E2,
// E3 and E5 in spikes/fyne/CRITERIA.md), without a window: each operation is
// the input plus one frame's CPU work (Layout, which handles the input,
// re-highlights, shapes, rasterizes and composes glyphs and records the
// ops, and input.Router.Frame). GPU work and presenting are not included:
// the spike's end-to-end numbers (software GL, Xvfb) are in its REPORT.md.
// p50, p95 and max are of the per-operation times.

import (
	"image"
	"slices"
	"testing"
	"time"

	giofont "gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/text"

	"flint/nativeui/editor/buffer"
	"flint/nativeui/editor/internal/testdata"
	"flint/nativeui/editor/syntax"
)

func bigFile(b *testing.B) string {
	s := testdata.BigGo()
	if s == "" {
		b.Skip("no Go sources in GOROOT")
	}
	return s
}

// benchHarness is a 1920×1080 editor on the 50,000-line file.
func benchHarness(b *testing.B) *harness {
	src := bigFile(b)
	h := &harness{t: b, ed: newTestEditor(syntax.NewGo()), now: time.Unix(1000, 0), size: image.Pt(1920, 1080)}
	h.ed.SetText(src)
	h.ed.Focus()
	h.frame()
	h.frame()
	return h
}

// timed runs op b.N times and reports p50 and p95.
func timed(b *testing.B, op func(i int)) {
	ds := make([]time.Duration, 0, 1024)
	b.ResetTimer()
	i := 0
	for b.Loop() {
		t0 := time.Now()
		op(i)
		ds = append(ds, time.Since(t0))
		i++
	}
	b.StopTimer()
	slices.Sort(ds)
	b.ReportMetric(float64(ds[len(ds)/2].Microseconds()), "p50-µs")
	b.ReportMetric(float64(ds[len(ds)*95/100].Microseconds()), "p95-µs")
	b.ReportMetric(float64(ds[len(ds)-1].Microseconds()), "max-µs")
}

// BenchmarkE1Open: a new editor and glyph cache, SetText of the 50,000-line
// file and the first frame (highlighting and drawing the visible part).
func BenchmarkE1Open(b *testing.B) {
	src := bigFile(b)
	timed(b, func(int) {
		sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection([]giofont.FontFace{testFace}))
		ed := New(Config{Theme: testTheme(), Face: testFace, Shaper: sh, Highlighter: syntax.NewGo()})
		ed.SetText(src)
		h := &harness{t: b, ed: ed, now: time.Unix(1000, 0), size: image.Pt(1920, 1080)}
		h.frame()
	})
}

// BenchmarkE2Typing types at the end and in the middle of the file, one key
// per frame, an Enter every 40 keys.
func BenchmarkE2Typing(b *testing.B) {
	for _, pos := range []string{"end", "mid"} {
		b.Run(pos, func(b *testing.B) {
			h := benchHarness(b)
			p := h.ed.doc.Buffer().End()
			if pos == "mid" {
				p = buffer.Pos{Line: 25000}
			}
			h.cursors(buffer.Caret(p))
			h.ed.RevealCursor()
			h.frame()
			timed(b, func(i int) {
				if i%40 == 39 {
					h.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
				} else {
					h.typeText("x")
				}
				h.frame()
			})
		})
	}
}

// BenchmarkE3Scroll scrolls one step per frame: a wheel notch (3 lines), a
// page, or a jump to a random far place.
func BenchmarkE3Scroll(b *testing.B) {
	for _, mode := range []string{"wheel", "page", "jump"} {
		b.Run(mode, func(b *testing.B) {
			h := benchHarness(b)
			lines := float32(h.ed.doc.Buffer().LineCount())
			timed(b, func(i int) {
				switch mode {
				case "wheel":
					h.ed.ScrollBy(3 * h.ed.lineH)
				case "page":
					h.ed.ScrollBy(float32(h.size.Y))
				case "jump":
					h.ed.ScrollTo(float32((i*7919)%int(lines)) * h.ed.lineH)
				}
				if h.ed.ScrollY() >= h.ed.maxScrollY() {
					h.ed.ScrollTo(0)
				}
				h.frame()
			})
		})
	}
}

// BenchmarkE5MultiCursor types with 100 cursors on consecutive lines in the
// middle of the file, an Enter every 40 keys.
func BenchmarkE5MultiCursor(b *testing.B) {
	h := benchHarness(b)
	cs := make([]buffer.Cursor, 100)
	for i := range cs {
		l := 25000 + i
		cs[i] = buffer.Caret(buffer.Pos{Line: l, Col: len(h.line(l))})
	}
	h.cursors(cs...)
	h.ed.RevealCursor()
	h.frame()
	timed(b, func(i int) {
		if i%40 == 39 {
			h.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
		} else {
			h.typeText("x")
		}
		h.frame()
	})
}
