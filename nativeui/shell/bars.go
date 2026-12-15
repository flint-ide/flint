package shell

import (
	"image"
	"image/color"
	"math"
	"slices"
	"time"

	"gioui.org/font"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/hand"
	"flint/nativeui/widgets/fileicons"
)

// The status bar (StatusBar.tsx) and the title bar (TitleBar.tsx) hold
// items areas add: text (with an icon), a tooltip, a click. The status bar
// starts with the active tab's location on the left; the title bar is the
// row of widgets at the top of the window (folder, branch, run, quick
// actions), the window's own title is the backend's (SetTitle).

// Side is where an item sits on its bar.
type Side uint8

const (
	// Left items follow the bar's start, by Order.
	Left Side = iota
	// Right items sit at the bar's end, by Order.
	Right
)

// BarItem is an item of the status bar or the title bar.
type BarItem struct {
	// ID identifies it (unique per bar by convention, "<area>.<item>").
	ID    string
	Side  Side
	Order int
	// Text is called each frame; "" hides the item. Keep it cheap. nil
	// makes an icon-only button (28 x 28 dp on the title bar, TitleBar.tsx's
	// .tb-icon), shown unless Hidden says otherwise.
	Text func() string
	// Icon is an optional icon name drawn before the text.
	Icon string
	// Draw, if set, draws the icon instead of Icon: a square of px pixels
	// in the item's colour.
	Draw func(gtx C, px int, col color.NRGBA) D
	// IconSize is the icon's side in dp (default 14).
	IconSize float32
	// Color is the text's theme variable; "" for the bar's default.
	Color func() string
	// Tooltip, if set, is shown on hover.
	Tooltip func() string
	// OnClick, if set, makes the item a button.
	OnClick func()

	// The title bar's widget looks (TitleBar.tsx, style.css .tb-*):
	// Bold sets the label in semibold (the folder); Extra is a smaller,
	// muted suffix (the branch's ↑1 ↓2); Caret adds a chevron after it;
	// Field draws the Go to file button, a bordered 220 dp field with Kbd
	// (a key hint) at its end.
	Bold  bool
	Extra func() string
	Caret bool
	Field bool
	Kbd   func() string
	// Hidden hides an item (needed by icon-only ones); Disabled draws it
	// at 35 % and ignores clicks.
	Hidden   func() bool
	Disabled func() bool
	// Busy pulses the icon (style.css .file-icon.pulse: opacity down to
	// 0.3 and back each second), as the chat button while an agent starts.
	Busy func() bool
	// Gap is extra room after the item, in dp.
	Gap float32
}

type barEntry struct {
	BarItem
	seq   int
	click widget.Clickable
	width int // the title bar item's last width
}

type bar struct {
	items []*barEntry
	seq   int
}

func (b *bar) add(s *Shell, it BarItem) func() {
	b.seq++
	e := &barEntry{BarItem: it, seq: b.seq}
	b.items = append(b.items, e)
	slices.SortStableFunc(b.items, func(x, y *barEntry) int {
		if x.Order != y.Order {
			return x.Order - y.Order
		}
		return x.seq - y.seq
	})
	s.Invalidate()
	return func() {
		b.items = slices.DeleteFunc(b.items, func(x *barEntry) bool { return x == e })
		s.Invalidate()
	}
}

// AddStatusItem adds an item to the status bar; remove takes it away.
func (s *Shell) AddStatusItem(it BarItem) (remove func()) { return s.status.add(s, it) }

// BarAnchor is where the title bar item last clicked is, in window
// coordinates: a dropdown it opens goes under it (MenuOptions.Anchor).
func (s *Shell) BarAnchor() image.Rectangle { return s.barAnchor }

// AddTitleItem adds an item to the title bar; remove takes it away.
func (s *Shell) AddTitleItem(it BarItem) (remove func()) { return s.title.add(s, it) }

