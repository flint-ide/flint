package terminal

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/nativeui/terminal/vt"
	"flint/nativeui/theme"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) take() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.b.String()
	s.b.Reset()
	return out
}

// waitInput waits until the program has received exactly want since the last
// call.
func (s *syncBuffer) waitInput(t *testing.T, want string) {
	t.Helper()
	var got strings.Builder
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got.WriteString(s.take())
		if got.String() == want {
			return
		}
		if len(got.String()) > len(want) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("input %q, want %q", got.String(), want)
}

func testTheme() *theme.Theme {
	return &theme.Theme{
		Dark: true,
		Vars: map[string]color.NRGBA{
			"--bg-editor": {R: 0x14, G: 0x15, B: 0x18, A: 0xff},
			"--fg":        {R: 0xd4, G: 0xd4, B: 0xd8, A: 0xff},
			"--accent":    {R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff},
			"--selection": {R: 0x3b, G: 0x3f, B: 0x4a, A: 0xff},
		},
		Terminal: map[string]color.NRGBA{"red": {R: 0xf8, G: 0x71, B: 0x71, A: 0xff}},
		MonoFont: []string{"Go Mono"},
		MonoSize: 13,
	}
}

type harness struct {
	t      *testing.T
	term   *Terminal
	scr    *vt.Screen
	in     *syncBuffer
	router input.Router
	th     *theme.Theme
	size   image.Point
	resize [][2]int
	opened []string
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, in: new(syncBuffer), th: testTheme(), size: image.Pt(800, 600)}
	h.scr = vt.New(80, 24, h.in, vt.Options{})
	t.Cleanup(func() { _ = h.scr.Close() })
	h.term = &Terminal{
		Screen:     h.scr,
		Shaper:     text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection())),
		OnResize:   func(c, r int) { h.resize = append(h.resize, [2]int{c, r}) },
		OnOpenLink: func(u string) { h.opened = append(h.opened, u) },
		mac:        false,
		macSet:     true,
	}
	h.frame()
	h.term.Focus()
	h.frame()
	h.frame()
	if !h.term.Focused() {
		t.Fatal("no focus")
	}
	return h
}

func (h *harness) frame() {
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(h.size),
		Source:      h.router.Source(),
	}
	h.term.Layout(gtx, h.th)
	h.router.Frame(gtx.Ops)
}

func (h *harness) write(s string) {
	if _, err := h.scr.Write([]byte(s)); err != nil {
		h.t.Fatal(err)
	}
	h.frame()
}

// cellPos is the centre of a viewport cell in widget coordinates.
func (h *harness) cellPos(col, row int) f32.Point {
	w, ch := h.term.CellSize()
	return f32.Pt(float32(h.term.origin.X)+(float32(col)+0.5)*w, float32(h.term.origin.Y)+(float32(row)+0.5)*float32(ch))
}

func (h *harness) queue(evs ...pointer.Event) {
	for _, e := range evs {
		e.Source = pointer.Mouse
		h.router.Queue(e)
	}
	h.frame()
}

func TestLayoutResizesToFit(t *testing.T) {
	h := newHarness(t)
	w, ch := h.term.CellSize()
	if w <= 0 || ch <= 0 {
		t.Fatalf("cell %vx%d", w, ch)
	}
	cols, rows := h.scr.Size()
	if cols != int(float32(800-8)/w) || rows != (600-8)/ch {
		t.Errorf("grid %dx%d for cells %vx%d", cols, rows, w, ch)
	}
	if len(h.resize) != 1 || h.resize[0] != [2]int{cols, rows} {
		t.Errorf("OnResize calls %v", h.resize)
	}
	h.size = image.Pt(400, 300)
	h.frame()
	if len(h.resize) != 2 {
		t.Errorf("no OnResize after a smaller window: %v", h.resize)
	}
}

func TestKeyboardInput(t *testing.T) {
	h := newHarness(t)
	h.router.Queue(key.Event{Name: key.NameUpArrow, State: key.Press})
	h.frame()
	h.in.waitInput(t, "\x1b[A")

	h.router.Queue(key.Event{Name: "C", Modifiers: key.ModCtrl, State: key.Press})
	h.frame()
	h.in.waitInput(t, "\x03")

	h.router.Queue(key.EditEvent{Text: "héllo"})
	h.frame()
	h.in.waitInput(t, "héllo")

	h.router.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModShift, State: key.Press})
	h.frame()
	h.in.waitInput(t, "\x1b\r")

	h.router.Queue(key.Event{Name: key.NameTab, State: key.Press})
	h.frame()
	h.in.waitInput(t, "\t")
	if !h.term.Focused() {
		t.Error("Tab moved the focus away")
	}
}

