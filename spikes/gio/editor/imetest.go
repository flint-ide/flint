package main

// The IME test screen (phase 0b): `editor imetest`. The editor on the left,
// a live view of what the platform's input method does on the right:
//
//   - the composing range and text, the platform's view of the selection,
//     the caret and composition rectangles the widget reports (also drawn
//     over the editor: magenta = caret, cyan = composition);
//   - every key.Event, key.EditEvent, SelectionEvent, CompositionEvent and
//     SnippetEvent received and every SelectionCmd / SnippetCmd sent, with
//     timestamps, also written to a log file;
//   - the script of what to type and what a pass looks like (steps).
//
// The tester types, presses PASS / FAIL after each step (or F3 / F4), and
// sends back the log file and a screenshot.

import (
	"bufio"
	"flag"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const imeDoc = `// IME test document. Click in this editor first, then turn your input method on.
line two: 
x := "" // line three
alpha beta gamma
alpha beta gamma
alpha beta gamma
`

type imeStep struct {
	ID    string
	IME   string // any, ja, zh, ko
	Title string
	Line  int // 1-based line for the caret; 0: leave the caret where the tester put it
	Col   int // byte column; -1: end of line
	Do    []string
	Pass  []string
}

var imeSteps = []imeStep{
	{"G1", "any", "Plain typing still works", 2, -1,
		[]string{"Input method OFF (Latin / direct). Type: abc, press Backspace, type d."},
		[]string{"Line 2 ends with abd. Log: EditEvent per letter, no CompositionEvent."}},
	{"J1", "ja", "Japanese: convert and commit", 2, -1,
		[]string{"Select the Japanese input method (hiragana mode).",
			"Type nihongo. Press Space (convert), Space again (next candidate), then Enter to commit the highlighted candidate."},
		[]string{"While typing, the kana are underlined in yellow AT THE CARET, inside the document.",
			"The candidate window opens next to the caret (not at the window's corner or an old position).",
			"After Enter the line holds exactly the chosen text: no leftover kana, no Latin nihongo, caret after it.",
			"The first letter n was not lost."}},
	{"J2", "ja", "Japanese: commit as kana", 2, -1,
		[]string{"Type watashi, press Enter without converting."},
		[]string{"Line 2 ends with わたし, exactly."}},
	{"J3", "ja", "Japanese: cancel with Escape", 2, -1,
		[]string{"Type nihongo, then press Escape (once; if the preedit stays, once more: note how many)."},
		[]string{"The preedit disappears and nothing from it stays in the line. The editor still takes keys."}},
	{"J4", "ja", "Japanese: inside a line", 4, 6,
		[]string{"The caret is between 'alpha ' and 'beta'. Type kanji, Space, Enter."},
		[]string{"The text is inserted at the caret, 'beta gamma' is untouched and after it, the caret is behind the new text.",
			"The candidate window is next to the caret in the middle of the line (not at the line's end)."}},
	{"J5", "ja", "Japanese: several cursors", 0, 0,
		[]string{"Click the end of line 4, Alt+click (Option+click on macOS) the ends of lines 5 and 6: three carets.",
			"With the input method in DIRECT mode type xyz: it must appear at all three carets.",
			"Switch to hiragana, type nihongo, Space, Enter."},
		[]string{"xyz appears three times. The composition happens at ONE caret (the primary) and the committed text appears once, with no garbage anywhere; the other carets may disappear (known, by design). Note what you saw."}},
	{"J6", "ja", "Japanese: first letter of every composition", 2, -1,
		[]string{"Hiragana mode. Type ka Enter, ki Enter, ku Enter, ke Enter, ko Enter (without Space)."},
		[]string{"Line 2 ends with かきくけこ, exactly. For each, the preedit showed up at the first letter (known X11 bug: the first preedit is dropped)."}},
	{"C1", "zh", "Chinese: pinyin, choose a candidate", 2, -1,
		[]string{"Select the Pinyin input method (Chinese mode).",
			"Type nihao, press Space (first candidate). Then type zhongwen and choose the SECOND candidate with the key 2."},
		[]string{"The pinyin is shown as a preedit at the caret in the document (underlined), the candidate window sits next to the caret.",
			"Each commit inserts exactly the chosen hanzi, nothing else; the first letter was not lost."}},
	{"C2", "zh", "Chinese: commit the raw letters", 2, -1,
		[]string{"Type zhongwen and press Enter."},
		[]string{"The letters zhongwen are inserted as typed (Latin), once."}},
	{"C3", "zh", "Chinese: cancel with Escape", 2, -1,
		[]string{"Type zhongwen, press Escape."},
		[]string{"The preedit disappears; nothing from it stays in the line."}},
	{"C4", "zh", "Chinese: inside a line", 5, 6,
		[]string{"The caret is between 'alpha ' and 'beta'. Type zhongwen, Space."},
		[]string{"Inserted at the caret, the rest of the line untouched and after the new text; candidate window next to the caret."}},
	{"C5", "zh", "Chinese: candidate pages and punctuation", 2, -1,
		[]string{"Type shi, press the next-page key (= or . or PageDown) and the previous-page key (- or , or PageUp), then Escape.",
			"Then, in Chinese mode, type a comma and a full stop."},
		[]string{"Paging changes the candidates only: the preedit stays, no stray character reaches the line.",
			"The punctuation arrives as ，。 (full width) at the caret, with no stuck preedit."}},
	{"K1", "ko", "Korean (optional): Hangul", 2, -1,
		[]string{"Select a Hangul input method. Type gksrmf (2-set keyboard), then Space."},
		[]string{"The preedit goes ㅎ, 하, 한 at the caret; the line ends with 한글 (and a space)."}},
	{"X1", "any", "Backspace inside a composition", 2, -1,
		[]string{"With an IME that composes (Japanese or Chinese): type nihongo, press Backspace three times, then Escape."},
		[]string{"The preedit shrinks one step per Backspace; the text before and after the caret is untouched; after Escape nothing stays."}},
	{"X2", "any", "Click elsewhere while composing", 2, -1,
		[]string{"Type nihongo (do not commit), then click in the middle of line 5."},
		[]string{"The composition is committed or cancelled cleanly (note which): no stuck underline, no lost or duplicated text, and typing continues at the click."}},
	{"X3", "any", "Selection replaced by composed text", 4, 6,
		[]string{"Select the word beta with the mouse (drag over it). Type kanji, Space, Enter."},
		[]string{"The selected word is replaced by exactly the chosen text, nothing duplicated."}},
	{"X4", "any", "Switching away while composing", 2, -1,
		[]string{"Type nihongo (do not commit), switch to another window and back."},
		[]string{"No crash, no stuck preedit; note whether the composition was committed, cancelled or kept."}},
}

// imeLogger writes the log file and keeps the lines shown on screen.
type imeLogger struct {
	f     *os.File
	w     *bufio.Writer
	t0    time.Time
	lines []string
}

func (l *imeLogger) printf(f string, a ...any) {
	now := time.Now()
	s := fmt.Sprintf("%s +%9.3fms  ", now.Format("15:04:05.000"), float64(now.Sub(l.t0).Microseconds())/1000) + fmt.Sprintf(f, a...)
	l.lines = append(l.lines, s)
	if len(l.lines) > 3000 {
		l.lines = append([]string(nil), l.lines[len(l.lines)-2000:]...)
	}
	if l.w != nil {
		l.w.WriteString(s + "\n")
		l.w.Flush()
	}
}

func (l *imeLogger) raw(s string) {
	if l.w != nil {
		l.w.WriteString(s + "\n")
		l.w.Flush()
	}
}

type imeScreen struct {
	h       *host
	th      *material.Theme
	log     *imeLogger
	steps   []imeStep
	cur     int
	btn     [5]widget.Clickable // prev, next, PASS, FAIL, NOTE
	list    layout.List
	lastSt  string
	frameN  int
	evFrame int
	logPath string
	font    font.Font
	marks   map[string]string
}

func imeTestMain(args []string) {
	fs := flag.NewFlagSet("imetest", flag.ExitOnError)
	logPath := fs.String("log", "", "log file (default ime-log-<os>-<time>.txt in the current directory)")
	which := fs.String("ime", "all", "steps for: ja, zh, ko, all")
	w := fs.Int("w", 1600, "window width in dp")
	hh := fs.Int("h", 900, "window height in dp")
	script := fs.Bool("script", false, "print the test script as Markdown and exit")
	_ = fs.Parse(args)

	var steps []imeStep
	for _, st := range imeSteps {
		if *which == "all" || st.IME == "any" || st.IME == *which {
			steps = append(steps, st)
		}
	}
	if *script {
		printScript(steps)
		return
	}
	if *logPath == "" {
		*logPath = fmt.Sprintf("ime-log-%s-%s.txt", runtime.GOOS, time.Now().Format("20060102-150405"))
	}
	lg := &imeLogger{t0: time.Now()}
	f, err := os.Create(*logPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	lg.f, lg.w = f, bufio.NewWriter(f)
	abs, _ := filepath.Abs(*logPath)

	h := newHost("Gio IME test (phase 0b)", *w, *hh, true)
	s := &imeScreen{h: h, log: lg, steps: steps, logPath: abs, marks: map[string]string{}}
	s.th = material.NewTheme()
	s.th.Shaper = h.sh
	s.th.Palette.Fg = color.NRGBA{0xd4, 0xd4, 0xd4, 0xff}
	s.th.Palette.Bg = color.NRGBA{0x10, 0x12, 0x16, 0xff}
	s.font = font.Font{Typeface: font.Typeface(editorFont())}
	s.list.Axis = layout.Vertical
	s.list.ScrollToEnd = true

	h.ed.IMELog = func(dir, kind, detail string) {
		s.evFrame++
		lg.printf("%s %-16s %s", dir, kind, detail)
	}
	h.ed.KeyHook = s.keyHook
	h.ed.DebugIME = true
	h.ed.SetText(imeDoc)
	h.ed.Focus()
	h.custom = s.layout
	h.OnFrame = s.afterFrame
	s.header()
	s.gotoStep(0)

	fmt.Fprintln(os.Stderr, "IME test: log file", abs)
	go func() {
		h.loop()
		lg.printf("window closed")
		lg.f.Close()
		os.Exit(0)
	}()
	app.Main()
}

func (s *imeScreen) header() {
	l := s.log
	bi, _ := debug.ReadBuildInfo()
	gio := "?"
	if bi != nil {
		for _, d := range bi.Deps {
			if d.Path == "gioui.org" {
				gio = d.Version
			}
		}
	}
	l.raw("# Gio IME test, phase 0b")
	l.raw(fmt.Sprintf("# started   %s", time.Now().Format(time.RFC3339)))
	l.raw(fmt.Sprintf("# platform  %s/%s  %s  gio %s", runtime.GOOS, runtime.GOARCH, runtime.Version(), gio))
	l.raw(fmt.Sprintf("# font list %s", editorFont()))
	l.raw(fmt.Sprintf("# ui scale  SPIKE_UISCALE=%v", uiScale))
	for _, k := range []string{"XDG_SESSION_TYPE", "XDG_CURRENT_DESKTOP", "WAYLAND_DISPLAY", "DISPLAY", "XMODIFIERS", "GTK_IM_MODULE", "QT_IM_MODULE", "SDL_IM_MODULE", "GLFW_IM_MODULE", "INPUT_METHOD", "LANG", "LC_ALL"} {
		if v, ok := os.LookupEnv(k); ok {
			l.raw(fmt.Sprintf("# env       %s=%s", k, v))
		}
	}
	l.raw("# columns   wall clock, ms since start, direction (<- event from Gio, -> command to Gio), kind, detail")
	l.raw("# times are when the widget took the event from Gio's queue (start of the frame that handled it), not when the OS delivered it")
	l.raw("# lines: STATE = document/composition state after a frame that handled events; FRAME = timing of such a frame; STEP / MARK = tester's progress")
}

func (s *imeScreen) gotoStep(i int) {
	if i < 0 || i >= len(s.steps) {
		return
	}
	s.cur = i
	st := s.steps[i]
	s.log.printf("STEP %s %q", st.ID, st.Title)
	ed := s.h.ed
	if st.Line > 0 {
		ed.SetText(imeDoc)
		l := st.Line - 1
		c := st.Col
		if c < 0 || c > len(ed.buf.Lines[l]) {
			c = len(ed.buf.Lines[l])
		}
		ed.SetCursors([]Cursor{{Anchor: Pos{l, c}, Head: Pos{l, c}, Goal: -1}})
	}
	ed.Focus()
}

func (s *imeScreen) mark(what string) {
	st := s.steps[s.cur]
	s.marks[st.ID] = what
	s.log.printf("MARK %s %s", st.ID, what)
	s.h.ed.Focus()
}

// keyHook: F1/F2 step, F3 pass, F4 fail, F5 note. Consumed, so the editor
// never sees them; they are logged before the hook runs.
func (s *imeScreen) keyHook(k key.Event) bool {
	switch k.Name {
	case key.NameF1:
		s.gotoStep(s.cur + 1)
	case key.NameF2:
		s.gotoStep(s.cur - 1)
	case key.NameF3:
		s.mark("PASS")
	case key.NameF4:
		s.mark("FAIL")
	case key.NameF5:
		s.mark("NOTE")
	default:
		return false
	}
	return true
}

func (s *imeScreen) stateString() string {
	e := s.h.ed
	c := e.cursors[e.primary]
	comp := "none"
	ctext := ""
	if e.ime.compose.Start >= 0 {
		r := normR(e.ime.compose)
		hint := c.Head.Line
		from := e.ime.lines.pos(r.Start, hint)
		to := e.ime.lines.pos(r.End, hint)
		ctext = e.textRange(from, to)
		comp = fmt.Sprintf("[%d,%d)", r.Start, r.End)
	}
	line := ""
	if c.Head.Line < len(e.buf.Lines) {
		line = e.buf.Lines[c.Head.Line]
	}
	return fmt.Sprintf("composing=%s text=%s caret=%d:%d cursors=%d platform-selection=[%d,%d) line=%s",
		comp, quoteCP(ctext), c.Head.Line+1, c.Head.Col, len(e.cursors), e.ime.plat.Start, e.ime.plat.End, strings_q(line))
}

func strings_q(s string) string { return fmt.Sprintf("%q", s) }

func (s *imeScreen) afterFrame(fr frameRec) {
	s.frameN++
	if s.evFrame > 0 {
		st := s.stateString()
		if st != s.lastSt {
			s.log.printf("STATE %s", st)
			s.lastSt = st
		}
		s.log.printf("FRAME #%d events=%d layout=%.2fms frame=%.2fms present=%.2fms total=%.2fms", s.frameN, s.evFrame,
			ms(fr.LayoutEnd.Sub(fr.Start)), ms(fr.FrameEnd.Sub(fr.LayoutEnd)), ms(fr.Present.Sub(fr.FrameEnd)), ms(fr.Present.Sub(fr.Start)))
		s.evFrame = 0
	}
}

var (
	colPanelBg = color.NRGBA{0x10, 0x12, 0x16, 0xff}
	colHead    = color.NRGBA{0xf0, 0xc0, 0x40, 0xff}
	colDim     = color.NRGBA{0x90, 0x96, 0xa0, 0xff}
	colOK      = color.NRGBA{0x60, 0xd0, 0x70, 0xff}
	colBad     = color.NRGBA{0xff, 0x60, 0x60, 0xff}
)

func (s *imeScreen) layout(e app.FrameEvent, ops *op.Ops) {
	gtx := app.NewContext(ops, e)
	gtx.Metric.PxPerSp *= uiScale
	gtx.Metric.PxPerDp *= uiScale
	for i := range s.btn {
		for s.btn[i].Clicked(gtx) {
			switch i {
			case 0:
				s.gotoStep(s.cur - 1)
			case 1:
				s.gotoStep(s.cur + 1)
			case 2:
				s.mark("PASS")
			case 3:
				s.mark("FAIL")
			case 4:
				s.mark("NOTE")
			}
		}
	}
	// The editor takes the left part, at the window's origin: the positions it
	// reports to the input method are window coordinates.
	lw := e.Size.X * 11 / 20
	eg := gtx
	eg.Constraints = layout.Exact(image.Pt(lw, e.Size.Y))
	s.h.ed.Layout(eg)

	off := op.Offset(image.Pt(lw, 0)).Push(ops)
	pg := gtx
	pg.Constraints = layout.Exact(image.Pt(e.Size.X-lw, e.Size.Y))
	s.panel(pg)
	off.Pop()
}

func (s *imeScreen) label(gtx layout.Context, size float32, c color.NRGBA, maxLines int, f string, a ...any) layout.Dimensions {
	l := material.Label(s.th, unit.Sp(size), fmt.Sprintf(f, a...))
	l.Color = c
	l.Font = s.font
	l.MaxLines = maxLines
	return l.Layout(gtx)
}

func (s *imeScreen) panel(gtx layout.Context) {
	defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, colPanelBg)
	st := s.steps[s.cur]
	ed := s.h.ed
	inset := layout.UniformInset(unit.Dp(8))
	inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{}
		lab := func(size float32, c color.NRGBA, maxLines int, f string, a ...any) {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.label(gtx, size, c, maxLines, f, a...)
			}))
		}
		lab(13, colHead, 2, "Step %d/%d  %s  %s  [IME: %s]", s.cur+1, len(s.steps), st.ID, st.Title, st.IME)
		for _, d := range st.Do {
			lab(13, s.th.Palette.Fg, 0, "DO    %s", d)
		}
		for _, p := range st.Pass {
			lab(13, colOK, 0, "PASS  %s", p)
		}
		if m, ok := s.marks[st.ID]; ok {
			c := colOK
			if m == "FAIL" {
				c = colBad
			}
			lab(13, c, 1, "marked: %s", m)
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			names := []string{"Prev F2", "Next F1", "PASS F3", "FAIL F4", "NOTE F5"}
			var kids []layout.FlexChild
			for i := range s.btn {
				i := i
				kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.UniformInset(unit.Dp(2)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						b := material.Button(s.th, &s.btn[i], names[i])
						b.TextSize = unit.Sp(12)
						b.Inset = layout.UniformInset(unit.Dp(5))
						return b.Layout(gtx)
					})
				}))
			}
			return layout.Flex{}.Layout(gtx, kids...)
		}))
		lab(12, colDim, 1, "Keys: F1 next, F2 previous, F3 PASS, F4 FAIL, F5 NOTE (fn+F1.. on a Mac laptop). Buttons give the focus back to the editor.")
		lab(13, colHead, 1, "LIVE  %s/%s  px/dp %.2f  window %dx%d px  log %s", runtime.GOOS, runtime.GOARCH, s.h.pxPerDp*uiScale, s.h.size.X, s.h.size.Y, filepath.Base(s.logPath))
		c := ed.cursors[ed.primary]
		comp := "none"
		ctext := ""
		if ed.ime.compose.Start >= 0 {
			r := normR(ed.ime.compose)
			from := ed.ime.lines.pos(r.Start, c.Head.Line)
			to := ed.ime.lines.pos(r.End, c.Head.Line)
			ctext = ed.textRange(from, to)
			comp = fmt.Sprintf("[%d,%d)", r.Start, r.End)
		}
		composing := colDim
		if comp != "none" {
			composing = colOK
		}
		lab(13, composing, 1, "composing range  %s   text %s", comp, strings.TrimSpace(ctext))
		lab(12, s.th.Palette.Fg, 1, "platform selection [%d,%d)  caret %d:%d  cursors %d  compositions seen %d  edits %d",
			ed.ime.plat.Start, ed.ime.plat.End, c.Head.Line+1, c.Head.Col, len(ed.cursors), ed.ime.CompositionEvents, ed.ime.EditEvents)
		cr := ed.ime.sentCaret
		lab(12, s.th.Palette.Fg, 1, "caret rect reported (magenta)  x=%.0f y=%.0f w=2 h=%.0f  (baseline %.0f, ascent %.0f, descent %.0f)",
			cr.Pos.X, cr.Pos.Y-cr.Ascent, cr.Ascent+cr.Descent, cr.Pos.Y, cr.Ascent, cr.Descent)
		lab(12, s.th.Palette.Fg, 1, "composition rect reported (cyan)  %v", ed.ime.sentBounds)
		lab(12, colDim, 1, "line  %q", ed.buf.Lines[c.Head.Line])
		lab(13, colHead, 1, "EVENT LOG  <- from Gio   -> to Gio   (full log in the file)")
		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			n := len(s.log.lines)
			return s.list.Layout(gtx, n, func(gtx layout.Context, i int) layout.Dimensions {
				return s.label(gtx, 11, s.th.Palette.Fg, 1, "%s", s.log.lines[i])
			})
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func printScript(steps []imeStep) {
	for i, st := range steps {
		fmt.Printf("### %d. %s: %s\n\n", i+1, st.ID, st.Title)
		fmt.Printf("IME: %s. Caret: ", st.IME)
		switch {
		case st.Line == 0:
			fmt.Println("placed by you (see the steps).")
		case st.Col < 0:
			fmt.Printf("end of line %d (set by the program).\n", st.Line)
		default:
			fmt.Printf("line %d, byte column %d (set by the program).\n", st.Line, st.Col)
		}
		fmt.Println()
		for _, d := range st.Do {
			fmt.Printf("- Do: %s\n", d)
		}
		for _, p := range st.Pass {
			fmt.Printf("- Pass: %s\n", p)
		}
		fmt.Println()
	}
}
