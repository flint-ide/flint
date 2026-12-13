// Package terminal is Flint's native terminal widget for Gio: it draws a
// vt.Screen (the screen model in package terminal/vt), turns keys, mouse and
// clipboard events into input for the program, selects with the mouse and
// scrolls the scrollback.
//
// The widget does not start programs. Whatever runs the program (a PTY, a
// container stream, Flint's internal/terminal Manager) writes its output to
// the Screen, receives the Screen's input through the io.Writer given to
// vt.New, and learns the grid size from OnResize:
//
//	scr := vt.New(80, 24, proc, vt.Options{})
//	go vt.Pump(proc, scr, vt.Throttle(8*time.Millisecond, window.Invalidate))
//	term := &terminal.Terminal{Screen: scr, OnResize: func(c, r int) { proc.Resize(c, r) }}
//	...
//	term.Layout(gtx, th)
package terminal

import (
	"image"
	"io"
	"runtime"
	"strings"
	"time"

	"charm.land/cvt"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/nativeui/terminal/vt"
	"flint/nativeui/theme"
)

// DefaultLineHeight is the cell height as a multiple of the font height:
// the default of Flint's terminal.lineHeight setting.
const DefaultLineHeight = 1.2

// clipboardType is the MIME type Gio uses for text on the clipboard.
const clipboardType = "application/text"

// doubleClick is the longest gap between clicks of a double or triple click.
const doubleClick = 400 * time.Millisecond

// Terminal is the terminal widget. Its zero value is not usable: set Screen.
// Layout must be called from the window's goroutine.
type Terminal struct {
	// Screen is the screen model shown and written to.
	Screen *vt.Screen
	// OnResize, if set, is called with the new grid size after the widget
	// resized the Screen: tell the program (Process.Resize).
	OnResize func(cols, rows int)
	// OnOpenLink, if set, is called when a link is clicked with the link
	// modifier (⌘ on macOS, Ctrl elsewhere), as in Flint's web terminal.
	OnOpenLink func(url string)
	// Shaper shapes the text; nil uses a shaper with the system's fonts.
	Shaper *text.Shaper
	// LineHeight is the cell height as a multiple of the font height; 0 means
	// DefaultLineHeight.
	LineHeight float32
	// Padding is the space around the grid; 0 means 4 dp.
	Padding unit.Dp

	mac       bool
	macSet    bool
	rend      *renderer
	rendKey   rendererKey
	frame     *vt.Frame
	focused   bool
	requested bool // focus requested by Focus
	ptr       pointerState
	hover     *vt.Link
	scrollAcc float32
	origin    image.Point // top-left of the grid, in widget coordinates
}

type rendererKey struct {
	typeface   font.Typeface
	sizePx     float32
	lineHeight float32
	shaper     *text.Shaper
}

type pointerState struct {
	buttons    pointer.Buttons
	reporting  bool // the press went to the program
	selecting  bool
	lastReport vt.Pos
	lastClick  time.Duration
	lastPos    vt.Pos
	clicks     int
}

// Focus asks for the keyboard focus at the next Layout.
func (t *Terminal) Focus() { t.requested = true }

// Focused reports whether the widget has the keyboard focus.
func (t *Terminal) Focused() bool { return t.focused }

// CellSize returns the size of a cell in pixels (the width is fractional),
// known after the first Layout.
func (t *Terminal) CellSize() (w float32, h int) {
	if t.rend == nil {
		return 0, 0
	}
	return t.rend.cellW, t.rend.cellH
}

func (t *Terminal) isMac() bool {
	if !t.macSet {
		t.mac, t.macSet = runtime.GOOS == "darwin" || runtime.GOOS == "ios", true
	}
	return t.mac
}

// typefaceOf joins a font family list into Gio's Typeface syntax (a CSS
// font-family list). Names with a comma, quote or backslash are quoted and
// escaped; others, generic families like "monospace" included, stay bare as
// in Gio's own example ("Times New Roman, Georgia, serif").
func typefaceOf(families []string) font.Typeface {
	var b strings.Builder
	for i, f := range families {
		if i > 0 {
			b.WriteString(", ")
		}
		if !strings.ContainsAny(f, `,"'\\`) {
			b.WriteString(f)
			continue
		}
		b.WriteByte('"')
		b.WriteString(strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(f))
		b.WriteByte('"')
	}
	if b.Len() == 0 {
		return "monospace"
	}
	return font.Typeface(b.String())
}