func TestSelectCopyPaste(t *testing.T) {
	h := newHarness(t)
	h.write("hello world")
	h.queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: h.cellPos(0, 0)},
		pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonPrimary, Position: h.cellPos(4, 0)},
		pointer.Event{Kind: pointer.Release, Position: h.cellPos(4, 0)},
	)
	if got := h.scr.SelectionText(); got != "hello" {
		t.Fatalf("selection %q", got)
	}
	h.router.Queue(key.Event{Name: "C", Modifiers: key.ModCtrl | key.ModShift, State: key.Press})
	h.frame()
	if mime, b, ok := h.router.WriteClipboard(); !ok || mime != clipboardType || string(b) != "hello" {
		t.Errorf("clipboard %q %q %v", mime, b, ok)
	}

	// Double click selects a word.
	at := h.cellPos(8, 0)
	h.queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: at, Time: time.Second},
		pointer.Event{Kind: pointer.Release, Position: at, Time: time.Second + 50*time.Millisecond},
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: at, Time: time.Second + 100*time.Millisecond},
		pointer.Event{Kind: pointer.Release, Position: at, Time: time.Second + 150*time.Millisecond},
	)
	if got := h.scr.SelectionText(); got != "world" {
		t.Errorf("double click selected %q", got)
	}

	h.router.Queue(key.Event{Name: "V", Modifiers: key.ModCtrl | key.ModShift, State: key.Press})
	h.frame()
	if !h.router.ClipboardRequested() {
		t.Fatal("paste did not ask for the clipboard")
	}
	h.router.Queue(transfer.DataEvent{Type: clipboardType, Open: func() io.ReadCloser {
		return io.NopCloser(strings.NewReader("pasted"))
	}})
	h.frame()
	h.in.waitInput(t, "pasted")
}

func TestWheelScrollsTheScrollback(t *testing.T) {
	h := newHarness(t)
	var b strings.Builder
	for i := 0; i < 200; i++ {
		b.WriteString("line\r\n")
	}
	h.write(b.String())
	_, ch := h.term.CellSize()
	h.queue(pointer.Event{Kind: pointer.Scroll, Scroll: f32.Pt(0, -5*float32(ch)), Position: h.cellPos(1, 1)})
	if off := h.scr.Offset(); off != 5 {
		t.Errorf("offset %d after scrolling 5 lines up", off)
	}
	h.queue(pointer.Event{Kind: pointer.Scroll, Scroll: f32.Pt(0, 2*float32(ch)), Position: h.cellPos(1, 1)})
	if off := h.scr.Offset(); off != 3 {
		t.Errorf("offset %d after scrolling 2 lines down", off)
	}
}

func TestMouseReporting(t *testing.T) {
	h := newHarness(t)
	h.write("\x1b[?1000h\x1b[?1006h")
	h.queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: h.cellPos(2, 1)},
		pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonPrimary, Position: h.cellPos(5, 1)},
		pointer.Event{Kind: pointer.Release, Position: h.cellPos(5, 1)},
	)
	// ?1000 reports press and release, no motion.
	h.in.waitInput(t, "\x1b[<0;3;2M\x1b[<0;6;2m")
	if h.scr.HasSelection() {
		t.Error("a reported click selected text")
	}

	h.write("\x1b[?1003h")
	h.queue(pointer.Event{Kind: pointer.Move, Position: h.cellPos(7, 3)})
	h.in.waitInput(t, "\x1b[<35;8;4M")

	// Shift bypasses reporting and selects.
	h.queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: h.cellPos(0, 0), Modifiers: key.ModShift},
		pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonPrimary, Position: h.cellPos(3, 0), Modifiers: key.ModShift},
	)
	if !h.scr.HasSelection() {
		t.Error("Shift+drag did not select")
	}
}

func TestLinkClick(t *testing.T) {
	h := newHarness(t)
	h.write("see https://example.com/x now")
	h.queue(pointer.Event{Kind: pointer.Move, Position: h.cellPos(8, 0), Modifiers: key.ModShortcut})
	if h.term.hover == nil || h.term.hover.URL != "https://example.com/x" {
		t.Errorf("hover %+v", h.term.hover)
	}
	h.queue(pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: h.cellPos(8, 0), Modifiers: key.ModShortcut})
	if len(h.opened) != 1 || h.opened[0] != "https://example.com/x" {
		t.Errorf("opened %q", h.opened)
	}
	h.queue(
		pointer.Event{Kind: pointer.Release, Position: h.cellPos(8, 0), Modifiers: key.ModShortcut},
		pointer.Event{Kind: pointer.Move, Position: h.cellPos(9, 0)},
	)
	if h.term.hover != nil {
		t.Error("hover kept without the modifier")
	}
}

// Draws styled text, box drawing, wide characters and every cursor shape,
// for coverage of the renderer and -race.
func TestRenderStyles(t *testing.T) {
	h := newHarness(t)
	h.write("\x1b[1;31mbold red\x1b[0m \x1b[3;4:3mcurly\x1b[0m \x1b[7mrev\x1b[0m \x1b[9mstrike\x1b[0m\r\n")
	h.write("┌──┐ ▀▄█░▒▓ 漢字 😀 \x1b[38;2;10;20;30;48;5;200mrgb\x1b[0m \x1b[2mfaint\x1b[0m\r\n")
	for _, shape := range []string{"\x1b[2 q", "\x1b[4 q", "\x1b[6 q"} {
		h.write(shape)
	}
	h.th.Terminal["selectionBackground"] = color.NRGBA{R: 1, G: 2, B: 3, A: 0x80}
	h.scr.SetSelection(vt.Selection{Active: true, Anchor: vt.Pos{Row: 0, Col: 2}, Head: vt.Pos{Row: 1, Col: 4}})
	h.frame()
	if h.term.rend.pal.selection.A != 0x80 {
		t.Error("theme change not picked up")
	}
}

func TestTypefaceOf(t *testing.T) {
	if got := typefaceOf([]string{"JetBrains Mono", `Odd "Name", Inc`, "monospace"}); got != `JetBrains Mono, "Odd \"Name\", Inc", monospace` {
		t.Errorf("got %s", got)
	}
	if typefaceOf(nil) != "monospace" {
		t.Error("empty list")
	}
}
