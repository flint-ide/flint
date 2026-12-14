package markdown

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

func testPNG(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 200, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

type linkLog struct{ got []Link }

func (l *linkLog) fn(x Link) { l.got = append(l.got, x) }

const linkDoc = "[ext](https://example.com/x) [mail](mailto:a@b.c) [file](docs/other.md#frag) [out](../../etc/passwd) " +
	"[ftp](ftp://x/y) [js](javascript:alert\\(1\\)) [anchor](#target) filler\n\n" +
	"## Target\n\nmore text here\n"

func TestLinkClickCallback(t *testing.T) {
	log := &linkLog{}
	h := newHarness(t, Options{OnLink: log.fn, Path: "/work/proj/readme.md", Roots: []string{"/work/proj"}}, linkDoc)
	for _, c := range []struct {
		text string
		want *Link
	}{
		{"ext", &Link{Kind: LinkExternal, Href: "https://example.com/x"}},
		{"mail", &Link{Kind: LinkExternal, Href: "mailto:a@b.c"}},
		{"file", &Link{Kind: LinkFile, Href: "docs/other.md#frag", Path: "/work/proj/docs/other.md"}},
		{"out", nil},    // outside the open folders: ignored, as the web UI does
		{"ftp", nil},    // not http(s), mailto or relative
		{"js", nil},     // dropped by the parser: plain text
		{"anchor", nil}, // scrolls, no callback
	} {
		log.got = nil
		p, f := h.findText(c.text)
		if c.text == "js" && f.link != "" {
			t.Fatalf("javascript: link kept: %q", f.link)
		}
		h.click(p)
		switch {
		case c.want == nil && len(log.got) != 0:
			t.Errorf("%s: callback got %+v", c.text, log.got)
		case c.want != nil && (len(log.got) != 1 || log.got[0] != *c.want):
			t.Errorf("%s: callback got %+v, want %+v", c.text, log.got, *c.want)
		}
	}
}

func TestAnchorLinkScrollsView(t *testing.T) {
	log := &linkLog{}
	src := "[go](#target) and [enc](#t%61rget)\n\n" + strings.Repeat("filler\n\n", 60) + "## Target\n\nend\n"
	h := newHarness(t, Options{OnLink: log.fn}, src)
	p, _ := h.findText("go")
	h.click(p)
	if y := h.v.sc.anchors["target"]; y == 0 || h.v.ScrollY() != min(y, h.v.ContentHeight()-float32(h.size.Y)) {
		t.Errorf("scrollY %v, heading at %v", h.v.ScrollY(), y)
	}
	if len(log.got) != 0 {
		t.Errorf("anchor reported to the host: %+v", log.got)
	}
	// Percent-encoded fragments are decoded.
	h.v.ScrollTo(0)
	h.frame()
	p, _ = h.findText("enc")
	h.click(p)
	if h.v.ScrollY() == 0 {
		t.Error("encoded anchor did not scroll")
	}
}

func TestExternalLinkWithoutPath(t *testing.T) {
	log := &linkLog{}
	h := newHarness(t, Options{OnLink: log.fn, Compact: true}, "[a](https://x.dev) [b](rel.md)")
	pa, _ := h.findText("a")
	pb, _ := h.findText("b")
	h.click(pa)
	h.click(pb)
	if len(log.got) != 1 || log.got[0].Kind != LinkExternal {
		t.Errorf("links = %+v (a relative link needs a file to resolve against)", log.got)
	}
}

func TestDragFromLinkIsNotAClick(t *testing.T) {
	log := &linkLog{}
	h := newHarness(t, Options{OnLink: log.fn}, "[some long link text](https://x.dev) and more words here")
	p, _ := h.findLink("https://x.dev")
	end := f32pt(p.X+120, p.Y)
	h.drag(p, end)
	if len(log.got) != 0 {
		t.Errorf("a drag started on a link opened it: %+v", log.got)
	}
	if h.v.SelectedText() == "" {
		t.Error("the drag selected nothing")
	}
}

func TestCursorOverLinkAndText(t *testing.T) {
	h := newHarness(t, Options{}, "plain words [link](https://x.dev)")
	pl, _ := h.findLink("https://x.dev")
	h.move(pl)
	h.frame()
	if c := h.r.Cursor(); c != pointer.CursorPointer {
		t.Errorf("cursor over link = %v", c)
	}
	if h.v.HoveredLink() != "https://x.dev" {
		t.Errorf("HoveredLink = %q", h.v.HoveredLink())
	}
	pt, _ := h.findText("plain")
	h.move(pt)
	h.frame()
	if c := h.r.Cursor(); c != pointer.CursorText {
		t.Errorf("cursor over text = %v", c)
	}
	if h.v.HoveredLink() != "" {
		t.Errorf("HoveredLink = %q", h.v.HoveredLink())
	}
}

func TestSelectDragAndCopy(t *testing.T) {
	h := newHarness(t, Options{}, "alpha beta gamma\n\ndelta epsilon zeta\n\neta theta")
	a, fa := h.findText("beta")
	b, _ := h.findText("epsilon")
	start := f32pt(fa.x, a.Y) // the left edge of "beta"
	h.drag(start, f32pt(b.X, b.Y))
	got := h.v.SelectedText()
	if !strings.HasPrefix(got, "beta gamma\n\ndelta ep") {
		t.Errorf("selected %q", got)
	}
	h.key("C", key.ModShortcut)
	if cb := h.clipboard(); cb != got {
		t.Errorf("clipboard %q, want %q", cb, got)
	}
	// A click elsewhere clears it.
	h.click(f32pt(300, 380))
	if h.v.SelectedText() != "" {
		t.Errorf("click did not clear the selection: %q", h.v.SelectedText())
	}
	// Select all with the shortcut.
	h.key("A", key.ModShortcut)
	if h.v.SelectedText() != "alpha beta gamma\n\ndelta epsilon zeta\n\neta theta" {
		t.Errorf("select all = %q", h.v.SelectedText())
	}
	// Dragging upwards selects the same range backwards.
	h.v.ClearSelection()
	h.drag(f32pt(b.X, b.Y), start)
	if !strings.HasPrefix(h.v.SelectedText(), "beta gamma") {
		t.Errorf("backwards drag selected %q", h.v.SelectedText())
	}
}

func TestDoubleAndTripleClick(t *testing.T) {
	h := newHarness(t, Options{}, "alpha beta gamma\n\nsecond paragraph")
	p, _ := h.findText("beta")
	h.pointer(pointer.Press, p, pointer.ButtonPrimary, 0)
	h.pointer(pointer.Release, p, 0, 0)
	h.pointer(pointer.Press, p, pointer.ButtonPrimary, 0)
	h.pointer(pointer.Release, p, 0, 0)
	if got := h.v.SelectedText(); got != "beta" {
		t.Errorf("double click selected %q", got)
	}
	h.pointer(pointer.Press, p, pointer.ButtonPrimary, 0)
	h.pointer(pointer.Release, p, 0, 0)
	if got := h.v.SelectedText(); got != "alpha beta gamma" {
		t.Errorf("triple click selected %q", got)
	}
}

func TestSelectionHighlightCoversFragments(t *testing.T) {
	h := newHarness(t, Options{}, "one two three")
	h.v.SelectAll()
	h.frame()
	// Painting must not panic and the selection stays over the whole block.
	from, to := h.v.sel.rangeIn(0, len(h.v.sc.texts[0].text))
	if from != 0 || to != len("one two three") {
		t.Errorf("range = %d…%d", from, to)
	}
}

func TestImagesLocalPaths(t *testing.T) {
	dir := tempTree(t, map[string][]byte{
		"docs/a.png":   testPNG(40, 20),
		"docs/big.png": testPNG(900, 30),
		"docs/s.svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"/>`),
		"docs/bad.png": []byte("not an image"),
	})
	outside := tempTree(t, map[string][]byte{"secret.png": testPNG(8, 8)})
	if err := os.Symlink(outside, filepath.Join(dir, "docs", "link")); err != nil {
		t.Skip("no symlinks:", err)
	}
	src := "![ok](a.png) ![wide](big.png) ![vec](s.svg) ![bad](bad.png) ![gone](missing.png) ![up](../../../../etc/hostname) ![sym](link/secret.png) ![abs](" + filepath.Join(outside, "secret.png") + ")"
	h := newHarness(t, Options{Path: filepath.Join(dir, "docs", "readme.md"), Roots: []string{dir}, Compact: true}, src)
	h.v.WaitImages()
	h.frame()
	h.frame()
	images := map[string]*frag{}
	var alts []string
	for _, tb := range h.v.sc.texts {
		for _, l := range tb.lines {
			for i := range l.frags {
				f := l.frags[i]
				if f.kind == aImage {
					images[f.text] = &l.frags[i]
				}
			}
		}
		alts = append(alts, string(tb.text))
	}
	if f := images["ok"]; f == nil || f.imgW != 40 || f.imgH != 20 {
		t.Errorf("ok image = %+v", f)
	}
	// A 900 px wide image is scaled down to the 600 px view, keeping its shape.
	if f := images["wide"]; f == nil || f.imgW != 600 || f.imgH != 20 {
		t.Errorf("wide image = %+v", f)
	}
	text := strings.Join(alts, "|")
	for _, want := range []string{
		"vec (format not supported)", "bad (not found)", "gone (not found)", "up (not found)", "sym (not found)", "abs (not found)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text %q lacks %q", text, want)
		}
	}
	// The line is as tall as the tallest image.
	if h.v.sc.texts[0].lines[0].h < 20 {
		t.Errorf("line height %v", h.v.sc.texts[0].lines[0].h)
	}
}

func TestImageTooLarge(t *testing.T) {
	dir := tempTree(t, nil)
	big := filepath.Join(dir, "big.png")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxImageBytes + 1); err != nil { // sparse
		t.Fatal(err)
	}
	f.Close()
	h := newHarness(t, Options{Path: filepath.Join(dir, "r.md"), Roots: []string{dir}}, "![huge](big.png)")
	h.v.WaitImages()
	h.frame()
	if got := strings.Join(h.blockTexts(), ""); got != "huge (too large to preview)" {
		t.Errorf("text = %q", got)
	}
}

func TestDataURLImage(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("![dot](data:image/png;base64,")
	enc := base64Std(testPNG(6, 6))
	sb.WriteString(enc)
	sb.WriteString(")")
	h := newHarness(t, Options{Compact: true}, sb.String())
	h.v.WaitImages()
	h.frame()
	_, f := h.find(func(f *frag) bool { return f.kind == aImage })
	if f.imgW != 6 || f.imgH != 6 {
		t.Errorf("data image = %+v", f)
	}
}

func TestRemoteImagesBlockedUntilAsked(t *testing.T) {
	var fetched atomic.Int32
	fetch := func(u string) ([]byte, error) {
		fetched.Add(1)
		if u != "https://img.example/x.png" {
			return nil, errors.New("unexpected " + u)
		}
		return testPNG(10, 10), nil
	}
	h := newHarness(t, Options{Fetch: fetch}, "![r](https://img.example/x.png)\n\ntext")
	h.v.WaitImages()
	h.frame()
	if fetched.Load() != 0 {
		t.Fatalf("remote image fetched before the user asked (%d)", fetched.Load())
	}
	if h.v.RemoteBlocked() != 1 || h.v.bannerH == 0 {
		t.Errorf("blocked %d, banner %d", h.v.RemoteBlocked(), h.v.bannerH)
	}
	if got := h.blockTexts()[0]; got != "r (remote image blocked)" {
		t.Errorf("alt text = %q", got)
	}
	// Click the banner's button.
	btn := f32pt(12+h.v.shapes.shape(fontKey{}, 13.02, bannerText).w+12+20, float32(h.v.bannerH)/2)
	h.click(btn)
	h.v.WaitImages()
	h.frame()
	h.frame()
	if fetched.Load() != 1 {
		t.Fatalf("fetched %d times after the click", fetched.Load())
	}
	if h.v.bannerH != 0 || h.v.RemoteBlocked() != 0 {
		t.Errorf("banner %d, blocked %d after loading", h.v.bannerH, h.v.RemoteBlocked())
	}
	if _, f := h.find(func(f *frag) bool { return f.kind == aImage }); f.imgW != 10 {
		t.Errorf("remote image = %+v", f)
	}
	// Another file forgets the permission.
	h.v.SetPath("/other.md", nil)
	if h.v.allowRemote {
		t.Error("SetPath to another file must block remote images again")
	}
}

func TestRemoteFetchErrorShowsNotFound(t *testing.T) {
	h := newHarness(t, Options{Fetch: func(string) ([]byte, error) { return nil, errors.New("boom") }}, "![r](https://x.example/a.png)")
	h.v.LoadRemote()
	h.v.WaitImages()
	h.frame()
	h.frame()
	if got := h.blockTexts()[0]; got != "r (not found)" {
		t.Errorf("text = %q", got)
	}
}

func TestImagesWithoutRootsAreNotRead(t *testing.T) {
	dir := tempTree(t, map[string][]byte{"a.png": testPNG(4, 4)})
	h := newHarness(t, Options{Path: filepath.Join(dir, "r.md"), Compact: true}, "![a](a.png)")
	h.v.WaitImages()
	h.frame()
	if got := h.blockTexts()[0]; got != "a (not found)" {
		t.Errorf("text = %q (no open folders: nothing may be read)", got)
	}
}

func TestReloadForgetsImages(t *testing.T) {
	dir := tempTree(t, map[string][]byte{"a.png": testPNG(4, 4)})
	h := newHarness(t, Options{Path: filepath.Join(dir, "r.md"), Roots: []string{dir}, Compact: true}, "![a](a.png)")
	h.v.WaitImages()
	h.frame()
	if err := os.WriteFile(filepath.Join(dir, "a.png"), testPNG(8, 8), 0o644); err != nil {
		t.Fatal(err)
	}
	h.v.Reload()
	h.frame()
	h.v.WaitImages()
	h.frame()
	if _, f := h.find(func(f *frag) bool { return f.kind == aImage }); f.imgW != 8 {
		t.Errorf("image after reload = %+v", f)
	}
}

func TestInvalidateCalledWhenImageLoads(t *testing.T) {
	var n atomic.Int32
	dir := tempTree(t, map[string][]byte{"a.png": testPNG(4, 4)})
	h := newHarness(t, Options{Path: filepath.Join(dir, "r.md"), Roots: []string{dir}, Invalidate: func() { n.Add(1) }}, "![a](a.png)")
	h.v.WaitImages()
	if n.Load() != 1 {
		t.Errorf("Invalidate called %d times", n.Load())
	}
}

func TestEmptyAndSpaceOnlySource(t *testing.T) {
	for _, src := range []string{"", "   \n\n", "<div>html only</div>", "[ref]: x"} {
		h := newHarness(t, Options{}, src)
		if len(h.v.sc.texts) != 0 || h.v.Text() != "" {
			t.Errorf("%q: texts = %d", src, len(h.v.sc.texts))
		}
		h.v.SelectAll()
		h.key("C", key.ModShortcut)
		h.click(f32pt(10, 10)) // no blocks: must not panic
	}
}

func TestLargeDocumentLayout(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 2000; i++ {
		sb.WriteString("## Heading\n\nparagraph with `code`, **bold** and a [link](https://x.dev) that goes on for a while to wrap around.\n\n- item\n- item two\n\n")
	}
	h := newHarness(t, Options{}, sb.String())
	if len(h.v.sc.texts) < 6000 {
		t.Errorf("blocks = %d", len(h.v.sc.texts))
	}
	h.scroll(1e5, f32pt(100, 100), 0)
	h.drag(f32pt(50, 50), f32pt(300, 300))
	if h.v.SelectedText() == "" {
		t.Error("no selection in a large document")
	}
}

func TestCodeBlockScrollsSideways(t *testing.T) {
	long := strings.Repeat("0123456789", 40)
	h := newHarness(t, Options{}, "```\nshort\n"+long+"\n```\n\nafter")
	tb := h.v.sc.texts[0]
	if !tb.code || tb.contentW <= tb.w {
		t.Fatalf("code block %v wide in a %v box", tb.contentW, tb.w)
	}
	p := f32pt(tb.x+20, tb.y+30)
	h.pointer2(pointer.Scroll, p, f32pt(10, 0), 0)
	if h.v.hscroll[tb.codeIdx] <= 0 {
		t.Fatalf("a horizontal wheel notch did not scroll the code: %v", h.v.hscroll)
	}
	// The vertical wheel with Shift scrolls it too, and it stops at the end.
	h.pointer2(pointer.Scroll, p, f32pt(0, 1e6), key.ModShift)
	if got, want := h.v.hscroll[tb.codeIdx], tb.contentW-tb.w; got != want {
		t.Errorf("scrolled to %v, want the end %v", got, want)
	}
	// Hit testing follows the scroll: the point at the right edge is deep in the line.
	hit := h.v.sc.hit(tb.x+tb.w-1, tb.lines[1].y+5, h.v.hscroll)
	if hit.pos.off < len("short\n")+300 {
		t.Errorf("hit offset %d after scrolling to the end", hit.pos.off)
	}
	// Selecting by dragging in the scrolled block copies the text under the pointer.
	y := tb.lines[1].y + 5 - h.v.scrollY
	h.drag(f32pt(tb.x+tb.w-60, y), f32pt(tb.x+tb.w-1, y))
	if got := h.v.SelectedText(); len(got) < 5 || !strings.Contains(long, got) {
		t.Errorf("selected %q", got)
	}
	// The vertical wheel without Shift still scrolls the view, not the code.
	before := h.v.hscroll[tb.codeIdx]
	h.pointer2(pointer.Scroll, f32pt(300, 300), f32pt(0, 10), 0)
	if h.v.hscroll[tb.codeIdx] != before {
		t.Error("vertical wheel moved the code")
	}
}

func TestThemeChangeRelayouts(t *testing.T) {
	h := newHarness(t, Options{}, "[l](https://x.dev)")
	_, f := h.findText("l")
	dark := f.rs.col
	h.th = lightTheme()
	h.frame()
	_, f = h.findText("l")
	if f.rs.col == dark {
		t.Error("a new theme must relayout with its colours")
	}
}
