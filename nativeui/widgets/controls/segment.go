package controls

import (
	"image"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// SegmentOption is one choice of a Segment.
type SegmentOption struct {
	Value, Label string
	// Icon is an icon name shown before the label.
	Icon     string
	Disabled bool
}

// SegmentSize is the kit's Segment `size`.
type SegmentSize uint8

const (
	// SegMD is the kit's default: a 36 dp track with 28 dp options and 14 px text.
	SegMD SegmentSize = iota
	// SegXS has 28 dp options with 12 px text in a 2 px padded track (size="xs",
	// the Markdown view switch).
	SegXS
	// SegSM has 24 dp options with 12 px text (size="sm", the usage range).
	SegSM
	// SegLG is a 40 dp track with 32 dp options.
	SegLG
)

type segMetrics struct {
	option, padX, pad, text int // dp (text in sp)
	radius                  int // option radius for the rounded shape
}

func (s SegmentSize) metrics() segMetrics {
	// SEGMENT_SIZE in @wunderui/react: xs "p-0.5 / h-7 px-2.5 text-xs", sm "p-0.5 /
	// h-6 px-3 text-xs", md "h-(--control-md) px-1 / h-[calc(var(--control-md)-0.5rem)]
	// px-3 text-sm", lg the same with --control-lg. Rounded options: 6 px for
	// xs and sm (radius-md minus 2), 4 px (rounded-sm) for md and lg.
	switch s {
	case SegXS:
		return segMetrics{28, 10, 2, 12, 6}
	case SegSM:
		return segMetrics{24, 12, 2, 12, 6}
	case SegLG:
		return segMetrics{32, 12, 4, 14, 4}
	}
	return segMetrics{28, 12, 4, 14, 4}
}

// SegmentMove is the option a navigation key moves to from index cur:
// ArrowLeft and ArrowRight step (wrapping) over the enabled options, Home and
// End go to the first and last enabled one (the kit Segment's onKeyDown). It
// returns cur for any other key or when no option is enabled.
func SegmentMove(opts []SegmentOption, cur int, name key.Name) int {
	var enabled []int
	at := -1
	for i, o := range opts {
		if !o.Disabled {
			if i == cur {
				at = len(enabled)
			}
			enabled = append(enabled, i)
		}
	}
	if len(enabled) == 0 {
		return cur
	}
	if at < 0 {
		at = 0
	}
	last := len(enabled) - 1
	switch name {
	case key.NameHome:
		return enabled[0]
	case key.NameEnd:
		return enabled[last]
	case key.NameRightArrow:
		return enabled[(at+1)%len(enabled)]
	case key.NameLeftArrow:
		return enabled[(at+last)%len(enabled)]
	}
	return cur
}

// SegmentProps are what a Segment shows.
type SegmentProps struct {
	Options []SegmentOption
	Size    SegmentSize
	// Pill makes the track and options fully round (the kit's default shape);
	// Flint uses the rounded shape, which is the default here.
	Pill     bool
	Disabled bool
}

// Segment is the kit's Segment, a segmented selector (role "tablist"): one Tab
// stop; ArrowLeft/ArrowRight/Home/End move the choice, which is applied at once.
type Segment struct {
	// Value is the chosen option's Value.
	Value string

	clicks  []gesture.Click
	hovered int
	focused bool
	byMouse bool
	changed bool
}

// Changed reports whether the choice changed in a Layout since the last call.
func (s *Segment) Changed() bool {
	r := s.changed
	s.changed = false
	return r
}

// Focus gives the segment the keyboard focus.
func (s *Segment) Focus(gtx C) { focus(gtx, s) }

func (s *Segment) index(opts []SegmentOption) int {
	for i, o := range opts {
		if o.Value == s.Value {
			return i
		}
	}
	return -1
}

// Layout draws the segment at the current origin.
func (s *Segment) Layout(gtx C, k *Kit, p SegmentProps) D {
	opts := p.Options
	if len(s.clicks) != len(opts) {
		s.clicks = make([]gesture.Click, len(opts))
	}
	m := p.Size.metrics()
	enabled := !p.Disabled

	// Events: clicks on options, then keys.
	for i := range s.clicks {
		for {
			e, ok := s.clicks[i].Update(gtx.Source)
			if !ok {
				break
			}
			if enabled && !opts[i].Disabled && e.Kind == gesture.KindPress {
				s.byMouse = true
				gtx.Execute(key.FocusCmd{Tag: s})
			}
			if enabled && !opts[i].Disabled && e.Kind == gesture.KindClick && s.Value != opts[i].Value {
				s.Value, s.changed = opts[i].Value, true
			}
		}
	}
	if enabled {
		for {
			ev, ok := gtx.Event(
				key.FocusFilter{Target: s},
				key.Filter{Focus: s, Name: key.NameLeftArrow},
				key.Filter{Focus: s, Name: key.NameRightArrow},
				key.Filter{Focus: s, Name: key.NameHome},
				key.Filter{Focus: s, Name: key.NameEnd},
			)
			if !ok {
				break
			}
			switch e := ev.(type) {
			case key.FocusEvent:
				if !e.Focus {
					s.byMouse = false
				}
			case key.Event:
				if e.State != key.Press {
					continue
				}
				cur := s.index(opts)
				if cur < 0 {
					cur = 0
				}
				if to := SegmentMove(opts, cur, e.Name); to != cur || s.index(opts) < 0 {
					if to >= 0 && to < len(opts) && s.Value != opts[to].Value {
						s.Value, s.changed = opts[to].Value, true
					}
				}
			}
		}
	}
	s.focused = enabled && gtx.Focused(s)
	ring := s.focused && !s.byMouse

	// Geometry.
	trackH := gtx.Dp(unit.Dp(m.option + 2*m.pad))
	optH := gtx.Dp(unit.Dp(m.option))
	pad, gap := gtx.Dp(unit.Dp(m.pad)), gtx.Dp(2)
	ts := TextStyle{Size: unit.Sp(m.text), Weight: font.Medium}
	iconPx := gtx.Dp(unit.Dp(map[bool]int{true: 14, false: 16}[m.text == 12]))
	widths := make([]int, len(opts))
	x := pad
	for i, o := range opts {
		w := k.TextWidth(gtx, o.Label, ts) + 2*gtx.Dp(unit.Dp(m.padX))
		if o.Icon != "" {
			w += iconPx + gtx.Dp(8)
			if m.text == 12 {
				w -= gtx.Dp(2)
			}
		}
		widths[i] = w
		x += w + gap
	}
	trackW := x - gap + pad
	if len(opts) == 0 {
		trackW = 2 * pad
	}
	trackW = min(trackW, gtx.Constraints.Max.X)
	track := image.Rect(0, 0, trackW, trackH)
	trackR, optR := gtx.Dp(radiusMD), gtx.Dp(unit.Dp(m.radius))
	if p.Pill {
		trackR, optR = trackH/2, optH/2
	}
	fillRR(gtx, dimIf(k.C("--bg-hover"), !enabled), track, trackR)
	if enabled {
		// The focus tag goes under the options, whose own clicks sit on top.
		func() {
			defer clip.Rect(track).Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, s)
		}()
	}

	cur := s.index(opts)
	x = pad
	for i, o := range opts {
		r := image.Rect(x, pad, x+widths[i], pad+optH)
		x += widths[i] + gap
		on := i == cur
		off := o.Disabled || !enabled
		fg := mix(k.C("--fg"), k.C("--fg-muted"), 0.28)
		hov := s.clicks[i].Hovered() && !off
		switch {
		case on:
			if ring {
				k.focusHalo(gtx, r, optR, false)
			}
			fillRR(gtx, k.C("--bg"), r, optR)
			fg = k.C("--fg")
		case hov:
			fillRR(gtx, k.C("--bg"), r, optR)
			fg = k.C("--fg")
		}
		if on && ring {
			// The ring's border: a thin accent edge around the chosen option.
			fillRR(gtx, k.C("--accent"), r, optR)
			fillRR(gtx, k.C("--bg"), r.Inset(max(gtx.Dp(1), 1)), max(optR-1, 0))
		}
		fg = dimIf(fg, off)
		cw := widths[i] - 2*gtx.Dp(unit.Dp(m.padX))
		st := op.Offset(r.Min).Push(gtx.Ops)
		center(gtx, r.Size(), func(gtx C) D {
			g := gtx
			ts := ts
			ts.Color = fg
			return layout.Flex{Alignment: layout.Middle}.Layout(g,
				layout.Rigid(func(gtx C) D {
					if o.Icon == "" {
						return D{}
					}
					d := k.Icon(gtx, o.Icon, unit.Dp(float32(iconPx)/gtx.Metric.PxPerDp), fg)
					d.Size.X += gtx.Dp(map[bool]unit.Dp{true: 6, false: 8}[m.text == 12])
					return d
				}),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = max(cw, 0)
					return k.Text(gtx, o.Label, ts)
				}),
			)
		})
		st.Pop()
		if !off {
			func() {
				defer op.Offset(r.Min).Push(gtx.Ops).Pop()
				defer clip.Rect(image.Rectangle{Max: r.Size()}).Push(gtx.Ops).Pop()
				pointer.CursorPointer.Add(gtx.Ops)
				s.clicks[i].Add(gtx.Ops)
			}()
		}
	}
	return D{Size: track.Size()}
}
