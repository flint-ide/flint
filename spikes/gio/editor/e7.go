package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// E7 test lines (the Fyne spike's set).
var e7Lines = []struct {
	name, text string
	clusters   int // expected grapheme clusters in the quoted part (-1: skip)
	quoted     string
}{
	{"tabs", "a\tbb\tccc\tdddd\te", -1, ""},
	{"cjk", "s := \"日本語のテキスト\" // 中文注释", 8, "日本語のテキスト"},
	{"emoji-zwj", "f := \"👨‍👩‍👧‍👦\" // family (ZWJ sequence)", 1, "👨‍👩‍👧‍👦"},
	{"emoji-mod", "t := \"👍🏽\" // thumbs up + skin tone", 1, "👍🏽"},
	{"emoji-flag", "j := \"🇯🇵\" // regional indicator pair", 1, "🇯🇵"},
	{"emoji-vs16", "h := \"❤️\" // heart + VS16", 1, "❤️"},
	{"combining", "c := \"é ñ ǟ\" // e+acute, n+tilde, a+diaeresis+macron", 5, "é ñ ǟ"},
	{"devanagari", "d := \"नमस्ते\" // Hindi, virama conjunct", 3, "नमस्ते"},
	{"mixed", "x 日 👍🏽 é\tend", -1, ""},
	{"arabic", "a := \"مرحبا بالعالم\" // Arabic, RTL + joining", -1, ""},
}

