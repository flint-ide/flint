package markdown

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestFormatSize(t *testing.T) {
	for _, c := range []struct {
		n    int64
		want string
	}{{0, "0 B"}, {1023, "1023 B"}, {1024, "1.0 KB"}, {1536, "1.5 KB"}, {1024*1024 - 1, "1024.0 KB"}, {1024 * 1024, "1.0 MB"}, {5 << 20, "5.0 MB"}} {
		if got := FormatSize(c.n); got != c.want {
			t.Errorf("FormatSize(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestZoomSteps(t *testing.T) {
	// ImageView.tsx step(): the next stop above or below, the current one at the ends.
	for _, c := range []struct {
		cur  float32
		dir  int
		want float32
	}{
		{1, 1, 1.5}, {1, -1, 0.75}, {0.4175, 1, 0.5}, {0.4175, -1, 0.25}, {0.1, -1, 0.1}, {8, 1, 8}, {0.05, 1, 0.1}, {9, -1, 8},
	} {
		if got := nextZoom(c.cur, c.dir); got != c.want {
			t.Errorf("nextZoom(%v, %d) = %v, want %v", c.cur, c.dir, got, c.want)
		}
	}
	// Fit never enlarges and leaves 16 on each side.
	if got := fitScale(800, 600, 100, 50, 16); got != 1 {
		t.Errorf("small image fit = %v", got)
	}
	if got := fitScale(632, 600, 1600, 900, 16); got != 0.375 {
		t.Errorf("wide image fit = %v, want (632-32)/1600", got)
	}
	if got := fitScale(800, 232, 100, 500, 16); got != 0.4 {
		t.Errorf("tall image fit = %v, want (232-32)/500", got)
	}
}

type ivHarness struct {
	t    testing.TB
	r    input.Router
	iv   *ImageView
	size image.Point
	now  time.Time
	ops  op.Ops
	h    *harness // for the theme
}

func newIVHarness(t testing.TB, path string) *ivHarness {
	h := &ivHarness{t: t, size: image.Pt(600, 400), now: time.Unix(2000, 0), h: &harness{th: testTheme()}}
	h.iv = NewImageView(path, nil)
	h.iv.Wait()
	h.frame()
	h.frame()
	return h
}

func (h *ivHarness) frame() {
	h.ops.Reset()
	h.now = h.now.Add(16 * time.Millisecond)
	gtx := layout.Context{Ops: &h.ops, Source: h.r.Source(), Constraints: layout.Exact(h.size), Now: h.now, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	h.iv.Layout(gtx, h.h.th, testShaper)
	h.r.Frame(&h.ops)
}

func (h *ivHarness) ptr(kind pointer.Kind, p f32.Point, buttons pointer.Buttons, scroll f32.Point, mods key.Modifiers) {
	h.now = h.now.Add(20 * time.Millisecond)
	h.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: p, Buttons: buttons, Scroll: scroll, Modifiers: mods, Time: time.Duration(h.now.UnixNano())})
	h.frame()
}

func (h *ivHarness) click(x, y float32) {
	p := f32.Pt(x, y)
	h.ptr(pointer.Move, p, 0, f32.Point{}, 0)
	h.ptr(pointer.Press, p, pointer.ButtonPrimary, f32.Point{}, 0)
	h.ptr(pointer.Release, p, 0, f32.Point{}, 0)
}

func (h *ivHarness) key(name key.Name, mods key.Modifiers) {
	h.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	h.frame()
}

func writeImage(t *testing.T, name string, w, h int) string {
	t.Helper()
	dir := tempTree(t, map[string][]byte{name: testPNG(w, h)})
	return filepath.Join(dir, name)
}

func TestImageViewLoadsAndFits(t *testing.T) {
	small := newIVHarness(t, writeImage(t, "s.png", 100, 50))
	if small.iv.Size() != image.Pt(100, 50) || small.iv.Err() != "" {
		t.Fatalf("size %v err %q", small.iv.Size(), small.iv.Err())
	}
	if small.iv.scale() != 1 || small.iv.Zoom() != 0 {
		t.Errorf("small image: scale %v zoom %v (fit never enlarges)", small.iv.scale(), small.iv.Zoom())
	}
	big := newIVHarness(t, writeImage(t, "b.png", 1500, 500))
	if got, want := big.iv.scale(), float32(600-32)/1500; got != want {
		t.Errorf("fit scale = %v, want %v", got, want)
	}
}

func TestImageViewZoomButtonsAndKeys(t *testing.T) {
	h := newIVHarness(t, writeImage(t, "b.png", 1500, 500))
	h.iv.Active = true
	h.frame() // the filters of the frame before are what routes the keys
	h.key("=", key.ModShortcut)
	if h.iv.Zoom() != 0.5 {
		t.Errorf("ctrl+= from fit: zoom %v, want 0.5", h.iv.Zoom())
	}
	h.key("+", key.ModShortcut|key.ModShift)
	if h.iv.Zoom() != 0.75 {
		t.Errorf("ctrl+shift++: zoom %v, want 0.75", h.iv.Zoom())
	}
	h.key("-", key.ModShortcut)
	if h.iv.Zoom() != 0.5 {
		t.Errorf("ctrl+-: zoom %v", h.iv.Zoom())
	}
	h.key("0", key.ModShortcut)
	if h.iv.Zoom() != 0 {
		t.Errorf("ctrl+0: zoom %v, want fit", h.iv.Zoom())
	}
	h.key("=", 0)
	if h.iv.Zoom() != 0 {
		t.Error("= without the shortcut modifier must do nothing")
	}
	h.iv.Active = false
	h.frame()
	h.frame()
	h.key("=", key.ModShortcut)
	if h.iv.Zoom() != 0 {
		t.Error("an inactive view without focus must not react to the keys")
	}
	// Toolbar: + (x 90…116), − (8…34), 1:1 (118…152), Fit (36…88).
	h.click(100, 15)
	if h.iv.Zoom() != 0.5 {
		t.Errorf("+ button: zoom %v", h.iv.Zoom())
	}
	h.click(20, 15)
	if h.iv.Zoom() != 0.25 {
		t.Errorf("- button: zoom %v", h.iv.Zoom())
	}
	h.click(130, 15)
	if h.iv.Zoom() != 1 {
		t.Errorf("1:1 button: zoom %v", h.iv.Zoom())
	}
	h.click(60, 15)
	if h.iv.Zoom() != 0 {
		t.Errorf("Fit button: zoom %v", h.iv.Zoom())
	}
}

func TestImageViewWheelZoomAndPan(t *testing.T) {
	h := newIVHarness(t, writeImage(t, "b.png", 1200, 800))
	p := f32.Pt(300, 200)
	h.ptr(pointer.Scroll, p, 0, f32.Pt(0, -10), key.ModShortcut) // ctrl+wheel up: zoom in
	if z := h.iv.Zoom(); z != 0.5 {
		t.Errorf("ctrl+wheel up: zoom %v, want 0.5 (next above fit 0.47)", z)
	}
	h.ptr(pointer.Scroll, p, 0, f32.Pt(0, 10), key.ModShortcut)
	if z := h.iv.Zoom(); z != 0.25 {
		t.Errorf("ctrl+wheel down: zoom %v, want 0.25", z)
	}
	h.iv.SetZoom(2) // 2400×1600 in a 600×368 stage: it pans
	h.frame()
	h.ptr(pointer.Scroll, p, 0, f32.Pt(0, 10), 0)
	if h.iv.offY <= 0 {
		t.Errorf("wheel did not pan: offY %v", h.iv.offY)
	}
	h.ptr(pointer.Scroll, p, 0, f32.Pt(0, 1e6), 0)
	if want := float32(1600 + 32 - (400 - 30)); h.iv.offY != want {
		t.Errorf("pan past the end: offY %v, want %v", h.iv.offY, want)
	}
	h.ptr(pointer.Scroll, p, 0, f32.Pt(10, 0), key.ModShift)
	h.ptr(pointer.Scroll, p, 0, f32.Pt(0, 10), key.ModShift) // shift+wheel pans sideways
	if h.iv.offX <= 0 {
		t.Errorf("shift+wheel did not pan sideways: offX %v", h.iv.offX)
	}
	// Dragging moves the image with the pointer.
	h.iv.SetZoom(2)
	h.frame()
	a := f32.Pt(300, 200)
	h.ptr(pointer.Move, a, 0, f32.Point{}, 0)
	h.ptr(pointer.Press, a, pointer.ButtonPrimary, f32.Point{}, 0)
	h.ptr(pointer.Move, f32.Pt(250, 150), pointer.ButtonPrimary, f32.Point{}, 0)
	h.ptr(pointer.Release, f32.Pt(250, 150), 0, f32.Point{}, 0)
	if h.iv.offX < 40 || h.iv.offY < 40 {
		t.Errorf("drag by (-50,-50): off = %v,%v", h.iv.offX, h.iv.offY)
	}
}

func TestImageViewErrorsAndPlaceholders(t *testing.T) {
	dir := tempTree(t, map[string][]byte{"bad.png": []byte("nope"), "a.txt": []byte("x")})
	for _, c := range []struct {
		path string
		want string
	}{
		{filepath.Join(dir, "missing.png"), "no such file"},
		{filepath.Join(dir, "a.txt"), "not an image: a.txt"},
		{"relative.png", "is not absolute"},
		{filepath.Join(dir, "bad.png"), "unknown format"},
	} {
		h := newIVHarness(t, c.path)
		if h.iv.state != ivError || !contains(h.iv.Err(), c.want) {
			t.Errorf("%s: state %v err %q, want %q", c.path, h.iv.state, h.iv.Err(), c.want)
		}
		if h.iv.Size() != (image.Point{}) {
			t.Errorf("%s: size %v", c.path, h.iv.Size())
		}
	}
	// Too large to preview: a sparse file past the cap.
	big := filepath.Join(dir, "huge.png")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(MaxImageBytes + 10)
	f.Close()
	h := newIVHarness(t, big)
	if h.iv.state != ivTooLarge || h.iv.size != MaxImageBytes+10 {
		t.Errorf("too large: state %v size %d", h.iv.state, h.iv.size)
	}
}

func TestImageViewSVG(t *testing.T) {
	dir := tempTree(t, map[string][]byte{"v.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"/>`)})
	path := filepath.Join(dir, "v.svg")
	toggled := 0
	h := &ivHarness{t: t, size: image.Pt(600, 400), now: time.Unix(2000, 0), h: &harness{th: testTheme()}}
	h.iv = NewImageView(path, nil)
	h.iv.OnToggleSource = func() { toggled++ }
	h.iv.Wait()
	h.frame()
	h.frame()
	if h.iv.state != ivError || !contains(h.iv.Err(), "SVG preview isn't available") {
		t.Fatalf("svg: state %v err %q", h.iv.state, h.iv.Err())
	}
	// The Source button is the only one: x 8…68.
	h.click(30, 15)
	if toggled != 1 {
		t.Errorf("Source button called %d times", toggled)
	}
	// Not an SVG: no Source button.
	p2 := writeImage(t, "p.png", 10, 10)
	h2 := newIVHarness(t, p2)
	h2.iv.OnToggleSource = func() { toggled += 10 }
	h2.frame()
	h2.click(180, 15)
	if toggled != 1 {
		t.Errorf("a PNG called OnToggleSource")
	}
}

func TestImageViewReload(t *testing.T) {
	p := writeImage(t, "r.png", 10, 10)
	h := newIVHarness(t, p)
	h.iv.SetZoom(2)
	if err := os.WriteFile(p, testPNG(30, 20), 0o644); err != nil {
		t.Fatal(err)
	}
	h.iv.Reload()
	h.iv.Wait()
	h.frame()
	if h.iv.Size() != image.Pt(30, 20) {
		t.Errorf("size after reload %v", h.iv.Size())
	}
	if h.iv.Zoom() != 2 {
		t.Errorf("reload reset the zoom to %v", h.iv.Zoom())
	}
	// A broken file after a good one shows the error (the old picture goes).
	os.WriteFile(p, []byte("garbage"), 0o644)
	h.iv.Reload()
	h.iv.Wait()
	h.frame()
	if h.iv.state != ivError {
		t.Errorf("state after a broken file: %v", h.iv.state)
	}
	// SetPath shows another file and resets the zoom.
	h.iv.SetPath(writeImage(t, "o.png", 5, 5))
	h.iv.Wait()
	h.frame()
	if h.iv.Size() != image.Pt(5, 5) || h.iv.Zoom() != 0 {
		t.Errorf("after SetPath: size %v zoom %v", h.iv.Size(), h.iv.Zoom())
	}
}

func TestImageViewCheckerboardPhase(t *testing.T) {
	h := newIVHarness(t, writeImage(t, "c.png", 100, 100))
	h.iv.SetZoom(8)
	h.frame()
	for i := 0; i < 5; i++ { // pan across phases: must not panic or reallocate unboundedly
		h.ptr(pointer.Scroll, f32.Pt(300, 200), 0, f32.Pt(0, 10), 0)
	}
	if h.iv.checker == nil || h.iv.checker.Bounds().Dx() < 16 {
		t.Errorf("checker = %v", h.iv.checker)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