// layoutItems lays out a bar's items of one side.
func (s *Shell) layoutItems(gtx C, b *bar, side Side, defaultColor string, height int, title bool) []layout.FlexChild {
	var out []layout.FlexChild
	for _, e := range b.items {
		if e.Side != side || (e.Hidden != nil && e.Hidden()) {
			continue
		}
		text := ""
		if e.Text != nil {
			if text = e.Text(); text == "" {
				continue
			}
		}
		out = append(out, layout.Rigid(func(gtx C) D {
			if !title {
				return s.layoutBarItem(gtx, e, text, defaultColor, height)
			}
			gap := float32(4)
			if side == Right {
				gap = 2
			}
			return layout.Inset{Right: dp(gap + e.Gap)}.Layout(gtx, func(gtx C) D {
				return s.layoutTitleItem(gtx, e, text, defaultColor, height)
			})
		}))
	}
	return out
}

func (s *Shell) layoutBarItem(gtx C, e *barEntry, text, defaultColor string, height int) D {
	if e.OnClick != nil && e.click.Clicked(gtx) {
		e.OnClick()
	}
	if e.Tooltip != nil && e.click.Hovered() {
		s.Tooltip(e.Tooltip())
	}
	col := defaultColor
	if e.Color != nil {
		if c := e.Color(); c != "" {
			col = c
		}
	}
	content := func(gtx C) D {
		m := Record(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return layout.Inset{Left: dp(8), Right: dp(8)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if e.Icon == "" && e.Draw == nil {
							return D{}
						}
						return layout.Inset{Right: dp(4)}.Layout(gtx, func(gtx C) D { return s.barIcon(gtx, e, 14, col) })
					}),
					layout.Rigid(func(gtx C) D {
						l := material.Body2(s.Mat, text)
						l.TextSize = s.Mat.TextSize * 0.92
						l.Color = s.Color(col)
						l.MaxLines = 1
						return l.Layout(gtx)
					}))
			})
		})
		sz := image.Pt(m.Dims.Size.X, height)
		if e.OnClick != nil && e.click.Hovered() {
			Fill(gtx, s.Color("--bg-hover"), image.Rectangle{Max: sz})
		}
		o := op.Offset(image.Pt(0, (height-m.Dims.Size.Y)/2)).Push(gtx.Ops)
		m.Call.Add(gtx.Ops)
		o.Pop()
		return D{Size: sz}
	}
	if e.OnClick == nil && e.Tooltip == nil {
		return content(gtx)
	}
	if e.OnClick != nil {
		return hand.Layout(gtx, &e.click, content)
	}
	return e.click.Layout(gtx, content)
}

// barIcon draws the item's icon, size dp square.
func (s *Shell) barIcon(gtx C, e *barEntry, size float32, col string) D {
	if e.Draw != nil {
		px := gtx.Dp(dp(size))
		gtx.Constraints = layout.Exact(image.Pt(px, px))
		return e.Draw(gtx, px, s.Color(col))
	}
	return s.DrawIcon(gtx, e.Icon, size, col)
}