func (b *bench) e7(shot string) {
	b.res.Values = map[string]float64{}
	var lines []string
	for _, l := range e7Lines {
		lines = append(lines, l.text)
	}
	b.do(func() {
		b.h.ed.SetText(strings.Join(lines, "\n") + "\n")
		b.res.Lines = len(b.h.ed.buf.Lines)
		b.h.ed.Focus()
	})
	b.settle(5)
	var notes []string
	b.do(func() {
		e := b.h.ed
		for i, l := range e7Lines {
			s := e.buf.Lines[i]
			sl := e.ls.Line(s)
			if l.clusters >= 0 {
				got := len(e.ls.Line(l.quoted).breaks) - 1
				ok := got == l.clusters
				notes = append(notes, fmt.Sprintf("%s: %d grapheme clusters (want %d) %s", l.name, got, l.clusters, okStr(ok)))
				b.res.Values["clusters_ok_"+l.name] = boolF(ok)
				// Shaping clusters (what the font made of it).
				q := e.ls.Line(l.quoted)
				notes = append(notes, fmt.Sprintf("%s: %d shaping clusters, %d glyphs, width %.1f px", l.name, len(q.clusters), len(q.glyphs), q.width))
			}
			// Caret walk: Right from col 0 stops at every grapheme boundary,
			// and x is monotonic for left-to-right text.
			var stops []int
			for c := 0; c < len(s); {
				c = sl.NextBreak(c)
				stops = append(stops, c)
			}
			walkOK := len(stops) == len(sl.breaks)-1
			mono := true
			prev := float32(-1)
			for _, c := range sl.breaks {
				x := sl.X(c)
				if x < prev-0.01 {
					mono = false
				}
				prev = x
			}
			b.res.Values["caretwalk_ok_"+l.name] = boolF(walkOK)
			if l.name != "arabic" { // bidi: logical caret order is not visual order
				b.res.Values["x_monotonic_"+l.name] = boolF(mono)
			}
			// Hit testing round trip: Col(X(c)) == c for every boundary.
			rt := 0
			for _, c := range sl.breaks {
				if sl.Col(sl.X(c)) != c {
					rt++
				}
			}
			b.res.Values["hittest_mismatch_"+l.name] = float64(rt)
		}
		b.res.Values["cell_width_px"] = float64(e.ls.cellW)
		b.res.Values["cjk_char_width_px"] = float64(e.ls.Line("日").width)
		for _, q := range []struct{ name, seq, first string }{
			{"zwj_family", "👨‍👩‍👧‍👦", "👨"}, {"skin_tone", "👍🏽", "👍"}, {"flag", "🇯🇵", "🇯"},
		} {
			b.res.Values["seq_width_ratio_"+q.name] = float64(e.ls.Line(q.seq).width / e.ls.Line(q.first).width)
		}
		// Tab stops: line "a\tbb\tccc\tdddd\te": each tab ends on a multiple of 4 cells.
		sl := e.ls.Line(e.buf.Lines[0])
		tabOK := true
		for _, c := range sl.clusters {
			if e.buf.Lines[0][c.b0] == '\t' {
				r := c.x1 / (4 * e.ls.cellW)
				if d := r - float32(int(r+0.5)); d > 0.01 || d < -0.01 {
					tabOK = false
				}
			}
		}
		b.res.Values["tabstops_ok"] = boolF(tabOK)
		// Backspace after a ZWJ family deletes the whole cluster.
		l := 2
		s := e.buf.Lines[l]
		end := strings.Index(s, "👨") + len("👨‍👩‍👧‍👦")
		e.SetCursors([]Cursor{{Anchor: Pos{l, end}, Head: Pos{l, end}, Goal: -1}})
		e.deleteBy(false)
		b.res.Values["backspace_cluster_ok"] = boolF(e.buf.Lines[l] == strings.Replace(s, "👨‍👩‍👧‍👦", "", 1))
		e.buf.Lines[l] = s
		e.hl.Changed(EditResult{l, 1, 1})
		e.ime.lines.changed(EditResult{l, 1, 1})
		// Arabic: logical order of clusters vs visual x (RTL run => x decreases).
		ar := e.ls.Line("مرحبا")
		rtl := len(ar.clusters) > 1
		for k := 1; k < len(ar.clusters); k++ {
			if !(ar.clusters[k].x0 < ar.clusters[k-1].x0) || !ar.clusters[k].rtl {
				rtl = false
			}
		}
		b.res.Values["arabic_rtl_order_ok"] = boolF(rtl)
		notes = append(notes, fmt.Sprintf("arabic مرحبا: %d glyphs for 5 letters (joined forms are distinct glyph ids: %v)", len(ar.glyphs), distinctIDs(ar)))
	})
	// Pixels: ink between the caret stops of each non-ASCII cluster.
	b.do(func() { b.h.ed.SetCursors([]Cursor{{Goal: -1}}) })
	b.settle(3)
	img, err := grab()
	if err == nil {
		b.do(func() {
			e := b.h.ed
			for i, l := range e7Lines {
				if l.name == "tabs" {
					continue
				}
				s := e.buf.Lines[i]
				sl := e.ls.Line(s)
				y0 := int(float32(i)*e.lineH - e.scrollY)
				y1 := int(float32(i+1)*e.lineH - e.scrollY)
				bad := 0
				for j := 0; j+1 < len(sl.breaks); j++ {
					cl := s[sl.breaks[j]:sl.breaks[j+1]]
					if strings.TrimSpace(cl) == "" || cl[0] < 0x80 {
						continue
					}
					a, bb := sl.X(sl.breaks[j]), sl.X(sl.breaks[j+1])
					x0 := int(e.textX() + min(a, bb))
					x1 := int(e.textX() + max(a, bb))
					if !inked(img, x0, y0, x1+1, y1) {
						bad++
						notes = append(notes, fmt.Sprintf("%s: no ink for %q at x=%d..%d", l.name, cl, x0, x1))
					}
				}
				b.res.Values["ink_missing_"+l.name] = float64(bad)
			}
		})
	}
	// Carets in the middle of each line and a selection over CJK.
	b.do(func() {
		e := b.h.ed
		var cs []Cursor
		for i := range e7Lines {
			sl := e.ls.Line(e.buf.Lines[i])
			c := sl.breaks[len(sl.breaks)/2]
			cs = append(cs, Cursor{Anchor: Pos{i, c}, Head: Pos{i, c}, Goal: -1})
		}
		s := e.buf.Lines[1]
		a := strings.Index(s, "本")
		cs[1] = Cursor{Anchor: Pos{1, a}, Head: Pos{1, a + len("本語の")}, Goal: -1}
		e.SetCursors(cs)
	})
	b.settle(3)
	b.capture(shot)
	b.res.Notes = notes
}

