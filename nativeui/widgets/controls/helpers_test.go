package controls

import (
	"gioui.org/f32"
	"image"
	"testing"
	"unicode/utf8"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/internal/wtest"
)

// harness runs frames of a widget in a headless window with the dark palette.
type harness struct {
	*wtest.Window
	k *Kit
}

func newHarness(size image.Point) *harness {
	w := wtest.New(size)
	th := theme.Default(true)
	th.UIFont = []string{"Go"}
	th.MonoFont = []string{"Go Mono"}
	return &harness{Window: w, k: NewKit(th, w.Shaper)}
}

// frame lays out f.
func (h *harness) frame(f func(gtx C, k *Kit)) {
	h.Frame(func(gtx layout.Context) { f(gtx, h.k) })
}

// frames runs f n times (events queued before need a frame to be delivered and another to show).
func (h *harness) frames(n int, f func(gtx C, k *Kit)) {
	for i := 0; i < n; i++ {
		h.frame(f)
	}
}

func (h *harness) click(x, y int) {
	h.Press(x, y, pointer.ButtonPrimary)
	h.Release(x, y, pointer.ButtonPrimary)
}

func (h *harness) key(name key.Name, mods ...key.Modifiers) {
	var m key.Modifiers
	for _, x := range mods {
		m |= x
	}
	h.Router.Queue(key.Event{Name: name, Modifiers: m, State: key.Press}, key.Event{Name: name, Modifiers: m, State: key.Release})
}

func (h *harness) keyDown(name key.Name) {
	h.Router.Queue(key.Event{Name: name, State: key.Press})
}

func (h *harness) keyUp(name key.Name) {
	h.Router.Queue(key.Event{Name: name, State: key.Release})
}

// typeText queues text as the platform delivers typing into ed: an edit
// replacing the selection, then the caret after it (a SelectionEvent).
func (h *harness) typeText(ed *widget.Editor, s string) {
	a, b := ed.Selection()
	end := min(a, b) + utf8.RuneCountInString(s)
	h.Router.Queue(key.EditEvent{Range: key.Range{Start: a, End: b}, Text: s}, key.SelectionEvent{Start: end, End: end})
}

func (h *harness) focused(tag any) bool { return h.Gtx.Focused(tag) }

func eq[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// layoutAt lays w out with its origin moved to off.
func layoutAt(gtx C, off image.Point, w func(gtx C)) {
	defer op.Offset(off).Push(gtx.Ops).Pop()
	w(gtx)
}

func floatPt(x, y float32) f32.Point { return f32.Pt(x, y) }
