// Package cards holds the drawing pieces the Workflows, Projects and TODO
// panels share: the panel header, collapsible sections, the kit's TaskCard
// (title, badges, meta line, notes, actions) and marker badges
// (components/tasks/badges.tsx). Colours are theme variables only.
package cards

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

type (
	// C is Gio's layout context.
	C = layout.Context
	// D is Gio's layout dimensions.
	D = layout.Dimensions
)

// UI draws with a shell's theme and a kit.
type UI struct {
	S *shell.Shell
	K *controls.Kit
}

// New makes a UI for s.
func New(s *shell.Shell) *UI { return &UI{S: s, K: controls.NewKit(s.Theme, s.UIShaper)} }

// Text draws one line in a theme colour ("" is --fg) at size (0: body).
func (u *UI) Text(gtx C, s, colorVar string, size unit.Sp) D {
	st := controls.TextStyle{Size: size}
	if colorVar != "" {
		st.Color = u.K.C(colorVar)
	}
	return u.K.Text(gtx, s, st)
}

// Wrapped draws wrapped text in a theme colour.
func (u *UI) Wrapped(gtx C, s, colorVar string, size unit.Sp) D {
	st := controls.TextStyle{Size: size, Wrap: true}
	if colorVar != "" {
		st.Color = u.K.C(colorVar)
	}
	return u.K.Text(gtx, s, st)
}

// Mono draws wrapped monospace text (output, commands).
func (u *UI) Mono(gtx C, s, colorVar string) D {
	st := controls.TextStyle{Size: 12, Wrap: true, Mono: true}
	if colorVar != "" {
		st.Color = u.K.C(colorVar)
	}
	return u.K.Text(gtx, s, st)
}

// Bold draws one semibold line.
func (u *UI) Bold(gtx C, s string, size unit.Sp) D {
	return u.K.Text(gtx, s, controls.TextStyle{Size: size, Weight: font.SemiBold})
}

// Column lays widgets out top to bottom, gap dp apart; nil ones are skipped.
func Column(gtx C, gap unit.Dp, ws ...layout.Widget) D {
	var ch []layout.FlexChild
	for _, w := range ws {
		if w == nil {
			continue
		}
		if len(ch) > 0 && gap > 0 {
			ch = append(ch, layout.Rigid(layout.Spacer{Height: gap}.Layout))
		}
		ch = append(ch, layout.Rigid(w))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
}

// Row lays widgets out left to right, centred, gap dp apart; nil ones are
// skipped.
func Row(gtx C, gap unit.Dp, ws ...layout.Widget) D {
	var ch []layout.FlexChild
	for _, w := range ws {
		if w == nil {
			continue
		}
		if len(ch) > 0 && gap > 0 {
			ch = append(ch, layout.Rigid(layout.Spacer{Width: gap}.Layout))
		}
		ch = append(ch, layout.Rigid(w))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, ch...)
}

// Wrap lays widgets out left to right and starts a new line when the width
// is used up (a meta line, a row of buttons).
func Wrap(gtx C, gap unit.Dp, ws ...layout.Widget) D {
	maxW := gtx.Constraints.Max.X
	g := gtx.Dp(gap)
	x, y, lineH, w := 0, 0, 0, 0
	cgtx := gtx
	cgtx.Constraints.Min = image.Point{}
	for _, wd := range ws {
		if wd == nil {
			continue
		}
		m := shell.Record(cgtx, wd)
		if m.Dims.Size.X == 0 && m.Dims.Size.Y == 0 {
			continue
		}
		if x > 0 && x+m.Dims.Size.X > maxW {
			x, y, lineH = 0, y+lineH+g, 0
		}
		st := pushOffset(gtx, image.Pt(x, y))
		m.Call.Add(gtx.Ops)
		st.Pop()
		x += m.Dims.Size.X + g
		lineH = max(lineH, m.Dims.Size.Y)
		w = max(w, x-g)
	}
	return D{Size: image.Pt(w, y+lineH)}
}

// Spread puts left at the start and right at the end of the width.
func Spread(gtx C, left, right layout.Widget) D {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, left), layout.Rigid(right))
}

// Box draws w with padding on a rounded rectangle; bg or border may be zero.
func Box(gtx C, bg, border color.NRGBA, pad unit.Dp, w layout.Widget) D {
	m := shell.Record(gtx, func(gtx C) D { return layout.UniformInset(pad).Layout(gtx, w) })
	r := image.Rectangle{Max: m.Dims.Size}
	rr := gtx.Dp(6)
	if bg.A > 0 {
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(r, rr).Op(gtx.Ops))
	}
	if border.A > 0 {
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.UniformRRect(r, rr).Path(gtx.Ops), Width: 1}.Op())
	}
	m.Call.Add(gtx.Ops)
	return m.Dims
}