func distinctIDs(sl *shapedLine) bool {
	seen := map[uint64]bool{}
	for _, g := range sl.glyphs {
		seen[uint64(g.ID)] = true
	}
	return len(seen) == len(sl.glyphs)
}

func okStr(ok bool) string {
	if ok {
		return "ok"
	}
	return "WRONG"
}

func boolF(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (b *bench) capture(path string) {
	if path == "" {
		return
	}
	img, err := grab()
	if err != nil {
		b.res.Notes = append(b.res.Notes, "import: "+err.Error())
		return
	}
	if err := savePNG(path, img); err != nil {
		b.res.Notes = append(b.res.Notes, err.Error())
	}
}

// screenshot: the editor with highlighting, 4 cursors and a selection.
func (b *bench) screenshot(path string) {
	b.load()
	b.do(func() {
		e := b.h.ed
		e.SetText(b.text)
		b.res.Lines = len(e.buf.Lines)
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
		e.Focus()
	})
	b.settle(5)
	b.capture(path)
}

// imeTest drives a real input method: IBus with the Hangul engine must be
// running on the session bus (bench/ime.sh sets it up). Keys are sent as X
// events (XTest); IBus composes them; Gio's X11 backend forwards preedit and
// commit to the widget as EditEvent / CompositionEvent.
func (b *bench) imeTest(shot string) {
	b.res.Values = map[string]float64{}
	b.do(func() {
		b.h.ed.SetText("// IME test\nx := \"\"\n")
		b.h.ed.SetCursors([]Cursor{{Anchor: Pos{1, 6}, Head: Pos{1, 6}, Goal: -1}})
		b.h.ed.Focus()
	})
	b.settle(5)
	if !b.xopen() {
		return
	}
	defer b.x.Close()
	log := func(f string, a ...any) { fmt.Fprintf(os.Stderr, "ime: "+f+"\n", a...) }
	state := func(tag string) {
		b.do(func() {
			e := b.h.ed
			c := e.cursors[e.primary]
			log("%s: line=%q caret=%v compose=%v edits=%d", tag, e.buf.Lines[1], c.Head, e.ime.compose, e.ime.EditEvents)
			b.res.Notes = append(b.res.Notes, fmt.Sprintf("%s: line %q compose %v", tag, e.buf.Lines[1], e.ime.compose))
		})
	}
	// Select the Hangul engine (IBus; Fcitx is configured by bench/ime-fcitx5.sh).
	if out, err := exec.Command("ibus", "engine", "hangul").CombinedOutput(); err != nil {
		log("ibus engine: %v %s", err, out)
	}
	time.Sleep(300 * time.Millisecond)
	if os.Getenv("SPIKE_IME_TOGGLE") != "" {
		b.x.Key("Hangul")
		time.Sleep(300 * time.Millisecond)
	}
	state("before")
	// Dubeolsik: g=ㅎ k=ㅏ s=ㄴ -> 한 ; r=ㄱ m=ㅡ f=ㄹ -> 글
	for i, k := range []string{"g", "k", "s"} {
		b.x.Key(k)
		time.Sleep(300 * time.Millisecond)
		state(fmt.Sprintf("after key %d (%s)", i+1, k))
	}
	b.settle(2)
	var composing bool
	b.do(func() { composing = b.h.ed.ime.compose.Start >= 0 })
	b.res.Values["preedit_seen"] = boolF(composing)
	b.capture(shot)
	for _, k := range []string{"r", "m", "f"} {
		b.x.Key(k)
		time.Sleep(300 * time.Millisecond)
	}
	b.x.Key("space")
	time.Sleep(500 * time.Millisecond)
	state("after commit")
	var line string
	b.do(func() { line = b.h.ed.buf.Lines[1] })
	b.res.Values["commit_ok"] = boolF(strings.Contains(line, "한글"))
}
