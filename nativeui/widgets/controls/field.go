package controls

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// InputKind is an Input's type (the HTML `type`).
type InputKind uint8

const (
	// InputText is a plain one-line text field.
	InputText InputKind = iota
	// InputPassword masks the text and offers a show/hide button.
	InputPassword
	// InputNumber accepts only digits, signs, '.' and 'e', and steps its value
	// with ArrowUp/ArrowDown by Step (default 1) within Min and Max.
	InputNumber
)

// InputProps are what an Input shows.
type InputProps struct {
	Kind InputKind
	// Size is the field height class: SM 32 dp (13 px text), MD 36 (14 px),
	// LG 40 (the kit's --field-sm/md/lg).
	Size Size
	// Placeholder is shown while the field is empty.
	Placeholder string
	// Label is a 14 px medium label above the field; Optional appends "(optional)".
	Label    string
	Optional bool
	// Helper is a 12 px hint under the field; Error replaces it, in the danger
	// colour, and gives the field the error look (red border).
	Helper, Error string
	// Icon is a leading icon name; Prefix and Suffix are muted text before and
	// after the value; Trailing is any widget at the end (the kit's
	// InputGroupAddon: toggles, a copy button).
	Icon           string
	Prefix, Suffix string
	Trailing       layout.Widget
	Disabled       bool
	ReadOnly       bool
	// Mono sets the value in the monospace font.
	Mono bool
	// NoReveal hides the show/hide button of a password field.
	NoReveal bool
	// Min, Max and Step are for InputNumber; nil means no bound. A zero Step is 1.
	Min, Max *float64
	Step     float64
	// MaxLen limits the text length in characters (0: no limit).
	MaxLen int
}

// fieldEvents collects what a field's editor reported in a frame.
type fieldEvents struct {
	changed   bool
	submitted bool
	submit    string
	cancelled bool
}

// fieldCore is what Input and TextArea share: the editor, click-to-focus and
// the box with its focus, hover and error looks.
type fieldCore struct {
	ed    widget.Editor
	click gesture.Click
	ev    fieldEvents
}

func (f *fieldCore) Text() string { return f.ed.Text() }

// SetText replaces the text and moves the caret to its end.
func (f *fieldCore) SetText(s string) {
	f.ed.SetText(s)
	n := f.ed.Len()
	f.ed.SetCaret(n, n)
}

// SelectAll selects the whole text (the caret at its end), as a web
// field's select().
func (f *fieldCore) SelectAll() { f.ed.SetCaret(f.ed.Len(), 0) }

// Selection is the selected range in runes, start before end.
func (f *fieldCore) Selection() (start, end int) {
	a, b := f.ed.Selection()
	return min(a, b), max(a, b)
}

// Tag is the field's focus tag, for key filters of keys the field leaves
// alone or that its owner takes first (a list's arrows under a search box).
func (f *fieldCore) Tag() event.Tag { return &f.ed }

// Focus gives the field the keyboard focus.
func (f *fieldCore) Focus(gtx C) { gtx.Execute(key.FocusCmd{Tag: &f.ed}) }

// Focused reports whether the field has the keyboard focus.
func (f *fieldCore) Focused(gtx C) bool { return gtx.Focused(&f.ed) }

// Changed reports whether the user changed the text since the last call.
func (f *fieldCore) Changed() bool { r := f.ev.changed; f.ev.changed = false; return r }

// Submitted reports whether Enter (for a TextArea: Ctrl or Cmd with Enter, if
// enabled) was pressed since the last call, with the text at that moment.
func (f *fieldCore) Submitted() (string, bool) {
	r, s := f.ev.submitted, f.ev.submit
	f.ev.submitted, f.ev.submit = false, ""
	return s, r
}

// Cancelled reports whether Escape was pressed in the field since the last call.
func (f *fieldCore) Cancelled() bool { r := f.ev.cancelled; f.ev.cancelled = false; return r }