func (t *Terminal) ensureRenderer(gtx layout.Context, th *theme.Theme) {
	if t.Shaper == nil {
		t.Shaper = text.NewShaper()
	}
	lh := t.LineHeight
	if lh <= 0 {
		lh = DefaultLineHeight
	}
	k := rendererKey{
		typeface:   typefaceOf(th.MonoFont),
		sizePx:     th.MonoSize * gtx.Metric.PxPerDp,
		lineHeight: lh,
		shaper:     t.Shaper,
	}
	if k.sizePx <= 0 {
		k.sizePx = 13 * gtx.Metric.PxPerDp // Flint's default terminal font size
	}
	pal := newPalette(th)
	if t.rend == nil || k != t.rendKey {
		t.rend = newRenderer(t.Shaper, k.typeface, k.sizePx, lh, pal)
		t.rendKey = k
		t.Screen.SetDefaultColors(pal.fg, pal.bg, pal.cursor)
	} else if pal != t.rend.pal {
		t.rend.pal = pal
		clear(t.rend.cache)
		t.Screen.SetDefaultColors(pal.fg, pal.bg, pal.cursor)
	}
}

// Layout draws the terminal filling gtx.Constraints.Max, resizing the Screen
// to fit, and handles the input that arrived since the last frame.
func (t *Terminal) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	size := gtx.Constraints.Max
	t.ensureRenderer(gtx, th)
	r := t.rend
	pad := t.Padding
	if pad == 0 {
		pad = 4
	}
	p := gtx.Dp(pad)
	t.origin = image.Pt(p, p)
	cols := int(float32(size.X-2*p) / r.cellW)
	rows := (size.Y - 2*p) / r.cellH
	if t.Screen.Resize(cols, rows) && t.OnResize != nil {
		t.OnResize(t.Screen.Size())
	}

	t.update(gtx)

	if t.frame == nil || t.frame.Generation != t.Screen.Generation() {
		t.frame = t.Screen.Snapshot(t.frame)
	}
	f := t.frame

	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	paint.Fill(gtx.Ops, r.pal.bg)
	off := op.Offset(t.origin).Push(gtx.Ops)
	r.drawFrame(gtx.Ops, f, t.focused, t.hoverRange(f))
	off.Pop()
	t.drawScrollbar(gtx, f, size)

	event.Op(gtx.Ops, t)
	if t.hover != nil {
		pointer.CursorPointer.Add(gtx.Ops)
	} else {
		pointer.CursorText.Add(gtx.Ops)
	}
	key.InputHintOp{Tag: t, Hint: key.HintAny}.Add(gtx.Ops)
	area.Pop()
	return layout.Dimensions{Size: size}
}

func (t *Terminal) hoverRange(f *vt.Frame) *hoverRange {
	if t.hover == nil {
		return nil
	}
	y := t.hover.Row - f.Top
	if y < 0 || y >= f.Rows {
		return nil
	}
	return &hoverRange{row: y, start: t.hover.Start, end: t.hover.End}
}

// drawScrollbar draws a thumb for the viewport's place in the scrollback.
//
// TODO(scrollbar): it can't be dragged yet.
func (t *Terminal) drawScrollbar(gtx layout.Context, f *vt.Frame, size image.Point) {
	if f.ScrollbackLen == 0 || f.AltScreen {
		return
	}
	total := f.ScrollbackLen + f.Rows
	h := size.Y
	th := max(gtx.Dp(20), h*f.Rows/total)
	top := (h - th) * (f.ScrollbackLen - f.Offset) / f.ScrollbackLen
	w := gtx.Dp(4)
	c := t.rend.pal.fg
	c.A = 0x60
	t.rend.rect(gtx.Ops, size.X-w-gtx.Dp(2), top, size.X-gtx.Dp(2), top+th, c)
}

func (t *Terminal) filters() []event.Filter {
	mods := key.ModCtrl | key.ModShift | key.ModAlt
	fs := []event.Filter{
		key.FocusFilter{Target: t},
		// Every key not taken by another filter, without ⌘ or Super, so the
		// app's shortcuts still work.
		key.Filter{Focus: t, Optional: mods},
		// Tab moves the focus unless a filter names it.
		key.Filter{Focus: t, Name: key.NameTab, Optional: mods},
		pointer.Filter{
			Target:  t,
			Kinds:   pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll | pointer.Leave,
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
		},
		transfer.TargetFilter{Target: t, Type: clipboardType},
	}
	if t.isMac() {
		for _, n := range []key.Name{"C", "V", "K", key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow} {
			fs = append(fs, key.Filter{Focus: t, Name: n, Required: key.ModCommand})
		}
	}
	return fs
}