// layoutTitleItem draws a title bar widget (style.css .tb-widget,
// .tb-icon, .tb-search): 28 dp high, rounded 6 dp, the hover background,
// centred in the bar.
func (s *Shell) layoutTitleItem(gtx C, e *barEntry, text, defaultColor string, height int) D {
	disabled := e.Disabled != nil && e.Disabled()
	h := gtx.Dp(28)
	if e.OnClick != nil && e.click.Clicked(gtx) && !disabled {
		// Where the item is, in the window: the pointer less where it
		// pressed in the item (a dropdown opens under it, BarAnchor).
		x := s.pointer.X
		if hist := e.click.History(); len(hist) > 0 {
			x -= hist[len(hist)-1].Position.X
		}
		top := (height - h) / 2
		s.barAnchor = image.Rect(x, top, x+e.width, top+h)
		e.OnClick()
	}
	if e.Tooltip != nil && e.click.Hovered() {
		s.Tooltip(e.Tooltip())
	}
	col := defaultColor
	if e.Color != nil {
		if c := e.Color(); c != "" {
			col = c
		}
	}
	size := e.IconSize
	if size == 0 {
		size = 14
	}
	label := func(gtx C, txt, colVar string, scale float32, bold bool) D {
		l := material.Body2(s.Mat, txt)
		l.TextSize = s.Mat.TextSize * unit.Sp(scale)
		l.Color = s.Color(colVar)
		l.MaxLines = 1
		if bold {
			l.Font.Weight = font.SemiBold
		}
		return l.Layout(gtx)
	}
	busy := e.Busy != nil && e.Busy()
	icon := func(gtx C) D {
		if busy {
			defer paint.PushOpacity(gtx.Ops, pulse(gtx.Now)).Pop()
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 30)})
		}
		return s.barIcon(gtx, e, size, col)
	}
	row := func(gtx C) D {
		var kids []layout.FlexChild
		if e.Icon != "" || e.Draw != nil {
			kids = append(kids, layout.Rigid(icon))
		}
		if text != "" {
			kids = append(kids, layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(220))
				labelCol := col
				if e.Field {
					labelCol = "--fg-muted"
				}
				return layout.Inset{Left: dp(6)}.Layout(gtx, func(gtx C) D { return label(gtx, text, labelCol, 1, e.Bold) })
			}))
		}
		if e.Extra != nil {
			if x := e.Extra(); x != "" {
				kids = append(kids, layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: dp(6)}.Layout(gtx, func(gtx C) D { return label(gtx, x, "--fg-muted", 11.0/13, false) })
				}))
			}
		}
		if e.Field {
			kids = append(kids, layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }))
			if e.Kbd != nil {
				if k := e.Kbd(); k != "" {
					kids = append(kids, layout.Rigid(func(gtx C) D { return s.kbd(gtx, k) }))
				}
			}
		}
		if e.Caret {
			kids = append(kids, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: dp(4)}.Layout(gtx, func(gtx C) D {
					px := gtx.Dp(12)
					gtx.Constraints = layout.Exact(image.Pt(px, px))
					return fileicons.Tool(gtx, s.fileIconStyle(12), "caret", s.Color("--fg-faint"))
				})
			}))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	}
	content := func(gtx C) D {
		var w int
		var m Recorded
		switch {
		case e.Field:
			w = gtx.Dp(220)
			m = Record(gtx, func(gtx C) D {
				gtx.Constraints = layout.Constraints{Min: image.Pt(w-gtx.Dp(16), 0), Max: image.Pt(w-gtx.Dp(16), h)}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, row))
			})
		case text == "":
			w = h
			m = Record(gtx, func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				return icon(gtx)
			})
		default:
			m = Record(gtx, func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				return row(gtx)
			})
			w = m.Dims.Size.X + gtx.Dp(16)
		}
		e.width = w
		top := (height - h) / 2
		box := image.Rect(0, top, w, top+h)
		if e.Field {
			paint.FillShape(gtx.Ops, s.Color("--border"), clip.Stroke{Path: clip.UniformRRect(box, gtx.Dp(6)).Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
		}
		if e.OnClick != nil && !disabled && e.click.Hovered() {
			FillRRect(gtx, s.Color("--bg-hover"), box, gtx.Dp(6))
		}
		if disabled {
			defer paint.PushOpacity(gtx.Ops, 0.35).Pop()
		}
		o := op.Offset(image.Pt((w-m.Dims.Size.X)/2, top+(h-m.Dims.Size.Y)/2)).Push(gtx.Ops)
		m.Call.Add(gtx.Ops)
		o.Pop()
		return D{Size: image.Pt(w, height)}
	}
	if e.OnClick == nil && e.Tooltip == nil {
		return content(gtx)
	}
	if e.OnClick != nil && !disabled {
		return hand.Layout(gtx, &e.click, content)
	}
	return e.click.Layout(gtx, content)
}

// pulse is the opacity of a pulsing icon at now: @keyframes pulse (0.3
// halfway through each second), eased in and out.
func pulse(now time.Time) float32 {
	t := float64(now.UnixNano()%int64(time.Second)) / float64(time.Second)
	return float32(0.65 + 0.35*math.Cos(2*math.Pi*t))
}