// Clickable makes w a click target with a hover background.
func (u *UI) Clickable(gtx C, c *widget.Clickable, w layout.Widget) D {
	return c.Layout(gtx, func(gtx C) D {
		m := shell.Record(gtx, w)
		if c.Hovered() {
			shell.Fill(gtx, u.K.C("--bg-hover"), image.Rectangle{Max: m.Dims.Size})
			pointer.CursorPointer.Add(gtx.Ops)
		}
		m.Call.Add(gtx.Ops)
		return m.Dims
	})
}

// Header is a panel's title row with actions at its end (PanelHeader).
func (u *UI) Header(gtx C, title string, actions layout.Widget) D {
	return layout.Inset{Left: 12, Right: 8, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		gtx.Constraints.Min.Y = gtx.Dp(24)
		if actions == nil {
			actions = func(C) D { return D{} }
		}
		return Spread(gtx, func(gtx C) D {
			return u.K.Text(gtx, title, controls.TextStyle{Size: 11, Weight: font.SemiBold, Color: u.K.C("--fg-muted")})
		}, actions)
	})
}

// Section is a collapsible group heading (TreeSection): a chevron, the
// title, a muted hint and the count. It reports a click (toggle).
func (u *UI) Section(gtx C, c *widget.Clickable, title, hint, count string, open bool) (D, bool) {
	clicked := c.Clicked(gtx)
	if clicked {
		gtx.Execute(op.InvalidateCmd{}) // the caller changes what it draws
	}
	d := u.Clickable(gtx, c, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Left: 8, Right: 10, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			chev := "▸"
			if open {
				chev = "▾"
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return u.Text(gtx, chev+" ", "--fg-muted", 12) }),
				layout.Rigid(func(gtx C) D {
					return u.K.Text(gtx, title, controls.TextStyle{Size: 12, Weight: font.SemiBold})
				}),
				layout.Flexed(1, func(gtx C) D {
					if hint == "" {
						return D{}
					}
					return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return u.Text(gtx, hint, "--fg-faint", 11) })
				}),
				layout.Rigid(func(gtx C) D {
					if count == "" {
						return D{}
					}
					return u.Count(gtx, count)
				}))
		})
	})
	return d, clicked
}

// Group is a plain group heading (TreeRow emphasis="group") with a count.
func (u *UI) Group(gtx C, title, count string) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Inset{Left: 12, Right: 10, Top: 8, Bottom: 4}.Layout(gtx, func(gtx C) D {
		return Spread(gtx, func(gtx C) D {
			return u.K.Text(gtx, title, controls.TextStyle{Size: 12, Weight: font.SemiBold})
		}, func(gtx C) D {
			if count == "" {
				return D{}
			}
			return u.Count(gtx, count)
		})
	})
}

// Count is a small muted count badge (CountBadge).
func (u *UI) Count(gtx C, s string) D {
	var b controls.Badge
	return b.Layout(gtx, u.K, controls.BadgeProps{Text: s, Color: controls.BadgeGrey, Style: controls.BadgeOutline})
}

// Tone is a marker's or a note's colour: "" (neutral), "muted", "warn",
// "error", or a state colour of the kit.
type Tone string

// Badge colours of the tones (MarkerBadge, TaskStateBadge, the kit Badge).
func badgeColor(t Tone) controls.BadgeColor {
	switch t {
	case "warn", "yellow":
		return controls.BadgeYellow
	case "error", "red", "danger":
		return controls.BadgeRed
	case "blue", "info":
		return controls.BadgeBlue
	case "green", "ok":
		return controls.BadgeGreen
	case "indigo", "orange", "accent":
		return controls.BadgeOrange
	}
	return controls.BadgeGrey
}

// Marker draws a small badge in a tone with a tooltip.
func (u *UI) Marker(gtx C, tip *controls.Tooltip, label string, tone Tone, hint string) D {
	w := func(gtx C) D {
		var b controls.Badge
		return b.Layout(gtx, u.K, controls.BadgeProps{Text: label, Color: badgeColor(tone)})
	}
	if tip == nil || hint == "" {
		return w(gtx)
	}
	return tip.Layout(gtx, u.K, controls.TooltipProps{Text: hint}, w)
}

// NoteColor is the theme variable of a note's tone.
func NoteColor(t Tone) string {
	switch t {
	case "warn":
		return "--warn"
	case "error", "danger":
		return "--danger"
	case "faint":
		return "--fg-faint"
	case "":
		return "--fg-muted"
	}
	return "--fg-muted"
}

// Note is a line under a card's meta (TaskCardNote).
type Note struct {
	Text string
	Tone Tone
	Mono bool
}

// Card is the kit's TaskCard: everything but Label is optional.
type Card struct {
	Status layout.Widget // before the label (a state badge)
	Label  string
	Badges []layout.Widget // after the label
	Trail  layout.Widget   // at the end of the label line
	Meta   []layout.Widget
	Notes  []Note
	Body   layout.Widget // under the notes (an item's tasks)
	// Actions are drawn under everything, left to right.
	Actions []layout.Widget
	// Open, when set, makes the card's head a click target.
	Open *widget.Clickable
	// Framed draws the card's border (frame="card": the board).
	Framed bool
}