func (t *Terminal) update(gtx layout.Context) {
	if t.requested {
		gtx.Execute(key.FocusCmd{Tag: t})
		t.requested = false
	}
	filters := t.filters()
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			t.focused = ev.Focus
			t.Screen.Focus(ev.Focus)
		case key.EditEvent:
			if ev.Text != "" {
				t.Screen.SendText(ev.Text)
			}
		case key.Event:
			if ev.State == key.Press {
				t.key(gtx, ev)
			}
		case transfer.DataEvent:
			if ev.Type != clipboardType {
				continue
			}
			rc := ev.Open()
			b, err := io.ReadAll(rc)
			_ = rc.Close()
			if err == nil && len(b) > 0 {
				t.Screen.Paste(string(b))
			}
		case pointer.Event:
			t.pointer(gtx, ev)
		}
	}
}

func (t *Terminal) key(gtx layout.Context, ev key.Event) {
	a := translateKey(ev, t.isMac(), t.Screen.HasSelection())
	switch a.kind {
	case keySendKey:
		t.Screen.SendKey(a.key)
	case keySendText:
		t.Screen.SendText(a.text)
	case keyCopy:
		if s := t.Screen.SelectionText(); s != "" {
			gtx.Execute(clipboard.WriteCmd{Type: clipboardType, Data: io.NopCloser(strings.NewReader(s))})
		}
	case keyPaste:
		gtx.Execute(clipboard.ReadCmd{Tag: t})
	case keyScrollTop:
		t.Screen.ScrollTo(t.Screen.ScrollbackLen())
	case keyScrollBottom:
		t.Screen.ScrollTo(0)
	case keyClear:
		t.Screen.ClearScrollback()
	}
}

// cellAt returns the viewport cell under a point, clamped to the grid.
func (t *Terminal) cellAt(p f32.Point) (col, row int) {
	cols, rows := t.Screen.Size()
	col = int((p.X - float32(t.origin.X)) / t.rend.cellW)
	row = int((p.Y - float32(t.origin.Y)) / float32(t.rend.cellH))
	return max(0, min(cols-1, col)), max(0, min(rows-1, row))
}

func mouseButton(b pointer.Buttons) cvt.MouseButton {
	switch {
	case b.Contain(pointer.ButtonPrimary):
		return cvt.MouseLeft
	case b.Contain(pointer.ButtonTertiary):
		return cvt.MouseMiddle
	case b.Contain(pointer.ButtonSecondary):
		return cvt.MouseRight
	}
	return cvt.MouseNone
}

func mouseMods(m key.Modifiers) cvt.KeyMod {
	var k cvt.KeyMod
	if m.Contain(key.ModShift) {
		k |= cvt.ModShift
	}
	if m.Contain(key.ModAlt) {
		k |= cvt.ModAlt
	}
	if m.Contain(key.ModCtrl) {
		k |= cvt.ModCtrl
	}
	return k
}

