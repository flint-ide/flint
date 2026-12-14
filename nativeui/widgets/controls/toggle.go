package controls

import (
	"image"
	"time"

	"gioui.org/op"
	"gioui.org/unit"
)

// CheckboxProps are what a Checkbox shows.
type CheckboxProps struct {
	// Label is the text beside the box (text-sm, --text-secondary); a click on
	// it toggles too.
	Label string
	// Description is the small text under the label.
	Description string
	// Error marks the box invalid (red border) and shows the message under it.
	Error string
	// Indeterminate draws a minus instead of a check (the kit's mixed state).
	Indeterminate bool
	Disabled      bool
}

// Checkbox is the kit's Checkbox (CheckboxField with its label): a 16 dp box
// with 4 px corners, --border border and --bg-raised fill; checked it is the
// accent with a stroke-3 check mark in --accent-fg; hovered and unchecked its
// border turns accent. Space toggles it (Enter doesn't, as for a web
// checkbox).
type Checkbox struct {
	Checked bool

	press   press
	changed bool
}

// Changed reports whether the box was toggled in a Layout since the last call.
func (c *Checkbox) Changed() bool {
	r := c.changed
	c.changed = false
	return r
}

// Focus gives the checkbox the keyboard focus.
func (c *Checkbox) Focus(gtx C) { focus(gtx, c) }

// Layout draws the checkbox with its label at the current origin.
func (c *Checkbox) Layout(gtx C, k *Kit, p CheckboxProps) D {
	c.press.spaceOnly = true
	c.press.update(gtx, c, !p.Disabled)
	if c.press.clicked() {
		c.Checked = !c.Checked
		c.changed = true
	}
	box := gtx.Dp(16)
	gap := gtx.Dp(8)
	on := c.Checked || p.Indeterminate
	invalid := p.Error != ""

	var bg, border = k.C("--bg-raised"), k.C("--border")
	switch {
	case on:
		bg, border = k.C("--accent"), k.C("--accent")
	case c.press.hovered() && !p.Disabled:
		bg, border = k.C("--bg"), k.C("--accent")
	}
	if invalid {
		border = k.C("--danger")
	}
	if c.press.ringVisible() {
		border = k.C("--accent")
	}
	bg, border = dimIf(bg, p.Disabled), dimIf(border, p.Disabled)

	// Row: the box (nudged 2 px down to sit on the label's first line), then the texts.
	lblSt := TextStyle{Size: 14, Color: dimIf(mix(k.C("--fg"), k.C("--fg-muted"), 0.28), p.Disabled)}
	descSt := TextStyle{Size: 12, Color: dimIf(k.C("--fg-muted"), p.Disabled)}
	textLeft := box + gap
	g := gtx
	g.Constraints.Min = image.Point{}
	g.Constraints.Max.X = max(gtx.Constraints.Max.X-textLeft, 0)
	var lblD, descD D
	rec := op.Record(gtx.Ops)
	if p.Label != "" {
		lblD = k.Text(g, p.Label, lblSt)
	}
	if p.Description != "" {
		st := op.Offset(image.Pt(0, lblD.Size.Y+gtx.Dp(2))).Push(gtx.Ops)
		descD = k.Text(g, p.Description, descSt)
		st.Pop()
	}
	texts := rec.Stop()
	textsH := lblD.Size.Y
	if p.Description != "" {
		textsH += gtx.Dp(2) + descD.Size.Y
	}
	boxY := gtx.Dp(2)
	if p.Label == "" {
		boxY = 0
	} else if lblD.Size.Y > box {
		boxY = (lblD.Size.Y - box) / 2
	}
	rowH := max(box+boxY, textsH)
	w := box
	if p.Label != "" {
		w = textLeft + max(lblD.Size.X, descD.Size.X)
	}

	hit := image.Rect(0, 0, w, rowH)
	boxR := image.Rect(0, boxY, box, boxY+box)
	rad := gtx.Dp(4)
	if c.press.ringVisible() {
		k.focusHalo(gtx, boxR, rad, invalid)
	}
	surface(gtx, boxR, rad, bg, border)
	if on {
		ic := dimIf(k.C("--accent-fg"), p.Disabled)
		st := op.Offset(boxR.Min).Push(gtx.Ops)
		center(gtx, boxR.Size(), func(gtx C) D {
			name, sw := "check", float32(3)
			if p.Indeterminate {
				name, sw = "minus", 4
			}
			return iconsLayout(gtx, name, 12, ic, sw)
		})
		st.Pop()
	}
	if p.Label != "" {
		st := op.Offset(image.Pt(textLeft, 0)).Push(gtx.Ops)
		texts.Add(gtx.Ops)
		st.Pop()
	}
	c.press.add(gtx, c, hit, !p.Disabled)
	dims := D{Size: hit.Size()}
	if invalid {
		defer op.Offset(image.Pt(box+gap, dims.Size.Y+gtx.Dp(4))).Push(gtx.Ops).Pop()
		d := k.Text(g, p.Error, TextStyle{Size: 12, Color: k.C("--danger")})
		dims.Size.Y += gtx.Dp(4) + d.Size.Y
		dims.Size.X = max(dims.Size.X, box+gap+d.Size.X)
	}
	return dims
}

