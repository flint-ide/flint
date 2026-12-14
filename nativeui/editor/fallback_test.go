package editor

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	giofont "gioui.org/font"
	"gioui.org/text"

	"flint/nativeui/editor/syntax"
)

// pathRun is one run drawPaths drew: the index of its first glyph in the
// shaped line and the screen x of its origin.
type pathRun struct {
	g0, g1 int
	x      float32
}

// drawnRuns lays out one frame and returns the runs drawn as Gio paths for
// line 0 (the line's glyphs are found by identity in its shaped line).
func drawnRuns(t *testing.T, h *harness) []pathRun {
	t.Helper()
	sl := h.ed.ls.line(h.line(0))
	var runs []pathRun
	h.ed.pathsDrawn = func(gs []text.Glyph, x float32) {
		for i := range sl.glyphs {
			if &sl.glyphs[i] == &gs[0] {
				runs = append(runs, pathRun{g0: i, g1: i + len(gs), x: x})
				return
			}
		}
	}
	h.frame()
	h.ed.pathsDrawn = nil
	return runs
}

// checkRuns checks that every glyph drawn as a path lands where the shaped
// line (the caret and hit-testing geometry) put it: Gio draws glyph g of a
// run at origin + (g.X - gs[0].X).
func checkRuns(t *testing.T, h *harness, runs []pathRun) {
	t.Helper()
	sl := h.ed.ls.line(h.line(0))
	tx := h.ed.textX()
	for _, r := range runs {
		first := sl.glyphs[r.g0].X
		for i := r.g0; i < r.g1; i++ {
			g := sl.glyphs[i]
			got := r.x + float32(g.X-first)/64
			want := tx + float32(g.X)/64
			if math.Abs(float64(got-want)) > 0.01 {
				t.Errorf("glyph %d (run %d..%d) drawn at x=%.2f, want %.2f", i, r.g0, r.g1, got, want)
			}
		}
	}
}

// Glyphs the main face lacks are drawn by Gio at their own column, not at
// the start of the line: a run's origin is its first glyph's position (Gio's
// Shape and Bitmaps draw relative to gs[0].X). Covers symbols, CJK, emoji
// and right-to-left runs, which come from the system's fallback fonts.
func TestFallbackGlyphPosition(t *testing.T) {
	sh := text.NewShaper(text.WithCollection([]giofont.FontFace{testFace})) // with system fonts
	cases := []struct {
		name, line string
		first      string // the first fallback text; only ASCII before it
	}{
		{"symbols", "- `⌘⇧F` and `⌘P`", "⌘⇧"},
		{"tab", "\t⌘x", "⌘"},
		{"cjk", "ab中文cd", "中文"},
		{"emoji", "ab😀cd", "😀"},
		{"arabic", "abمرحباcd", "مرحبا"},
		{"hebrew", "abשלוםcd", "שלום"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ed := New(Config{Theme: testTheme(), Face: testFace, Shaper: sh})
			h := &harness{t: t, ed: ed, now: time.Unix(1000, 0), size: image.Pt(800, 200)}
			ed.SetText(c.line)
			h.frame()
			if ed.images.faceIdx < 0 {
				t.Fatal("the glyph cache did not recognize Go Mono")
			}
			runs := drawnRuns(t, h)
			if len(runs) == 0 {
				t.Skipf("no system font has %q", c.first)
			}
			checkRuns(t, h, runs)

			// Independently of the shaped glyphs: the first fallback text
			// starts (visually, also right-to-left text) right after the
			// one-cell ASCII before it. (Later ones may drift: fallback
			// glyphs are not one cell wide; see the TODO in shaping.go.)
			sl := ed.ls.line(c.line)
			tx := ed.textX()
			i := strings.Index(c.line, c.first)
			end := i + len(c.first)
			// A leading tab is one tab stop; the cases have no other.
			left := float32(utf8.RuneCountInString(c.line[:i])) * ed.ls.cellW
			if t := strings.LastIndexByte(c.line[:i], '\t'); t >= 0 {
				left = ed.ls.tabW + float32(utf8.RuneCountInString(c.line[t+1:i]))*ed.ls.cellW
			}
			// Leftmost drawn glyph of the fallback text's clusters.
			drawn := float32(math.MaxFloat32)
			for _, cl := range sl.clusters {
				if cl.b0 < i || cl.b1 > end {
					continue
				}
				for _, r := range runs {
					for g := max(cl.g0, r.g0); g < min(cl.g1, r.g1); g++ {
						drawn = min(drawn, r.x+float32(sl.glyphs[g].X-sl.glyphs[r.g0].X)/64)
					}
				}
			}
			if drawn == math.MaxFloat32 {
				t.Skipf("%q is not drawn by a fallback face", c.first)
			}
			if math.Abs(float64(drawn-(tx+left))) > 0.5 {
				t.Errorf("%q drawn from x=%.2f, want %.2f (text starts at %.2f)", c.first, drawn, tx+left, tx)
			}
		})
	}
}

// Without a usable glyph cache (one without a face), every glyph is drawn
// by Gio, one run per colour: each run at its own position.
func TestPathRunsPosition(t *testing.T) {
	sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection([]giofont.FontFace{testFace}))
	ed := New(Config{Theme: testTheme(), Face: testFace, Shaper: sh, Glyphs: NewGlyphCache(giofont.FontFace{}, 0),
		Highlighter: syntax.NewGo()})
	h := &harness{t: t, ed: ed, now: time.Unix(1000, 0), size: image.Pt(800, 200)}
	ed.SetText("func f() { return 42 }")
	h.frame()
	if ed.images.faceIdx >= 0 {
		t.Fatal("a glyph cache without a face is in use")
	}
	runs := drawnRuns(t, h)
	if len(runs) < 3 {
		t.Fatalf("%d runs, want one per token colour", len(runs))
	}
	checkRuns(t, h, runs)
}
