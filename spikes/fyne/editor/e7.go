package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"fyne.io/fyne/v2"
)

// E7 test lines: tabs, CJK, emoji grapheme clusters, combining marks.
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
	{"combining", "c := \"é ñ ǟ\" // e+acute, n+tilde, a+diaeresis+macron", 5, "é ñ ǟ"},
	{"devanagari", "d := \"नमस्ते\" // Hindi, virama conjunct", 3, "नमस्ते"},
	{"mixed", "x 日 👍🏽 é\tend", -1, ""},
	// Not in E7, but shows the cost of drawing non-ASCII clusters one by one:
	// Arabic letters lose their joined forms and right-to-left order.
	{"arabic", "a := \"مرحبا بالعالم\" // Arabic, RTL + joining", -1, ""},
}

func (b *bench) e7(shot string) {
	b.res.Values = map[string]float64{}
	var text []string
	for _, l := range e7Lines {
		text = append(text, l.text)
	}
	fyne.DoAndWait(func() {
		b.ed.SetText(strings.Join(text, "\n") + "\n")
		b.res.Lines = len(b.ed.buf.Lines)
		b.w.Canvas().Focus(b.ed)
		b.ed.Refresh()
	})
	b.settle(5)

	var notes []string
	fyne.DoAndWait(func() {
		e := b.ed
		for i, l := range e7Lines {
			s := e.buf.Lines[i]
			// 1. Grapheme segmentation of the quoted part.
			if l.clusters >= 0 {
				got := len(e.clusterBreaks(l.quoted)) - 1
				ok := got == l.clusters
				notes = append(notes, fmt.Sprintf("%s: %d clusters (want %d) %s", l.name, got, l.clusters, okStr(ok)))
				b.res.Values["clusters_ok_"+l.name] = boolF(ok)
			}
			// 2. Caret walk: Right from col 0 must stop at each cluster boundary.
			var stops []int
			for c := 0; c < len(s); {
				c = e.nextCol(s, c)
				stops = append(stops, c)
			}
			br := e.clusterBreaks(s)
			walkOK := len(stops) == len(br)-1
			for j := range stops {
				if walkOK && stops[j] != br[j+1] {
					walkOK = false
				}
			}
			b.res.Values["caretwalk_ok_"+l.name] = boolF(walkOK)
			// 3. Our per-cluster x positions vs Fyne shaping the whole string.
			if !strings.Contains(s, "\t") {
				whole := fyne.MeasureText(s, e.textSize, e.style).Width
				sum := e.colX(s, len(s))
				b.res.Values["width_diff_px_"+l.name] = float64(sum - whole)
			}
		}
		// 4. Single-glyph rendering of sequences: width of the sequence vs its
		// first code point alone (a ZWJ family drawn as one glyph is ~1x).
		for _, q := range []struct{ name, seq, first string }{
			{"zwj_family", "👨‍👩‍👧‍👦", "👨"}, {"skin_tone", "👍🏽", "👍"}, {"flag", "🇯🇵", "🇯"},
		} {
			w := fyne.MeasureText(q.seq, e.textSize, e.style).Width
			w1 := fyne.MeasureText(q.first, e.textSize, e.style).Width
			b.res.Values["seq_width_ratio_"+q.name] = float64(w / w1)
		}
		b.res.Values["cell_width_px"] = float64(e.cw)
		b.res.Values["cjk_char_width_px"] = float64(e.clusterW("日"))
		// 5. Backspace after a cluster deletes the whole cluster.
		l := 2 // emoji-zwj line
		s := e.buf.Lines[l]
		end := strings.Index(s, "👨") + len("👨‍👩‍👧‍👦")
		e.SetCursors([]Cursor{{Anchor: Pos{l, end}, Head: Pos{l, end}, Goal: -1}})
		e.TypedKey(&fyne.KeyEvent{Name: fyne.KeyBackspace})
		b.res.Values["backspace_cluster_ok"] = boolF(e.buf.Lines[l] == strings.Replace(s, "👨‍👩‍👧‍👦", "", 1))
		e.buf.Lines[l] = s
		e.hl.Changed(EditResult{l, 1, 1})
	})

	// 6. Pixels: each cluster's ink lies between its caret stops. Put carets
	// and a selection on screen for the screenshot afterwards.
	fyne.DoAndWait(func() { b.ed.SetCursors([]Cursor{{Anchor: Pos{0, 0}, Head: Pos{0, 0}, Goal: -1}}) })
	b.settle(3)
	img := b.grab()
	if img == nil {
		return
	}
	fyne.DoAndWait(func() {
		e := b.ed
		scale := float32(img.Bounds().Dx()) / b.w.Canvas().Size().Width
		for i, l := range e7Lines {
			if l.name == "tabs" {
				continue
			}
			s := e.buf.Lines[i]
			br := e.clusterBreaks(s)
			y0 := int((float32(i)*e.lineH - e.scrollY) * scale)
			y1 := int((float32(i+1)*e.lineH - e.scrollY) * scale)
			bad := 0
			for j := 0; j+1 < len(br); j++ {
				cl := s[br[j]:br[j+1]]
				if strings.TrimSpace(cl) == "" || cl[0] < 0x80 {
					continue
				}
				x0 := int((e.textOriginX() + e.colX(s, br[j])) * scale)
				x1 := int((e.textOriginX() + e.colX(s, br[j+1])) * scale)
				if !inked(img, x0, y0, x1, y1) {
					bad++
					notes = append(notes, fmt.Sprintf("%s: no ink for cluster %q between x=%d..%d", l.name, cl, x0, x1))
				}
			}
			b.res.Values["ink_missing_"+l.name] = float64(bad)
		}
	})
	time.Sleep(50 * time.Millisecond)
	fyne.DoAndWait(func() {
		e := b.ed
		var cs []Cursor
		for i := range e7Lines {
			s := e.buf.Lines[i]
			br := e.clusterBreaks(s)
			c := br[len(br)/2]
			cs = append(cs, Cursor{Anchor: Pos{i, c}, Head: Pos{i, c}, Goal: -1})
		}
		// A selection over the CJK string.
		s := e.buf.Lines[1]
		a := strings.Index(s, "本")
		cs[1] = Cursor{Anchor: Pos{1, a}, Head: Pos{1, a + len("本語の")}, Goal: -1}
		e.SetCursors(cs)
	})
	b.settle(3)
	b.capture(shot)
	b.res.Notes = notes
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

// xcommit checks that non-ASCII text delivered by the X server as committed
// characters (what an IME sends on commit through XIM / XLookupString) reaches
// TypedRune and is inserted. xdotool types it by remapping a spare keycode to
// each keysym; there is no IME (IBus/Fcitx) in the container, so this does
// not exercise composition (preedit), only the commit path.
func (b *bench) xcommit() {
	fyne.DoAndWait(func() {
		b.ed.SetText("\n")
		b.w.Canvas().Focus(b.ed)
		b.ed.Refresh()
	})
	b.settle(3)
	b.xfocus()
	want := "日本語 é 👍"
	cmd := exec.Command("xdotool", "type", "--delay", "250", want)
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8") // xdotool needs a UTF-8 locale
	if err := cmd.Run(); err != nil {
		b.res.Notes = append(b.res.Notes, "xdotool: "+err.Error())
	}
	time.Sleep(500 * time.Millisecond)
	var got string
	fyne.DoAndWait(func() { got = b.ed.buf.Lines[0] })
	b.res.Values = map[string]float64{"commit_ok": boolF(got == want)}
	b.res.Notes = append(b.res.Notes, fmt.Sprintf("typed %q, buffer has %q", want, got))
}