// SwitchProps are what a Switch shows.
type SwitchProps struct {
	Disabled bool
	// Small is the 24 x 14 dp size (data-size="sm"); the default is 32 x 18.
	Small bool
	// Saving shows a spinner on the thumb and ignores clicks (the kit's `saving`).
	Saving bool
}

// Switch is the kit's Switch: a 32 x 18 dp track (24 x 14 small) with a round
// thumb that slides 14 dp (10). On it is the accent; off it is --fg-faint (the
// kit's dark-400). Space toggles it.
type Switch struct {
	On bool

	press   press
	changed bool
	// pos is the thumb's position, 0 (off) to 1 (on).
	pos     float32
	started bool
	last    time.Time
}

// Changed reports whether the switch was toggled in a Layout since the last call.
func (s *Switch) Changed() bool {
	r := s.changed
	s.changed = false
	return r
}

// Focus gives the switch the keyboard focus.
func (s *Switch) Focus(gtx C) { focus(gtx, s) }

// switchTime is how long the thumb takes to slide (the kit's 250 ms).
const switchTime = 200 * time.Millisecond

// Layout draws the switch at the current origin.
func (s *Switch) Layout(gtx C, k *Kit, p SwitchProps) D {
	s.press.spaceOnly = true
	s.press.update(gtx, s, !p.Disabled && !p.Saving)
	if s.press.clicked() {
		s.On = !s.On
		s.changed = true
	}
	target := float32(0)
	if s.On {
		target = 1
	}
	if !s.started || gtx.Now.IsZero() {
		s.pos, s.started = target, true
	} else if s.pos != target {
		dt := float32(gtx.Now.Sub(s.last)) / float32(switchTime)
		if s.last.IsZero() || dt > 1 {
			dt = 1
		}
		if s.pos < target {
			s.pos = min(s.pos+dt, target)
		} else {
			s.pos = max(s.pos-dt, target)
		}
		if s.pos != target {
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	s.last = gtx.Now

	w, h, thumb, travel := gtx.Dp(32), gtx.Dp(18), gtx.Dp(16), gtx.Dp(14)
	if p.Small {
		w, h, thumb, travel = gtx.Dp(24), gtx.Dp(14), gtx.Dp(12), gtx.Dp(10)
	}
	box := image.Rect(0, 0, w, h)
	off, on := k.C("--fg-faint"), k.C("--accent")
	track := mix(off, on, s.pos)
	// Thumb: --bg-raised on light; on dark --fg when off and --accent-fg when on
	// (dark:data-unchecked:bg-foreground, dark:data-checked:bg-primary-foreground).
	thumbC := k.C("--bg-raised")
	if k.Theme.Dark {
		thumbC = mix(k.C("--fg"), k.C("--accent-fg"), s.pos)
	}
	track, thumbC = dimIf(track, p.Disabled), dimIf(thumbC, p.Disabled)
	if s.press.ringVisible() {
		k.focusHalo(gtx, box, h/2, false)
	}
	fillRR(gtx, track, box, h/2)
	pad := (h - thumb) / 2
	tx := pad + int(float32(travel)*s.pos+0.5)
	tr := image.Rect(tx, pad, tx+thumb, pad+thumb)
	fillRR(gtx, thumbC, tr, thumb/2)
	if p.Saving {
		st := op.Offset(tr.Min).Push(gtx.Ops)
		center(gtx, tr.Size(), func(gtx C) D { return k.spinnerGlyph(gtx, unit.Dp(float32(thumb)/gtx.Metric.PxPerDp*0.7), off) })
		st.Pop()
	}
	s.press.add(gtx, s, box, !p.Disabled && !p.Saving)
	return D{Size: box.Size()}
}
