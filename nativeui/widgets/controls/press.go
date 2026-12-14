package controls

import (
	"image"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"
)

// press is the behaviour buttons, checkboxes, switches and segments share: a
// primary-button click, keyboard activation (Enter on press, Space on release,
// as a web button does), being a Tab stop, and knowing whether the focus ring
// should show (the web's :focus-visible: focus from the keyboard, not from a
// click).
type press struct {
	click gesture.Click
	// pressedKey is the activation key that went down while focused.
	pressedKey key.Name
	focused    bool
	// byMouse says the focus came from a click, which hides the ring.
	byMouse bool
	// activated counts activations not yet taken.
	activated int
	// lastClick is where the last click was, in the control's coordinates.
	lastClick image.Point
	// spaceOnly makes Enter not activate (checkboxes and switches: Enter is
	// for the form around them).
	spaceOnly bool
}

// update reads the events of the control tagged tag and counts activations.
// A control that is not enabled takes none and isn't focusable.
func (p *press) update(gtx C, tag event.Tag, enabled bool) {
	for {
		e, ok := p.click.Update(gtx.Source)
		if !ok {
			break
		}
		if !enabled {
			continue
		}
		switch e.Kind {
		case gesture.KindPress:
			p.byMouse = true
			gtx.Execute(key.FocusCmd{Tag: tag})
		case gesture.KindClick:
			p.activated++
			p.lastClick = e.Position
		}
	}
	if !enabled {
		p.focused, p.byMouse, p.pressedKey = false, false, ""
		return
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: tag},
			key.Filter{Focus: tag, Name: key.NameReturn},
			key.Filter{Focus: tag, Name: key.NameEnter},
			key.Filter{Focus: tag, Name: key.NameSpace},
		)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case key.FocusEvent:
			p.focused = e.Focus
			if !e.Focus {
				p.byMouse, p.pressedKey = false, ""
			}
		case key.Event:
			switch {
			case e.Name == key.NameSpace && e.State == key.Press:
				p.pressedKey = e.Name
			case e.Name == key.NameSpace && e.State == key.Release:
				if p.pressedKey == e.Name {
					p.pressedKey = ""
					p.activated++
				}
			case (e.Name == key.NameReturn || e.Name == key.NameEnter) && e.State == key.Press && !p.spaceOnly:
				p.activated++
			}
		}
	}
	p.focused = gtx.Focused(tag)
}

// clicked reports one activation, if there is one.
func (p *press) clicked() bool {
	if p.activated == 0 {
		return false
	}
	p.activated--
	return true
}

// ringVisible says whether to draw the focus ring.
func (p *press) ringVisible() bool { return p.focused && !p.byMouse }

func (p *press) hovered() bool { return p.click.Hovered() }
func (p *press) pressed() bool { return p.click.Pressed() }

// add registers the control over box r (in the current coordinates): the
// pointer area, the focus tag and the hand cursor.
func (p *press) add(gtx C, tag event.Tag, r image.Rectangle, enabled bool) {
	if !enabled {
		return
	}
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	pointer.CursorPointer.Add(gtx.Ops)
	p.click.Add(gtx.Ops)
	event.Op(gtx.Ops, tag)
}

// focus asks for the keyboard focus for tag.
func focus(gtx C, tag event.Tag) { gtx.Execute(key.FocusCmd{Tag: tag}) }

// eventOp registers tag as an event target in the current clip area.
func eventOp(gtx C, tag event.Tag) { event.Op(gtx.Ops, tag) }