// update drains the editor's events and the Escape key.
func (f *fieldCore) update(gtx C, extra ...key.Filter) (extraKeys []key.Event) {
	filters := []key.Filter{{Focus: &f.ed, Name: key.NameEscape}}
	filters = append(filters, extra...)
	evFilters := make([]event.Filter, len(filters))
	for i, f := range filters {
		evFilters[i] = f
	}
	for {
		ev, ok := gtx.Event(evFilters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		if ke.Name == key.NameEscape {
			f.ev.cancelled = true
			continue
		}
		extraKeys = append(extraKeys, ke)
	}
	for {
		e, ok := f.ed.Update(gtx)
		if !ok {
			break
		}
		switch e := e.(type) {
		case widget.ChangeEvent:
			f.ev.changed = true
		case widget.SubmitEvent:
			f.ev.submitted, f.ev.submit = true, e.Text
		}
	}
	return extraKeys
}

// box paints the field's frame and lays inner out inside it. h is the height
// (0: the inner widget's), pad the horizontal padding.
type boxCfg struct {
	h, padX, padY int
	invalid       bool
	disabled      bool
	readOnly      bool
	bg            color.NRGBA
}

func (f *fieldCore) box(gtx C, k *Kit, cfg boxCfg, inner func(gtx C) D) D {
	focused := !cfg.disabled && f.Focused(gtx)
	hovered := f.click.Hovered() && !cfg.disabled
	rad := gtx.Dp(radiusMD)

	// Lay out the inside first to learn the height of a growing box.
	g := gtx
	g.Constraints.Min = image.Point{}
	g.Constraints.Max.X = max(gtx.Constraints.Max.X-2*cfg.padX, 0)
	if cfg.h > 0 {
		g.Constraints.Max.Y = max(cfg.h-2*cfg.padY, 0)
	}
	rec := op.Record(gtx.Ops)
	d := inner(g)
	call := rec.Stop()
	h := cfg.h
	if h == 0 {
		h = d.Size.Y + 2*cfg.padY
	}
	w := gtx.Constraints.Max.X
	if gtx.Constraints.Max.X >= 1<<20 {
		w = d.Size.X + 2*cfg.padX
	}
	w = max(w, gtx.Constraints.Min.X)
	r := image.Rect(0, 0, w, h)

	bg := cfg.bg
	if bg == (color.NRGBA{}) {
		bg = k.C("--bg-raised")
	}
	if cfg.readOnly {
		bg = k.C("--bg-active")
	}
	border := k.C("--border")
	switch {
	case cfg.invalid:
		border = k.C("--danger")
	case focused:
		border = k.C("--accent")
	case hovered:
		border = k.C("--fg-muted")
	}
	if focused {
		k.focusHalo(gtx, r, rad, cfg.invalid)
	}
	surface(gtx, r, rad, dimIf(bg, cfg.disabled), dimIf(border, cfg.disabled))

	// Clicking the padding focuses the editor.
	for {
		e, ok := f.click.Update(gtx.Source)
		if !ok {
			break
		}
		if e.Kind == gesture.KindPress && !cfg.disabled {
			f.Focus(gtx)
		}
	}
	if !cfg.disabled {
		func() {
			defer clip.Rect(r).Push(gtx.Ops).Pop()
			pointer.CursorText.Add(gtx.Ops)
			f.click.Add(gtx.Ops)
		}()
	}
	st := op.Offset(image.Pt(cfg.padX, (h-d.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
	return D{Size: r.Size()}
}

// editorText draws the editor with the hint shown while it is empty.
func (f *fieldCore) editorText(gtx C, k *Kit, ts TextStyle, hint string, disabled bool) D {
	if ts.Size == 0 {
		ts.Size = k.BodySize()
	}
	families := k.Theme.UIFont
	if ts.Mono {
		families = k.Theme.MonoFont
	}
	fnt := fontOf(families, ts)
	mk := func(c color.NRGBA) op.CallOp {
		rec := op.Record(gtx.Ops)
		paint.ColorOp{Color: c}.Add(gtx.Ops)
		return rec.Stop()
	}
	textC := mk(dimIf(k.C("--fg"), disabled))
	selC := mk(k.C("--selection"))
	var maxLines int
	if f.ed.SingleLine {
		maxLines = 1
	}
	if disabled {
		gtx = gtx.Disabled()
	}
	if f.ed.Len() == 0 && hint != "" {
		rec := op.Record(gtx.Ops)
		hd := widget.Label{MaxLines: maxLines}.Layout(gtx, k.Shaper, fnt, ts.Size, hint, mk(dimIf(k.C("--fg-faint"), disabled)))
		hintCall := rec.Stop()
		gtx.Constraints.Min.Y = max(gtx.Constraints.Min.Y, hd.Size.Y)
		d := f.ed.Layout(gtx, k.Shaper, fnt, ts.Size, textC, selC)
		hintCall.Add(gtx.Ops)
		return d
	}
	return f.ed.Layout(gtx, k.Shaper, fnt, ts.Size, textC, selC)
}

// labelAbove draws the 14 px label of a field; returns its height with the gap.
func (k *Kit) fieldLabel(gtx C, label string, optional, disabled bool) D {
	gtx.Constraints.Min = image.Point{}
	ts := TextStyle{Size: 14, Weight: font.Medium, Color: dimIf(k.C("--fg"), disabled)}
	d := k.Text(gtx, label, ts)
	if optional {
		st := op.Offset(image.Pt(d.Size.X+gtx.Dp(4), 0)).Push(gtx.Ops)
		d2 := k.Text(gtx, "(optional)", TextStyle{Size: 14, Color: dimIf(k.C("--fg-muted"), disabled)})
		st.Pop()
		d.Size.X += gtx.Dp(4) + d2.Size.X
	}
	return d
}

// note draws helper or error text (12 px) under a field.
func (k *Kit) fieldNote(gtx C, s string, err, disabled bool) D {
	c := k.C("--fg-muted")
	if err {
		c = k.C("--danger")
	}
	return k.Text(gtx, s, TextStyle{Size: 12, Color: dimIf(c, disabled), Wrap: true})
}

// stack lays parts out one under another with gaps and returns the total size.
func stack(gtx C, gap int, parts ...func(gtx C) D) D {
	y, w := 0, 0
	for i, p := range parts {
		if p == nil {
			continue
		}
		if i > 0 && y > 0 {
			y += gap
		}
		st := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		d := p(gtx)
		st.Pop()
		y += d.Size.Y
		w = max(w, d.Size.X)
	}
	return D{Size: image.Pt(w, y)}
}

// Input is a one-line text field: the kit's Input (and InputGroup when it has
// an icon, prefix, suffix or trailing widget). Keep it between frames; read
// the text with Text, react with Changed, Submitted (Enter) and Cancelled
// (Escape). Focus: it is a Tab stop; the focus ring is the accent border with
// a halo.
type Input struct {
	fieldCore
	revealed bool
	reveal   press
	inited   bool
}

// Layout draws the field at the current origin, as wide as the maximum
// width it is given.
func (in *Input) Layout(gtx C, k *Kit, p InputProps) D {
	in.ed.SingleLine, in.ed.Submit = true, true
	in.ed.ReadOnly = p.ReadOnly || p.Disabled
	in.ed.MaxLen = p.MaxLen
	in.ed.Mask = 0
	in.ed.Filter = ""
	in.ed.InputHint = key.HintText
	switch p.Kind {
	case InputPassword:
		if !in.revealed {
			in.ed.Mask = '•'
		}
		in.ed.InputHint = key.HintPassword
	case InputNumber:
		in.ed.Filter = "0123456789.-+eE"
		in.ed.InputHint = key.HintNumeric
	}
	var extra []key.Filter
	if p.Kind == InputNumber && !p.Disabled && !p.ReadOnly {
		extra = []key.Filter{{Focus: &in.ed, Name: key.NameUpArrow}, {Focus: &in.ed, Name: key.NameDownArrow}}
	}
	if !p.Disabled {
		for _, ke := range in.update(gtx, extra...) {
			dir := 1
			if ke.Name == key.NameDownArrow {
				dir = -1
			}
			next := StepNumber(in.ed.Text(), dir, p.Step, p.Min, p.Max)
			in.SetText(next)
			in.ev.changed = true
		}
		in.reveal.update(gtx, &in.reveal, true)
		if in.reveal.clicked() {
			in.revealed = !in.revealed
		}
	}

	h := gtx.Dp(p.Size.Height())
	size := unit.Sp(14)
	if p.Size == SM {
		size = 13
	}
	ts := TextStyle{Size: size, Mono: p.Mono}
	invalid := p.Error != ""
	muted := dimIf(k.C("--fg-muted"), p.Disabled)

	field := func(gtx C) D {
		return in.box(gtx, k, boxCfg{h: h, padX: gtx.Dp(12), invalid: invalid, disabled: p.Disabled, readOnly: p.ReadOnly}, func(gtx C) D {
			return in.row(gtx, k, p, ts, muted)
		})
	}
	var parts []func(gtx C) D
	if p.Label != "" {
		parts = append(parts, func(gtx C) D { return k.fieldLabel(gtx, p.Label, p.Optional, p.Disabled) })
	}
	parts = append(parts, field)
	switch {
	case p.Error != "":
		parts = append(parts, func(gtx C) D { return k.fieldNote(gtx, p.Error, true, p.Disabled) })
	case p.Helper != "":
		parts = append(parts, func(gtx C) D { return k.fieldNote(gtx, p.Helper, false, p.Disabled) })
	}
	return stack(gtx, gtx.Dp(4), parts...)
}

// row lays out icon, prefix, editor, suffix and trailing widgets.
func (in *Input) row(gtx C, k *Kit, p InputProps, ts TextStyle, muted color.NRGBA) D {
	gap := gtx.Dp(8)
	g := gtx
	g.Constraints.Min = image.Point{}
	type cell struct {
		call op.CallOp
		size image.Point
		flex bool
	}
	var cells []cell
	add := func(w layout.Widget) {
		rec := op.Record(gtx.Ops)
		d := w(g)
		cells = append(cells, cell{call: rec.Stop(), size: d.Size})
	}
	if p.Icon != "" {
		add(func(gtx C) D { return k.Icon(gtx, p.Icon, 16, muted) })
	}
	if p.Prefix != "" {
		add(func(gtx C) D { return k.Text(gtx, p.Prefix, TextStyle{Size: ts.Size, Color: muted, Mono: ts.Mono}) })
	}
	used := 0
	for _, c := range cells {
		used += c.size.X + gap
	}
	var trail []cell
	addTrail := func(w layout.Widget) {
		rec := op.Record(gtx.Ops)
		d := w(g)
		trail = append(trail, cell{call: rec.Stop(), size: d.Size})
	}
	if p.Suffix != "" {
		addTrail(func(gtx C) D { return k.Text(gtx, p.Suffix, TextStyle{Size: ts.Size, Color: muted, Mono: ts.Mono}) })
	}
	if p.Trailing != nil {
		addTrail(p.Trailing)
	}
	if p.Kind == InputPassword && !p.NoReveal {
		addTrail(func(gtx C) D { return in.revealButton(gtx, k, p.Disabled) })
	}
	for _, c := range trail {
		used += c.size.X + gap
	}
	avail := gtx.Constraints.Max.X
	edW := max(avail-used, gtx.Dp(20))
	// Editor.
	eg := gtx
	eg.Constraints = layout.Constraints{Min: image.Pt(edW, 0), Max: image.Pt(edW, gtx.Constraints.Max.Y)}
	rec := op.Record(gtx.Ops)
	ed := in.editorText(eg, k, ts, p.Placeholder, p.Disabled)
	edCall := rec.Stop()
	h := ed.Size.Y
	for _, c := range append(append([]cell(nil), cells...), trail...) {
		h = max(h, c.size.Y)
	}
	x := 0
	put := func(c cell) {
		st := op.Offset(image.Pt(x, (h-c.size.Y)/2)).Push(gtx.Ops)
		c.call.Add(gtx.Ops)
		st.Pop()
		x += c.size.X + gap
	}
	for _, c := range cells {
		put(c)
	}
	st := op.Offset(image.Pt(x, (h-ed.Size.Y)/2)).Push(gtx.Ops)
	edCall.Add(gtx.Ops)
	st.Pop()
	x += edW + gap
	for _, c := range trail {
		put(c)
	}
	return D{Size: image.Pt(avail, h)}
}

// revealButton is the eye button of a password field.
func (in *Input) revealButton(gtx C, k *Kit, disabled bool) D {
	side := gtx.Dp(20)
	name := "show"
	if in.revealed {
		name = "hide"
	}
	c := k.C("--fg-muted")
	if in.reveal.hovered() {
		c = k.C("--fg")
	}
	r := image.Rect(0, 0, side, side)
	if in.reveal.ringVisible() {
		k.focusHalo(gtx, r, gtx.Dp(4), false)
	}
	center(gtx, r.Size(), func(gtx C) D { return k.Icon(gtx, name, 16, dimIf(c, disabled)) })
	in.reveal.add(gtx, &in.reveal, r, !disabled)
	return D{Size: r.Size()}
}

// Revealed reports whether a password field currently shows its text.
func (in *Input) Revealed() bool { return in.revealed }

// StepNumber applies an ArrowUp (dir > 0) or ArrowDown (dir < 0) press to the
// text of a number field, like a browser's number input: it adds or subtracts
// step (1 when zero) to the number in text (0 when empty or unreadable),
// clamps to min and max, and formats without trailing zeros. A value past a
// bound comes back to the bound.
func StepNumber(text string, dir int, step float64, min, max *float64) string {
	if step == 0 {
		step = 1
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		v = 0
	}
	// Work on the decimal grid of the step so 0.1 + 0.2 is 0.3.
	dec := decimals(step)
	if d := decimals(v); d > dec {
		dec = d
	}
	v += float64(dir) * step
	if min != nil && v < *min {
		v = *min
	}
	if max != nil && v > *max {
		v = *max
	}
	p := math.Pow(10, float64(dec))
	v = math.Round(v*p) / p
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// decimals is how many digits follow the decimal point of f (at most 10).
func decimals(f float64) int {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return min(len(s)-i-1, 10)
	}
	return 0
}

// TextAreaProps are what a TextArea shows.
type TextAreaProps struct {
	// Size is the minimum height: SM 72 dp, MD 96, LG 128 (--textarea-sm/md/lg).
	Size Size
	// Fill makes the area as tall as the maximum height it is given instead.
	Fill        bool
	Placeholder string
	Label       string
	Helper      string
	Error       string
	Disabled    bool
	ReadOnly    bool
	Mono        bool
	// MaxLen limits the length; with ShowCount "n/max" shows in the corner.
	MaxLen    int
	ShowCount bool
	// SubmitOnMod makes Ctrl/Cmd+Enter report a submit (the DB cell editor's
	// "⌘↵ commits"); plain Enter inserts a newline.
	SubmitOnMod bool
}

// TextArea is the kit's Textarea: a multi-line field that scrolls inside a
// box of --textarea-* height, 12 x 8 padding. The editor's own scrolling and
// selection apply.
type TextArea struct {
	fieldCore
}

// Layout draws the area at the current origin, as wide as allowed.
func (ta *TextArea) Layout(gtx C, k *Kit, p TextAreaProps) D {
	ta.ed.SingleLine, ta.ed.Submit = false, false
	ta.ed.ReadOnly = p.ReadOnly || p.Disabled
	ta.ed.MaxLen = p.MaxLen
	var extra []key.Filter
	if p.SubmitOnMod && !p.Disabled {
		extra = []key.Filter{{Focus: &ta.ed, Name: key.NameReturn, Required: key.ModShortcut}, {Focus: &ta.ed, Name: key.NameEnter, Required: key.ModShortcut}}
	}
	if !p.Disabled {
		for range ta.update(gtx, extra...) {
			ta.ev.submitted, ta.ev.submit = true, ta.ed.Text()
		}
	}
	h := gtx.Dp(map[Size]unit.Dp{SM: 72, MD: 96, LG: 128}[p.Size])
	if p.Fill {
		h = max(gtx.Constraints.Max.Y, h)
	}
	ts := TextStyle{Size: 14, Mono: p.Mono}
	padX, padY := gtx.Dp(12), gtx.Dp(8)
	counter := p.ShowCount && p.MaxLen > 0
	field := func(gtx C) D {
		cfg := boxCfg{h: h, padX: padX, padY: padY, invalid: p.Error != "", disabled: p.Disabled, readOnly: p.ReadOnly}
		d := ta.box(gtx, k, cfg, func(gtx C) D {
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
			return ta.editorText(gtx, k, ts, p.Placeholder, p.Disabled)
		})
		if counter {
			s := strconv.Itoa(ta.ed.Len()) + "/" + strconv.Itoa(p.MaxLen)
			g := gtx
			g.Constraints = layout.Constraints{Max: image.Pt(d.Size.X, d.Size.Y)}
			w := k.TextWidth(gtx, s, TextStyle{Size: 12})
			st := op.Offset(image.Pt(d.Size.X-w-padX, d.Size.Y-gtx.Dp(22))).Push(gtx.Ops)
			k.Text(g, s, TextStyle{Size: 12, Color: k.C("--fg-muted")})
			st.Pop()
		}
		return d
	}
	parts := []func(gtx C) D{}
	if p.Label != "" {
		parts = append(parts, func(gtx C) D { return k.fieldLabel(gtx, p.Label, false, p.Disabled) })
	}
	parts = append(parts, field)
	switch {
	case p.Error != "":
		parts = append(parts, func(gtx C) D { return k.fieldNote(gtx, p.Error, true, p.Disabled) })
	case p.Helper != "":
		parts = append(parts, func(gtx C) D { return k.fieldNote(gtx, p.Helper, false, p.Disabled) })
	}
	return stack(gtx, gtx.Dp(4), parts...)
}
