package markdown

import (
	"encoding/base64"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/nativeui/editor/syntax"
	"flint/nativeui/theme"
)

// One shaper per test binary is enough (shaping is deterministic).
var testShaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))

func testTheme() *theme.Theme {
	th := theme.Default(true)
	th.UIFont = []string{"Go"}
	th.MonoFont = []string{"Go Mono"}
	return th
}

// harness runs a View through Gio's real input.Router, playing the
// platform's side: it queues pointer and key events and runs frames.
type harness struct {
	t    testing.TB
	r    input.Router
	v    *View
	th   *theme.Theme
	size image.Point
	now  time.Time
	ops  op.Ops
}

func newHarness(t testing.TB, opt Options, src string) *harness {
	h := &harness{t: t, th: testTheme(), size: image.Pt(600, 400), now: time.Unix(1000, 0)}
	h.v = New(opt)
	h.v.SetSource(src)
	h.frame()
	h.frame()
	return h
}

func (h *harness) frame() layout.Dimensions {
	h.ops.Reset()
	h.now = h.now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops: &h.ops, Source: h.r.Source(), Constraints: layout.Exact(h.size), Now: h.now,
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
	d := h.v.Layout(gtx, h.th, testShaper)
	h.r.Frame(&h.ops)
	return d
}

func (h *harness) pointer(kind pointer.Kind, p f32.Point, buttons pointer.Buttons, mods key.Modifiers) {
	h.now = h.now.Add(20 * time.Millisecond)
	h.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: p, Buttons: buttons, Modifiers: mods, Time: time.Duration(h.now.UnixNano())})
	h.frame()
}

func (h *harness) move(p f32.Point) { h.pointer(pointer.Move, p, 0, 0) }

func (h *harness) click(p f32.Point) {
	h.pointer(pointer.Move, p, 0, 0)
	h.pointer(pointer.Press, p, pointer.ButtonPrimary, 0)
	h.pointer(pointer.Release, p, 0, 0)
}

// drag presses at a, moves to b in steps and releases.
func (h *harness) drag(a, b f32.Point) {
	h.pointer(pointer.Move, a, 0, 0)
	h.pointer(pointer.Press, a, pointer.ButtonPrimary, 0)
	for i := 1; i <= 4; i++ {
		f := float32(i) / 4
		// The router turns a Move with a button held into a Drag.
		h.pointer(pointer.Move, f32.Pt(a.X+(b.X-a.X)*f, a.Y+(b.Y-a.Y)*f), pointer.ButtonPrimary, 0)
	}
	h.pointer(pointer.Release, b, 0, 0)
}

func (h *harness) key(name key.Name, mods key.Modifiers) {
	h.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	h.frame()
}

func (h *harness) scroll(dy float32, p f32.Point, mods key.Modifiers) {
	h.pointer2(pointer.Scroll, p, f32.Pt(0, dy), mods)
}

func (h *harness) pointer2(kind pointer.Kind, p, scroll f32.Point, mods key.Modifiers) {
	h.now = h.now.Add(20 * time.Millisecond)
	h.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: p, Scroll: scroll, Modifiers: mods, Time: time.Duration(h.now.UnixNano())})
	h.frame()
}

// clipboard returns what the view copied.
func (h *harness) clipboard() string {
	_, b, ok := h.r.WriteClipboard()
	if !ok {
		return ""
	}
	return string(b)
}

// windowPoint maps a scene point to window coordinates.
func (h *harness) windowPoint(x, y float32) f32.Point {
	return f32.Pt(x, y-h.v.scrollY+float32(h.v.bannerH))
}

// find returns the window point at the middle of the first fragment matching
// pred, and the fragment.
func (h *harness) find(pred func(f *frag) bool) (f32.Point, *frag) {
	h.t.Helper()
	for _, tb := range h.v.sc.texts {
		for li := range tb.lines {
			l := &tb.lines[li]
			for fi := range l.frags {
				f := &l.frags[fi]
				if !f.hidden && pred(f) {
					return h.windowPoint(f.x+f.w/2, l.y+l.h/2), f
				}
			}
		}
	}
	h.t.Fatal("fragment not found")
	return f32.Point{}, nil
}

func (h *harness) findText(s string) (f32.Point, *frag) {
	h.t.Helper()
	return h.find(func(f *frag) bool { return f.text == s })
}

func (h *harness) findLink(href string) (f32.Point, *frag) {
	h.t.Helper()
	return h.find(func(f *frag) bool { return f.link == href })
}

// blockText returns the plain text of every text block.
func (h *harness) blockTexts() []string {
	var out []string
	for _, tb := range h.v.sc.texts {
		out = append(out, string(tb.text))
	}
	return out
}

// visibleLines returns, per line of a block, the text shown (hidden
// fragments left out).
func visibleLines(tb *textBlock) []string {
	var out []string
	for _, l := range tb.lines {
		var sb strings.Builder
		for _, f := range l.frags {
			if !f.hidden {
				sb.WriteString(f.text)
			}
		}
		out = append(out, sb.String())
	}
	return out
}

// lineRight is the right edge of the last visible fragment of a line.
func lineRight(l line) float32 {
	r := float32(0)
	for _, f := range l.frags {
		if !f.hidden {
			r = max(r, f.x+f.w)
		}
	}
	return r
}

func tempTree(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	// Resolve symlinks of the temp dir itself (macOS /var → /private/var).
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

var _ = io.EOF

type syntaxHL = syntax.Highlighter

func f32pt(x, y float32) f32.Point { return f32.Pt(x, y) }

// gtxWith is a context with free height: min..max.
func (h *harness) gtxWith(minY, maxY int) layout.Context {
	return layout.Context{
		Ops: &h.ops, Source: h.r.Source(), Now: h.now,
		Constraints: layout.Constraints{Min: image.Pt(h.size.X, minY), Max: image.Pt(h.size.X, maxY)},
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
}

func base64Std(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func lightTheme() *theme.Theme {
	th := theme.Default(false)
	th.UIFont = []string{"Go"}
	th.MonoFont = []string{"Go Mono"}
	return th
}