// kbd is the kit's key hint: small faint text in a thin rounded frame.
func (s *Shell) kbd(gtx C, keys string) D {
	m := Record(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return layout.Inset{Left: dp(4), Right: dp(4), Top: dp(1), Bottom: dp(1)}.Layout(gtx, func(gtx C) D {
			l := material.Body2(s.Mat, keys)
			l.TextSize = s.Mat.TextSize * 11 / 13
			l.Color = s.Color("--fg-faint")
			l.MaxLines = 1
			return l.Layout(gtx)
		})
	})
	r := image.Rectangle{Max: m.Dims.Size}
	paint.FillShape(gtx.Ops, s.Color("--border"), clip.Stroke{Path: clip.UniformRRect(r, gtx.Dp(4)).Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
	m.Call.Add(gtx.Ops)
	return m.Dims
}

// layoutStatusBar: the active tab's location, then the items.
func (s *Shell) layoutStatusBar(gtx C) D {
	h := gtx.Dp(24)
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	Fill(gtx, s.Color("--bg-sidebar"), image.Rect(0, 0, w, h))
	Fill(gtx, s.Color("--border"), image.Rect(0, 0, w, 1))
	location := ""
	if t := s.tabs.tabs[s.ActiveTab()]; t != nil {
		location = t.Status
		if location == "" {
			location = t.Title
		}
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			gtx.Constraints.Max.X = w / 2
			return layout.Inset{Left: dp(8), Right: dp(8), Top: dp(3)}.Layout(gtx, func(gtx C) D {
				l := material.Body2(s.Mat, location)
				l.TextSize = s.Mat.TextSize * 0.92
				l.Color = s.Color("--fg-muted")
				l.MaxLines = 1
				return l.Layout(gtx)
			})
		}),
	}
	children = append(children, s.layoutItems(gtx, &s.status, Left, "--fg-muted", h, false)...)
	children = append(children, layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, h)} }))
	children = append(children, s.layoutItems(gtx, &s.status, Right, "--fg-muted", h, false)...)
	layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	return D{Size: image.Pt(w, h)}
}

// Titlebar is where the title bar sits in the window (TitleBar.tsx's
// useTitlebarMetrics): its height, the room left of it for the window's
// own buttons (macOS's traffic lights, under a unified title bar) and
// whether its empty parts move the window.
type Titlebar struct {
	Height, Inset unit.Dp
	Drag          bool
}

// SetTitlebar places the title bar (the host, from the window's metrics).
// In full screen the inset is 12 dp, as on the web: the buttons are gone.
func (s *Shell) SetTitlebar(t Titlebar) {
	s.titlebar = t
	s.Invalidate()
}

// layoutTitleBar: the title bar's items, 40 dp high by default
// (TitleBar.tsx).
func (s *Shell) layoutTitleBar(gtx C) D {
	tb := s.titlebar
	if tb.Height == 0 {
		tb.Height = 40
	}
	inset := tb.Inset
	if inset == 0 || s.fullscreen {
		inset = 8
		if tb.Inset != 0 {
			inset = 12
		}
	}
	h := gtx.Dp(tb.Height)
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	Fill(gtx, s.Color("--bg-sidebar"), image.Rect(0, 0, w, h))
	Fill(gtx, s.Color("--border"), image.Rect(0, h-1, w, h))
	drag := func(gtx C, size image.Point) {
		if tb.Drag {
			defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
			system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
		}
	}
	children := []layout.FlexChild{layout.Rigid(func(gtx C) D {
		sz := image.Pt(gtx.Dp(inset), h)
		drag(gtx, sz)
		return D{Size: sz}
	})}
	children = append(children, s.layoutItems(gtx, &s.title, Left, "--fg", h-1, true)...)
	children = append(children, layout.Flexed(1, func(gtx C) D {
		sz := image.Pt(gtx.Constraints.Min.X, h)
		drag(gtx, sz)
		return D{Size: sz}
	}))
	children = append(children, s.layoutItems(gtx, &s.title, Right, "--fg-muted", h-1, true)...)
	children = append(children, layout.Rigid(layout.Spacer{Width: dp(6)}.Layout))
	layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	return D{Size: image.Pt(w, h)}
}
