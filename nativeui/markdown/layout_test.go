package markdown

import (
	"image"
	"runtime"
	"sort"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

func TestWrapRespectsWidth(t *testing.T) {
	src := strings.Repeat("lorem ipsum dolor sit amet ", 20)
	h := newHarness(t, Options{Padding: &Padding{}}, src)
	tb := h.v.sc.texts[0]
	if len(tb.lines) < 3 {
		t.Fatalf("expected the paragraph to wrap, got %d lines", len(tb.lines))
	}
	for i, l := range tb.lines {
		if r := lineRight(l); r > float32(h.size.X)+0.5 {
			t.Errorf("line %d ends at %.1f, past the width %d", i, r, h.size.X)
		}
		if i > 0 && l.y <= tb.lines[i-1].y {
			t.Errorf("line %d not below line %d", i, i-1)
		}
	}
	// Spaces at a wrap don't show, and copying gives single spaces.
	if got := string(tb.text); got != strings.TrimSpace(src) && got != strings.TrimRight(src, " ") {
		t.Errorf("plain text = %q", got)
	}
	for _, line := range visibleLines(tb) {
		if line != strings.TrimSpace(line) {
			t.Errorf("line %q has spaces at an edge", line)
		}
	}
	// A narrower view wraps into more lines.
	h.size.X = 300
	h.frame()
	if n := len(h.v.sc.texts[0].lines); n <= len(tb.lines) {
		t.Errorf("at width 300: %d lines, at 600: %d", n, len(tb.lines))
	}
}

func TestLongWordIsCut(t *testing.T) {
	word := strings.Repeat("a", 300)
	h := newHarness(t, Options{Padding: &Padding{}}, "x "+word+" y")
	tb := h.v.sc.texts[0]
	if len(tb.lines) < 3 {
		t.Fatalf("lines = %d, want the long word cut over several", len(tb.lines))
	}
	joined := strings.Join(visibleLines(tb), "")
	if strings.ReplaceAll(joined, " ", "") != "x"+word+"y" {
		t.Errorf("cut text lost characters: %q", joined)
	}
	for i, l := range tb.lines {
		if lineRight(l) > float32(h.size.X)+0.5 {
			t.Errorf("line %d overflows: %.1f", i, lineRight(l))
		}
	}
}

func TestSoftAndHardBreaks(t *testing.T) {
	h := newHarness(t, Options{}, "one\ntwo  \nthree")
	tb := h.v.sc.texts[0]
	if got := visibleLines(tb); len(got) != 2 || got[0] != "one two" || got[1] != "three" {
		t.Errorf("lines = %q (a soft break is a space, a hard break a new line)", got)
	}
	if string(tb.text) != "one two\nthree" {
		t.Errorf("plain = %q", string(tb.text))
	}
}

func TestCJKBreaksBetweenCharacters(t *testing.T) {
	h := newHarness(t, Options{Padding: &Padding{}}, strings.Repeat("日本語", 60))
	if n := len(h.v.sc.texts[0].lines); n < 2 {
		t.Errorf("CJK text did not wrap: %d lines", n)
	}
}

func TestHeadingsAndAnchors(t *testing.T) {
	h := newHarness(t, Options{}, "# Title\n\ntext\n\n## Second *one*\n\n### Third\n")
	sc := h.v.sc
	for _, id := range []string{"title", "second-one", "third"} {
		if _, ok := sc.anchors[id]; !ok {
			t.Errorf("no anchor %q in %v", id, sc.anchors)
		}
	}
	if !(sc.headingY[0] < sc.headingY[1] && sc.headingY[1] < sc.headingY[2]) {
		t.Errorf("heading y not increasing: %v", sc.headingY)
	}
	px := func(i int) float32 { return sc.texts[i].lines[0].frags[0].rs.px }
	// Blocks: title, text, second, third.
	if !(px(0) > px(2) && px(2) > px(3) && px(3) > px(1)) {
		t.Errorf("heading sizes: h1 %.1f h2 %.1f h3 %.1f body %.1f", px(0), px(2), px(3), px(1))
	}
	if !sc.texts[0].lines[0].frags[0].rs.fk.bold {
		t.Error("headings are bold")
	}
	// h1 and h2 have a rule under them in the preview, not in the compact look.
	rules := func(h *harness) int {
		n := 0
		for _, f := range h.v.sc.fills {
			if f.r.y1-f.r.y0 <= 1.01 && f.col == h.th.Color("--border") {
				n++
			}
		}
		return n
	}
	if rules(h) != 2 {
		t.Errorf("rules under headings = %d, want 2", rules(h))
	}
	c := newHarness(t, Options{Compact: true}, "# Title\n\ntext\n\n## Second\n")
	if rules(c) != 0 {
		t.Errorf("compact look draws %d heading rules", rules(c))
	}
}

func TestCompactLook(t *testing.T) {
	src := "text\n\ntext2"
	full := newHarness(t, Options{}, src)
	compact := newHarness(t, Options{Compact: true}, src)
	if fp, cp := full.v.sc.texts[0].lines[0].frags[0].rs.px, compact.v.sc.texts[0].lines[0].frags[0].rs.px; fp != 14 || cp != 13 {
		t.Errorf("body px = %v / %v, want 14 / 13", fp, cp)
	}
	if full.v.sc.texts[0].x != 40 || compact.v.sc.texts[0].x != 0 {
		t.Errorf("content x = %v / %v, want 40 / 0 (padding)", full.v.sc.texts[0].x, compact.v.sc.texts[0].x)
	}
	gap := func(h *harness) float32 {
		a, b := h.v.sc.texts[0], h.v.sc.texts[1]
		return b.y - (a.y + a.h)
	}
	if gap(full) <= gap(compact) {
		t.Errorf("paragraph gap %v (preview) must exceed %v (compact)", gap(full), gap(compact))
	}
}

func TestInlineCodeAndLinkStyles(t *testing.T) {
	h := newHarness(t, Options{}, "a `code` [link](https://x.dev) ~~gone~~ **b**")
	_, code := h.findText("code")
	if !code.rs.code || !code.rs.fk.mono || code.padL == 0 || code.padR == 0 {
		t.Errorf("code frag = %+v", code)
	}
	_, link := h.findText("link")
	if !link.rs.underline || link.rs.col != h.th.Color("--syn-function") || link.link != "https://x.dev" {
		t.Errorf("link frag = %+v", link)
	}
	_, gone := h.findText("gone")
	if !gone.rs.strike {
		t.Error("strikethrough")
	}
	_, b := h.findText("b")
	if !b.rs.fk.bold {
		t.Error("bold")
	}
}

func TestListMarkers(t *testing.T) {
	h := newHarness(t, Options{}, "- a\n  - b\n    - c\n\n3. x\n4. y\n")
	sc := h.v.sc
	marks := append([]mark(nil), sc.marks...)
	sort.Slice(marks, func(i, j int) bool { return marks[i].y < marks[j].y })
	var kinds []markKind
	for _, m := range marks {
		kinds = append(kinds, m.kind)
	}
	want := []markKind{markDisc, markCircle, markSquare, markNumber, markNumber}
	if len(kinds) != len(want) {
		t.Fatalf("marks = %v", kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("mark %d = %v, want %v", i, kinds[i], want[i])
		}
	}
	// Each marker sits on the baseline of its item's first line, left of it.
	for i, txt := range []string{"a", "b", "c", "x", "y"} {
		_, f := h.findText(txt)
		var line *line
		for _, tb := range sc.texts {
			for li := range tb.lines {
				for _, ff := range tb.lines[li].frags {
					if ff.text == txt {
						line = &tb.lines[li]
					}
				}
			}
		}
		m := marks[i]
		if m.kind == markNumber {
			if m.y != line.base {
				t.Errorf("number %d baseline %v, text %v", i, m.y, line.base)
			}
		} else if m.y < line.base-line.h || m.y > line.base {
			t.Errorf("bullet %d at y %v, line %v…%v", i, m.y, line.y, line.base)
		}
		if m.x >= f.x {
			t.Errorf("marker %d at x %v is not left of its text at %v", i, m.x, f.x)
		}
	}
	if marks[1].x <= marks[0].x || marks[2].x <= marks[1].x {
		t.Errorf("nested markers not indented: %v", marks)
	}
	if marks[3].sh == nil || len(marks[3].sh.glyphs) == 0 {
		t.Error("numbered marker has no glyphs")
	}
}

func TestTaskListBoxes(t *testing.T) {
	h := newHarness(t, Options{}, "- [x] done\n- [ ] open\n")
	var boxes []bool
	for _, tb := range h.v.sc.texts {
		for _, l := range tb.lines {
			for _, f := range l.frags {
				if f.kind == aBox {
					boxes = append(boxes, f.checked)
				}
			}
		}
	}
	if len(boxes) != 2 || !boxes[0] || boxes[1] {
		t.Errorf("boxes = %v, want [true false]", boxes)
	}
	if got := h.blockTexts(); got[0] != "[x] done" || got[1] != "[ ] open" {
		t.Errorf("copied text = %q", got)
	}
}

func TestCodeBlockHighlightedByFence(t *testing.T) {
	src := "```go\nfunc main() {\n\treturn // x\n}\n```\n\n```nosuchlang\nfunc main() {}\n```\n"
	h := newHarness(t, Options{}, src)
	var goBlock, plain *textBlock
	for _, tb := range h.v.sc.texts {
		if tb.code && goBlock == nil {
			goBlock = tb
		} else if tb.code {
			plain = tb
		}
	}
	kw := h.th.Color("--syn-keyword")
	cm := h.th.Color("--syn-comment")
	var sawKeyword, sawComment bool
	for _, l := range goBlock.lines {
		for _, f := range l.frags {
			if f.text == "func" && f.rs.col == kw {
				sawKeyword = true
			}
			if strings.HasPrefix(f.text, "// x") && f.rs.col == cm {
				sawComment = true
			}
		}
	}
	if !sawKeyword || !sawComment {
		t.Errorf("highlighting: keyword %v comment %v", sawKeyword, sawComment)
	}
	for _, l := range plain.lines {
		for _, f := range l.frags {
			if f.rs.col != h.th.Color("--fg") {
				t.Errorf("unknown language must draw plain, got %v", f.rs.col)
			}
		}
	}
	if !goBlock.lines[0].frags[0].rs.fk.mono {
		t.Error("code is monospace")
	}
	// Tabs are expanded in the display and in the copied text.
	if got := string(goBlock.text); got != "func main() {\n    return // x\n}" {
		t.Errorf("code text = %q", got)
	}
	// The block's background and border.
	n := 0
	for _, f := range h.v.sc.fills {
		if f.col == h.th.Color("--bg") && f.radii[0] > 0 {
			n++
		}
	}
	if n != 2 {
		t.Errorf("code backgrounds = %d, want 2", n)
	}
}

func TestCustomHighlighterOption(t *testing.T) {
	called := ""
	h := newHarness(t, Options{Highlight: func(lang string) syntaxHL { called = lang; return nil }}, "```Rust\nfn x() {}\n```\n")
	if called != "rust" {
		t.Errorf("highlight asked for %q, want rust", called)
	}
	_ = h
}

func TestQuoteBarSpansItsText(t *testing.T) {
	h := newHarness(t, Options{}, "before\n\n> quoted *text*\n>\n> second\n\nafter")
	border := h.th.Color("--border")
	var bar *fill
	for i, f := range h.v.sc.fills {
		if f.col == border && f.r.x1-f.r.x0 == 3 {
			bar = &h.v.sc.fills[i]
		}
	}
	if bar == nil {
		t.Fatal("no quote bar")
	}
	q1, q2 := h.v.sc.texts[1], h.v.sc.texts[2]
	if bar.r.y0 != q1.y || bar.r.y1 != q2.y+q2.h {
		t.Errorf("bar %v…%v, quote text %v…%v", bar.r.y0, bar.r.y1, q1.y, q2.y+q2.h)
	}
	if q1.x <= bar.r.x1 {
		t.Errorf("quote text at %v is not right of the bar ending at %v", q1.x, bar.r.x1)
	}
	if q1.color != h.th.Color("--fg-muted") || h.v.sc.texts[0].color != h.th.Color("--fg") {
		t.Errorf("quote text colour %v", q1.color)
	}
}

func TestTableLayout(t *testing.T) {
	src := "| L | C | R |\n|:--|:-:|--:|\n| a | b | c |\n| a long long long long long long long long long cell | `x` | yy |\n"
	h := newHarness(t, Options{Padding: &Padding{}}, src)
	var cells []*textBlock
	for _, tb := range h.v.sc.texts {
		cells = append(cells, tb)
	}
	if len(cells) != 9 {
		t.Fatalf("cells = %d, want 9", len(cells))
	}
	// Row-major order; columns line up.
	for r := 1; r < 3; r++ {
		for c := 0; c < 3; c++ {
			if cells[r*3+c].x != cells[c].x {
				t.Errorf("cell %d,%d x = %v, header x = %v", r, c, cells[r*3+c].x, cells[c].x)
			}
		}
	}
	// Header bold, centred by default; right-aligned cell ends at its column edge.
	if !cells[0].lines[0].frags[0].rs.fk.bold {
		t.Error("header cell must be bold")
	}
	right := cells[2*3+2]
	if got, want := lineRight(right.lines[0]), right.x+right.w; got < want-0.5 || got > want+0.5 {
		t.Errorf("right-aligned cell ends at %v, column at %v", got, want)
	}
	centre := cells[1*3+1]
	l := centre.lines[0]
	mid := (l.frags[0].x + lineRight(l)) / 2
	if cx := centre.x + centre.w/2; mid < cx-1 || mid > cx+1 {
		t.Errorf("centred cell middle %v, column middle %v", mid, cx)
	}
	// Copying a table: cells of a row joined by tabs, rows by newlines.
	h.v.SelectAll()
	if got, want := h.v.SelectedText(), "L\tC\tR\na\tb\tc\na long long long long long long long long long cell\tx\tyy"; got != want {
		t.Errorf("table text = %q, want %q", got, want)
	}
	// Narrow: the table shrinks to the width by wrapping its cells.
	h.size.X = 260
	h.frame()
	long := h.v.sc.texts[2*3]
	if len(long.lines) < 2 {
		t.Errorf("long cell did not wrap at width 260: %v", visibleLines(long))
	}
	for _, tb := range h.v.sc.texts {
		if tb.x+tb.w > 260.5 {
			t.Errorf("cell at x %v w %v overflows 260", tb.x, tb.w)
		}
	}
	// The grid: (rows+1) horizontal and (cols+1) vertical lines.
	lines := 0
	for _, f := range h.v.sc.fills {
		if f.col == h.th.Color("--border") {
			lines++
		}
	}
	if lines != 4+4 {
		t.Errorf("grid lines = %d, want 8", lines)
	}
}

func TestSelectAllTextAcrossBlocks(t *testing.T) {
	src := "# Title\n\npara **one**\nsoft\n\n- a\n- b\n  - c\n\n> q\n\n```go\nx := 1\n```\n\nend"
	h := newHarness(t, Options{}, src)
	h.v.SelectAll()
	want := "Title\n\npara one soft\n\na\nb\nc\n\nq\n\nx := 1\n\nend"
	if got := h.v.SelectedText(); got != want {
		t.Errorf("text:\n got %q\nwant %q", got, want)
	}
	if h.v.Text() != want {
		t.Errorf("Text() = %q", h.v.Text())
	}
}

func TestEmbeddedSizesToContent(t *testing.T) {
	h := newHarness(t, Options{Embedded: true, Compact: true}, strings.Repeat("word ", 400))
	h.ops.Reset()
	gtx := h.gtxWith(0, 5000)
	d := h.v.Layout(gtx, h.th, testShaper)
	if float32(d.Size.Y) < h.v.ContentHeight() || float32(d.Size.Y) > h.v.ContentHeight()+1 {
		t.Errorf("height %d, content %v", d.Size.Y, h.v.ContentHeight())
	}
	if d.Size.X != h.size.X {
		t.Errorf("width %d", d.Size.X)
	}
	// An embedded view doesn't scroll itself.
	h.v.ScrollTo(100)
	h.ops.Reset()
	h.v.Layout(h.gtxWith(0, 5000), h.th, testShaper)
	if h.v.ScrollY() != 0 {
		t.Errorf("embedded scrollY = %v", h.v.ScrollY())
	}
}

func TestSetSourceKeepsStateAndSkipsWork(t *testing.T) {
	h := newHarness(t, Options{}, "a\n\nb")
	gen := h.v.gen
	h.v.SetSource("a\n\nb")
	if h.v.gen != gen {
		t.Error("same text must not re-parse")
	}
	h.v.SelectAll()
	h.v.SetSource("a\n\nb\n\nc")
	h.frame()
	if h.v.SelectedText() != "" {
		t.Error("a new text drops the selection")
	}
	if len(h.v.sc.texts) != 3 {
		t.Errorf("blocks = %d", len(h.v.sc.texts))
	}
}

func TestScrollingAndAnchors(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 40; i++ {
		sb.WriteString("## Section ")
		sb.WriteString(string(rune('A' + i%26)))
		sb.WriteString(strings.Repeat("x", i/26))
		sb.WriteString("\n\ntext text text\n\n")
	}
	h := newHarness(t, Options{}, sb.String())
	h.scroll(10, f32pt(100, 100), 0) // one X11 wheel notch: three lines
	if got := h.v.ScrollY(); runtime.GOOS == "linux" && (got < 60 || got > 90) || runtime.GOOS != "linux" && got != 10 {
		t.Errorf("one notch scrolled %v", got)
	}
	h.scroll(1e6, f32pt(100, 100), 0)
	maxY := h.v.ContentHeight() - float32(h.size.Y)
	if h.v.ScrollY() != maxY {
		t.Errorf("scroll past the end = %v, want %v", h.v.ScrollY(), maxY)
	}
	h.scroll(-1e6, f32pt(100, 100), 0)
	if h.v.ScrollY() != 0 {
		t.Errorf("scroll before the start = %v", h.v.ScrollY())
	}
	if !h.v.ScrollToAnchor("section-j") {
		t.Fatal("anchor section-j unknown")
	}
	h.frame()
	if y := h.v.sc.anchors["section-j"]; h.v.ScrollY() != y {
		t.Errorf("anchor scroll %v, heading at %v", h.v.ScrollY(), y)
	}
	if h.v.ScrollToAnchor("nope") {
		t.Error("unknown anchor reported found")
	}
	// Split mode: the section at the editor's line (4 source lines a section).
	h.v.ScrollToSourceLine(4*10 + 2)
	h.frame()
	if want := h.v.sc.headingY[10] - 8; h.v.ScrollY() != want {
		t.Errorf("line scroll %v, want %v", h.v.ScrollY(), want)
	}
	h.v.ScrollToSourceLine(0)
	h.frame()
	if h.v.ScrollY() != 0 {
		t.Errorf("before the first heading: scroll %v, want 0", h.v.ScrollY())
	}
	// Keyboard.
	h.click(h.windowPoint(100, 30))
	h.key(key.NamePageDown, 0)
	if h.v.ScrollY() < 300 {
		t.Errorf("page down: %v", h.v.ScrollY())
	}
	h.key(key.NameEnd, 0)
	if h.v.ScrollY() != maxY {
		t.Errorf("end: %v", h.v.ScrollY())
	}
	h.key(key.NameHome, 0)
	if h.v.ScrollY() != 0 {
		t.Errorf("home: %v", h.v.ScrollY())
	}
}

func TestScrollbarDrag(t *testing.T) {
	h := newHarness(t, Options{}, strings.Repeat("para\n\n", 200))
	y, th, ok := h.v.thumb(image.Rect(0, 0, h.size.X, h.size.Y))
	if !ok {
		t.Fatal("no scrollbar thumb")
	}
	x := float32(h.size.X) - 3
	h.pointer(pointer.Move, f32pt(x, y+th/2), 0, 0)
	h.pointer(pointer.Press, f32pt(x, y+th/2), pointer.ButtonPrimary, 0)
	h.pointer(pointer.Move, f32pt(x, y+th/2+100), pointer.ButtonPrimary, 0)
	h.pointer(pointer.Release, f32pt(x, y+th/2+100), 0, 0)
	if h.v.ScrollY() <= 0 {
		t.Errorf("dragging the thumb did not scroll: %v", h.v.ScrollY())
	}
}

func TestDefaultHighlightFenceNames(t *testing.T) {
	for _, lang := range []string{"go", "Go", "golang", "python", "py", "js", "javascript", "ts", "tsx", "json", "yaml", "yml", "sh", "bash",
		"sql", "css", "html", "xml", "rust", "rs", "toml", "dockerfile", "markdown", "md", "proto", "gomod"} {
		if DefaultHighlight(lang) == nil {
			t.Errorf("no highlighter for fence %q", lang)
		}
	}
	for _, lang := range []string{"", "nosuchlang", "text", "plain"} {
		if DefaultHighlight(lang) != nil {
			t.Errorf("highlighter for fence %q", lang)
		}
	}
}