// pointer handles mouse events: reports to the program when it asked for
// them (Shift bypasses that, as in xterm), selection, wheel scrolling and
// links.
//
// TODO(selection): no auto-scroll while dragging past the edge, no
// Shift+click to extend, no block selection.
func (t *Terminal) pointer(gtx layout.Context, ev pointer.Event) {
	if t.frame == nil {
		return
	}
	col, row := t.cellAt(ev.Position)
	abs := vt.Pos{Row: t.frame.Top + row, Col: col}
	modes := t.Screen.Modes()
	shift := ev.Modifiers.Contain(key.ModShift)
	report := modes.MouseTracking() && !shift
	// at is a mouse event at the pointer's cell; cvt's mouse event types
	// share one struct type, so it converts to each.
	at := func(b cvt.MouseButton) cvt.MouseClick {
		return cvt.MouseClick{X: col, Y: row, Button: b, Mod: mouseMods(ev.Modifiers)}
	}
	ps := &t.ptr
	switch ev.Kind {
	case pointer.Scroll:
		t.scroll(ev, col, row, modes, report)
	case pointer.Press:
		gtx.Execute(key.FocusCmd{Tag: t})
		ps.buttons = ev.Buttons
		if report {
			ps.reporting = true
			ps.lastReport = vt.Pos{Row: row, Col: col}
			t.Screen.SendMouse(at(mouseButton(ev.Buttons)))
			return
		}
		ps.reporting = false
		if ev.Modifiers.Contain(key.ModShortcut) {
			if l, ok := t.Screen.LinkAt(abs); ok {
				if t.OnOpenLink != nil {
					t.OnOpenLink(l.URL)
				}
				return
			}
		}
		if !ev.Buttons.Contain(pointer.ButtonPrimary) {
			return
		}
		if ps.clicks > 0 && ev.Time-ps.lastClick < doubleClick && abs == ps.lastPos {
			ps.clicks++
		} else {
			ps.clicks = 1
		}
		ps.lastClick, ps.lastPos = ev.Time, abs
		switch ps.clicks {
		case 1:
			t.Screen.SetSelection(vt.Selection{Anchor: abs, Head: abs})
			ps.selecting = true
		case 2:
			from, to := t.Screen.WordAt(abs)
			t.Screen.SetSelection(vt.Selection{Active: true, Anchor: from, Head: to})
			ps.selecting = false
		default:
			from, to := t.Screen.LineBounds(abs.Row)
			t.Screen.SetSelection(vt.Selection{Active: true, Anchor: from, Head: to})
			ps.selecting = false
		}
	case pointer.Release:
		if ps.reporting && !modes.MouseX10 {
			t.Screen.SendMouse(cvt.MouseRelease(at(mouseButton(ps.buttons))))
		}
		ps.selecting, ps.reporting = false, false
	case pointer.Drag:
		if ps.reporting {
			// Motion with a button: ?1002 and ?1003, once per cell.
			if (modes.MouseButtonEvent || modes.MouseAnyEvent) && ps.lastReport != (vt.Pos{Row: row, Col: col}) {
				ps.lastReport = vt.Pos{Row: row, Col: col}
				t.Screen.SendMouse(cvt.MouseMotion(at(mouseButton(ps.buttons))))
			}
			return
		}
		if ps.selecting {
			sel := t.Screen.Selection()
			sel.Active, sel.Head = true, abs
			t.Screen.SetSelection(sel)
		}
	case pointer.Move:
		if report {
			// Motion without a button: ?1003 only, once per cell.
			if modes.MouseAnyEvent && ps.lastReport != (vt.Pos{Row: row, Col: col}) {
				ps.lastReport = vt.Pos{Row: row, Col: col}
				t.Screen.SendMouse(cvt.MouseMotion(at(cvt.MouseNone)))
			}
			t.setHover(nil)
			return
		}
		if ev.Modifiers.Contain(key.ModShortcut) {
			if l, ok := t.Screen.LinkAt(abs); ok {
				t.setHover(&l)
				return
			}
		}
		t.setHover(nil)
	case pointer.Leave:
		t.setHover(nil)
	}
}

func (t *Terminal) setHover(l *vt.Link) {
	if (l == nil) != (t.hover == nil) || (l != nil && *l != *t.hover) {
		t.hover = l
		t.frame = nil // redraw with the new underline
	}
}

// scroll handles the wheel: reports to the program, arrow keys on the
// alternate screen when the program doesn't take the mouse (as xterm.js
// does), else the scrollback. Gio's scroll distance is in pixels; it is
// turned into lines of the cell height, keeping the remainder so touchpads
// scroll smoothly.
//
// TODO(wheel): the spike saw one X11 wheel click scroll about two lines;
// xterm.js scrolls by its own per-platform amount. Not tuned.
func (t *Terminal) scroll(ev pointer.Event, col, row int, modes vt.Modes, report bool) {
	t.scrollAcc += ev.Scroll.Y / float32(t.rend.cellH)
	n := int(t.scrollAcc)
	t.scrollAcc -= float32(n)
	if n == 0 {
		return
	}
	count := max(n, -n)
	switch {
	case report:
		b := cvt.MouseWheelDown
		if n < 0 {
			b = cvt.MouseWheelUp
		}
		for range count {
			t.Screen.SendMouse(cvt.MouseWheel{X: col, Y: row, Button: b, Mod: mouseMods(ev.Modifiers)})
		}
	case modes.AltScreen:
		code := cvt.KeyDown
		if n < 0 {
			code = cvt.KeyUp
		}
		for range count {
			t.Screen.SendKey(cvt.KeyPressEvent{Code: code})
		}
	default:
		t.Screen.Scroll(-n)
	}
}