// TaskCard draws a card the width it is given.
func (u *UI) TaskCard(gtx C, c Card) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	head := func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return Column(gtx, 3,
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if c.Status == nil {
							return D{}
						}
						return layout.Inset{Right: 6}.Layout(gtx, c.Status)
					}),
					layout.Flexed(1, func(gtx C) D {
						ws := []layout.Widget{func(gtx C) D { return u.Bold(gtx, c.Label, 13) }}
						return Wrap(gtx, 6, append(ws, c.Badges...)...)
					}),
					layout.Rigid(func(gtx C) D {
						if c.Trail == nil {
							return D{}
						}
						return layout.Inset{Left: 6}.Layout(gtx, c.Trail)
					}))
			},
			nonEmpty(len(c.Meta) > 0, func(gtx C) D { return Wrap(gtx, 8, c.Meta...) }),
			nonEmpty(len(c.Notes) > 0, func(gtx C) D {
				ws := make([]layout.Widget, len(c.Notes))
				for i, n := range c.Notes {
					ws[i] = func(gtx C) D {
						if n.Mono {
							return u.Mono(gtx, n.Text, NoteColor(n.Tone))
						}
						return u.Wrapped(gtx, n.Text, NoteColor(n.Tone), 12)
					}
				}
				return Column(gtx, 2, ws...)
			}))
	}
	body := func(gtx C) D {
		h := head
		if c.Open != nil {
			h = func(gtx C) D { return u.Clickable(gtx, c.Open, head) }
		}
		return Column(gtx, 4, h, c.Body, nonEmpty(len(c.Actions) > 0, func(gtx C) D { return Wrap(gtx, 4, c.Actions...) }))
	}
	if c.Framed {
		return Box(gtx, u.K.C("--bg-raised"), u.K.C("--border"), 8, body)
	}
	return layout.Inset{Left: 12, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, body)
}

func nonEmpty(ok bool, w layout.Widget) layout.Widget {
	if !ok {
		return nil
	}
	return w
}

// Placeholder is muted wrapped text with padding (.placeholder).
func (u *UI) Placeholder(gtx C, s, colorVar string) D {
	if colorVar == "" {
		colorVar = "--fg-muted"
	}
	return layout.Inset{Left: 12, Right: 12, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return u.Wrapped(gtx, s, colorVar, 12)
	})
}

// Notice is a bordered note with a marker and actions (.restricted-note,
// Alert size="inline").
func (u *UI) Notice(gtx C, marker layout.Widget, text, colorVar string, actions ...layout.Widget) D {
	return layout.Inset{Left: 8, Right: 8, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return Box(gtx, color.NRGBA{}, u.K.C("--border"), 8, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return Column(gtx, 4, marker, func(gtx C) D {
				if colorVar == "" {
					colorVar = "--fg-muted"
				}
				return u.Wrapped(gtx, text, colorVar, 12)
			}, nonEmpty(len(actions) > 0, func(gtx C) D { return Wrap(gtx, 4, actions...) }))
		})
	})
}

// Btn draws a small button and reports a click (none while disabled).
func (u *UI) Btn(gtx C, b *controls.Button, label string, v controls.Variant, disabled bool) (D, bool) {
	clicked := b.Clicked() && !disabled
	d := b.Layout(gtx, u.K, controls.ButtonProps{Label: label, Variant: v, Size: controls.SM, Disabled: disabled})
	return d, clicked
}

// Tip wraps w in a tooltip (nothing when hint is empty).
func (u *UI) Tip(gtx C, t *controls.Tooltip, hint string, w layout.Widget) D {
	if hint == "" {
		return w(gtx)
	}
	return t.Layout(gtx, u.K, controls.TooltipProps{Text: hint}, w)
}

// Field draws a form field's label above w.
func (u *UI) Field(gtx C, label string, w layout.Widget, help string) D {
	return Column(gtx, 4,
		nonEmpty(label != "", func(gtx C) D {
			return u.K.Text(gtx, label, controls.TextStyle{Size: 13, Weight: font.Medium})
		}),
		w,
		nonEmpty(help != "", func(gtx C) D { return u.Wrapped(gtx, help, "--fg-muted", 12) }))
}

// Pool keeps one widget state per key between frames.
type Pool[T any] map[string]*T

// Get returns the state of key, made on first use.
func (p Pool[T]) Get(k string) *T {
	if x := p[k]; x != nil {
		return x
	}
	x := new(T)
	p[k] = x
	return x
}

func pushOffset(gtx C, p image.Point) op.TransformStack { return op.Offset(p).Push(gtx.Ops) }
