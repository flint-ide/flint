package extviews

import (
	"image"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"gioui.org/x/component"
	"golang.org/x/exp/shiny/materialdesign/icons"

	"flint/nativeui/hand"
)

// The toolbar (protocol.md, "Toolbar"): controls between a view's header and
// its content. A select, choice or text control sends its new value with
// view/action {item: "", action: id, value}; Flint shows the new value at
// once and resolves the view again when the extension answered without an
// error, so the extension doesn't send view/refresh for it. A button sends
// view/action {item: "", action: id}. A filter is never sent: the Panel hands
// its text to the body, which hides what doesn't match (filter.go).

const (
	// searchAbove: a select with more options than this has a search field.
	searchAbove = 10
	// maxPopupOptions caps the entries a select's menu draws at once; the
	// search field narrows the rest.
	maxPopupOptions = 300
)

// toolbarCallbacks are what the toolbar calls back into; the Panel binds them.
type toolbarCallbacks struct {
	// choose sends a select's, choice's or text's new value. It returns at
	// once; the toolbar is told how it ended with settle.
	choose func(control, value string)
	// press sends a button's click.
	press func(control string)
}

// controlW is one control and its widget state.
type controlW struct {
	c Control
	// value is what is shown: the extension's value, or the user's choice
	// until the extension answered.
	value string
	// drawn is the extension's value in the last answer.
	drawn   string
	pending bool // a choice is being sent
	reset   bool // it failed: show drawn again (next frame, by the UI goroutine)

	click widget.Clickable
	tip   component.TipArea
	segs  []widget.Clickable
	ed    widget.Editor // text
	pop   selectPopup
}

// toolbar is the toolbar of a Panel. It lives as long as the Panel: the
// filter's text stays across resolves (protocol.md, "filter").
type toolbar struct {
	cb toolbarCallbacks

	mu       sync.Mutex // guards the controls' pending and reset flags
	controls []*controlW
	filterEd widget.Editor
	hasFilt  bool
}

func newToolbar(cb toolbarCallbacks) *toolbar {
	tb := &toolbar{cb: cb}
	tb.filterEd.SingleLine = true
	tb.filterEd.MaxLen = 256
	return tb
}

// update takes the controls of a new answer, keeping the widget state of
// those that are still there (UI goroutine only).
func (tb *toolbar) update(list []Control) {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	old := map[string]*controlW{}
	for _, c := range tb.controls {
		old[c.c.ID] = c
	}
	tb.controls = tb.controls[:0:0]
	tb.hasFilt = false
	for _, c := range list {
		w := old[c.ID]
		if w == nil || w.c.Type != c.Type {
			w = &controlW{}
			w.pop.area.Activation = pointer.ButtonPrimary
			w.pop.area.AbsolutePosition = true
			w.ed.SingleLine, w.ed.Submit = true, true
			w.drawn = "\x00new" // never equal to a value
		}
		w.c = c
		if c.Type == "filter" {
			tb.hasFilt = true
		}
		sending := w.pending // a choice under way is shown until the answer
		if !sending {
			w.value = c.Value
		}
		w.pending = false
		if c.Type == "text" {
			w.ed.MaxLen = c.MaxLength
			if !sending && w.drawn != c.Value {
				w.ed.SetText(c.Value)
			}
		}
		w.drawn = c.Value
		tb.controls = append(tb.controls, w)
	}
}

// filterText is the filter's text, "" without a filter control.
func (tb *toolbar) filterText() string {
	tb.mu.Lock()
	has := tb.hasFilt
	tb.mu.Unlock()
	if !has {
		return ""
	}
	return tb.filterEd.Text()
}

// find returns a control by id. Callers hold tb.mu.
func (tb *toolbar) find(id string) *controlW {
	for _, c := range tb.controls {
		if c.c.ID == id {
			return c
		}
	}
	return nil
}

// choose is the user's choice of a value for a select, choice or text
// control: shown at once and sent. Nothing is sent for the value already
// shown, for a disabled control, or for a value a select or choice doesn't
// offer (Flint sends only an option's value).
func (tb *toolbar) choose(id, value string) {
	tb.mu.Lock()
	c := tb.find(id)
	if c == nil || c.c.Disabled || value == c.value {
		tb.mu.Unlock()
		return
	}
	switch c.c.Type {
	case "select", "choice":
		if !hasOption(c.c, value) {
			tb.mu.Unlock()
			return
		}
	case "text":
		if len([]rune(value)) > c.c.MaxLength && c.c.MaxLength > 0 {
			tb.mu.Unlock()
			return
		}
	default:
		tb.mu.Unlock()
		return
	}
	c.value, c.pending = value, true
	tb.mu.Unlock()
	tb.cb.choose(id, value)
}

// press is a click on a button.
func (tb *toolbar) press(id string) {
	tb.mu.Lock()
	c := tb.find(id)
	ok := c != nil && c.c.Type == "button" && !c.c.Disabled
	tb.mu.Unlock()
	if ok {
		tb.cb.press(id)
	}
}

// failed says the extension (or Flint) refused the value of a control: it
// shows the extension's value again.
func (tb *toolbar) failed(id string) {
	tb.mu.Lock()
	if c := tb.find(id); c != nil {
		c.value, c.pending, c.reset = c.drawn, false, true
		if c.drawn == "\x00new" {
			c.value = ""
		}
	}
	tb.mu.Unlock()
}

// value is what a control shows, for tests.
func (tb *toolbar) value(id string) string {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	if c := tb.find(id); c != nil {
		return c.value
	}
	return ""
}

func hasOption(c Control, value string) bool {
	for _, o := range c.Options {
		if o.Value == value {
			return true
		}
	}
	return false
}

func optionLabel(c Control, value string) (string, bool) {
	for _, o := range c.Options {
		if o.Value == value {
			return o.Label, true
		}
	}
	return "", false
}

// Layout draws the controls in order, wrapping onto more rows when the width
// needs it.
func (tb *toolbar) Layout(gtx C, l *Look) D {
	tb.mu.Lock()
	ctrls := append([]*controlW(nil), tb.controls...)
	for _, c := range ctrls {
		if c.reset {
			c.reset = false
			if c.c.Type == "text" {
				c.ed.SetText(c.drawn)
			}
		}
	}
	tb.mu.Unlock()
	if len(ctrls) == 0 {
		return D{}
	}
	padX, padY, gap := gtx.Dp(12), gtx.Dp(4), gtx.Dp(6)
	maxW := max(gtx.Constraints.Max.X-padX-gtx.Dp(8), 0)
	type placed struct {
		call op.CallOp
		size image.Point
		at   image.Point
	}
	items := make([]placed, len(ctrls))
	for i, c := range ctrls {
		cgtx := gtx
		cgtx.Constraints = layout.Constraints{Max: image.Pt(maxW, gtx.Constraints.Max.Y)}
		rec := op.Record(gtx.Ops)
		d := tb.draw(cgtx, l, c)
		items[i] = placed{call: rec.Stop(), size: d.Size}
	}
	x, y, rowH, rowStart := 0, padY, 0, 0
	closeRow := func(end int) {
		for j := rowStart; j < end; j++ {
			items[j].at.Y = y + (rowH-items[j].size.Y)/2
		}
		y += rowH + gap
		x, rowH, rowStart = 0, 0, end
	}
	for i := range items {
		if x > 0 && x+items[i].size.X > maxW {
			closeRow(i)
		}
		items[i].at.X = padX + x
		x += items[i].size.X + gap
		rowH = max(rowH, items[i].size.Y)
	}
	closeRow(len(items))
	for _, it := range items {
		st := op.Offset(it.at).Push(gtx.Ops)
		it.call.Add(gtx.Ops)
		st.Pop()
	}
	return D{Size: image.Pt(gtx.Constraints.Max.X, y-gap+padY)}
}

func (tb *toolbar) draw(gtx C, l *Look, c *controlW) D {
	switch c.c.Type {
	case "select":
		return tb.selectLayout(gtx, l, c)
	case "choice":
		return tb.choiceLayout(gtx, l, c)
	case "text":
		return tb.textLayout(gtx, l, c)
	case "button":
		return tb.buttonLayout(gtx, l, c)
	case "filter":
		return tb.filterLayout(gtx, l)
	}
	return D{}
}

// box draws content in a bordered, rounded box.
func box(gtx C, l *Look, border string, bg string, w layout.Widget) D {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx C) D {
			sz := gtx.Constraints.Min
			fillRR(gtx, l.C(border), image.Rectangle{Max: sz}, gtx.Dp(3))
			fillRR(gtx, l.C(bg), image.Rect(1, 1, sz.X-1, sz.Y-1), gtx.Dp(3))
			return D{Size: sz}
		}),
		layout.Stacked(w),
	)
}

func (tb *toolbar) buttonLayout(gtx C, l *Look, c *controlW) D {
	for c.click.Clicked(gtx) {
		tb.press(c.c.ID)
	}
	ic, _, ok := IconFor(c.c.Icon)
	if c.c.Icon == "" || !ok {
		b := l.button(&c.click, c.c.Label)
		if c.c.Disabled {
			b.Color = l.C("--fg-faint")
		}
		return b.Layout(gtx)
	}
	b := material.IconButton(l.Mat, &c.click, ic, c.c.Label)
	b.Size, b.Inset = 16, layout.UniformInset(6)
	b.Background = l.C("--bg-raised")
	b.Color = l.C("--fg")
	if c.c.Disabled {
		b.Color = l.C("--fg-faint")
	}
	return c.tip.Layout(gtx, component.DesktopTooltip(l.Mat, c.c.Label), func(gtx C) D { return hand.Over(gtx, b.Layout) })
}

func (tb *toolbar) choiceLayout(gtx C, l *Look, c *controlW) D {
	if len(c.segs) != len(c.c.Options) {
		c.segs = make([]widget.Clickable, len(c.c.Options))
	}
	for i := range c.segs {
		for c.segs[i].Clicked(gtx) {
			tb.choose(c.c.ID, c.c.Options[i].Value)
		}
	}
	return box(gtx, l, "--border", "--bg-raised", func(gtx C) D {
		return layout.Inset{Left: 1, Right: 1, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
			kids := make([]layout.FlexChild, len(c.segs))
			for i := range c.segs {
				o := c.c.Options[i]
				kids[i] = layout.Rigid(func(gtx C) D {
					on := o.Value == c.value
					return c.segs[i].Layout(gtx, func(gtx C) D {
						return layout.Stack{Alignment: layout.Center}.Layout(gtx,
							layout.Expanded(func(gtx C) D {
								switch {
								case on:
									fillRR(gtx, l.C("--accent-dim"), image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(2))
								case c.segs[i].Hovered():
									fillRR(gtx, l.C("--bg-hover"), image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(2))
								}
								return D{Size: gtx.Constraints.Min}
							}),
							layout.Stacked(func(gtx C) D {
								return layout.Inset{Left: 8, Right: 8, Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
									col := "--fg-muted"
									if on {
										col = "--fg"
									}
									lb := l.label(o.Label, col)
									lb.MaxLines = 1
									return lb.Layout(gtx)
								})
							}),
						)
					})
				})
			}
			return layout.Flex{}.Layout(gtx, kids...)
		})
	})
}

func (tb *toolbar) textLayout(gtx C, l *Look, c *controlW) D {
	for {
		ev, ok := c.ed.Update(gtx)
		if !ok {
			break
		}
		if se, ok := ev.(widget.SubmitEvent); ok {
			tb.choose(c.c.ID, se.Text)
		}
	}
	return editorBox(gtx, l, &c.ed, c.c.Label, 150, c.c.Disabled)
}

func (tb *toolbar) filterLayout(gtx C, l *Look) D {
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &tb.filterEd, Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			tb.filterEd.SetText("")
		}
	}
	label := "Filter"
	tb.mu.Lock()
	for _, c := range tb.controls {
		if c.c.Type == "filter" {
			label = c.c.Label
		}
	}
	tb.mu.Unlock()
	return editorBox(gtx, l, &tb.filterEd, label, 170, false)
}

// editorBox is a one-line field of a fixed width with a placeholder.
func editorBox(gtx C, l *Look, ed *widget.Editor, hint string, widthDp int, disabled bool) D {
	ed.ReadOnly = disabled
	e := material.Editor(l.Mat, ed, hint)
	e.HintColor = l.C("--fg-faint")
	e.SelectionColor = l.C("--selection")
	e.Color = l.C("--fg")
	w := min(gtx.Dp(unit.Dp(widthDp)), gtx.Constraints.Max.X)
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
	border := "--border"
	if gtx.Focused(ed) {
		border = "--accent"
	}
	return box(gtx, l, border, "--bg", func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Left: 6, Right: 6, Top: 3, Bottom: 3}.Layout(gtx, e.Layout)
	})
}

// ---- select ----

var dropIcon = sync.OnceValue(func() *widget.Icon {
	ic, _ := widget.NewIcon(icons.NavigationArrowDropDown)
	return ic
})

// selectPopup is a select's menu: a context area opened by the control's
// button, with a search field above the entries when there are many.
type selectPopup struct {
	area   component.ContextArea
	state  component.MenuState
	search widget.Editor
	clicks []widget.Clickable
}

// popupOptions are the indexes of the options the search text keeps, at most
// maxPopupOptions of them.
func popupOptions(opts []Option, typed string) []int {
	q := filterQuery(typed)
	var out []int
	for i, o := range opts {
		if q == "" || matchesFilter(q, o.Label) || matchesFilter(q, o.Description) || strings.Contains(strings.ToLower(o.Value), q) {
			if out = append(out, i); len(out) == maxPopupOptions {
				break
			}
		}
	}
	return out
}

func (tb *toolbar) selectLayout(gtx C, l *Look, c *controlW) D {
	p := &c.pop
	if len(p.clicks) != len(c.c.Options) {
		p.clicks = make([]widget.Clickable, len(c.c.Options))
	}
	p.search.SingleLine = true
	if p.area.Activated() && len(c.c.Options) > searchAbove {
		p.search.SetText("")
		gtx.Execute(key.FocusCmd{Tag: &p.search})
	}
	for i := range p.clicks {
		for p.clicks[i].Clicked(gtx) {
			p.area.Dismiss()
			tb.choose(c.c.ID, c.c.Options[i].Value)
		}
	}
	for c.click.Clicked(gtx) {
	}
	shown, ok := optionLabel(c.c, c.value)
	col := "--fg"
	if !ok {
		shown, col = "", "--fg-faint"
	}
	if c.c.Disabled {
		col = "--fg-faint"
	}
	opener := func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(280))
		return hand.Layout(gtx, &c.click, func(gtx C) D {
			return box(gtx, l, "--border", "--bg-raised", func(gtx C) D {
				return layout.Inset{Left: 8, Right: 8, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(l.label(c.c.Label+":", "--fg-muted").Layout),
						layout.Flexed(1, func(gtx C) D {
							lb := l.label(shown, col)
							lb.MaxLines = 1
							lb.Truncator = "…"
							return layout.Inset{Left: 6}.Layout(gtx, lb.Layout)
						}),
						layout.Rigid(func(gtx C) D {
							sz := gtx.Dp(18)
							gtx.Constraints = layout.Exact(image.Pt(sz, sz))
							return dropIcon().Layout(gtx, l.C("--fg-muted"))
						}),
					)
				})
			})
		})
	}
	if c.c.Disabled {
		return opener(gtx)
	}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(opener),
		layout.Expanded(func(gtx C) D {
			below := gtx.Constraints.Min.Y // the menu opens under the button
			return p.area.Layout(gtx, func(gtx C) D {
				return layout.Inset{Top: unit.Dp(float32(below) / gtx.Metric.PxPerDp)}.Layout(gtx, func(gtx C) D {
					return tb.popupLayout(gtx, l, c)
				})
			})
		}),
	)
}

func (tb *toolbar) popupLayout(gtx C, l *Look, c *controlW) D {
	p := &c.pop
	opts := c.c.Options
	idx := popupOptions(opts, p.search.Text())
	p.state.Options = p.state.Options[:0]
	if len(opts) > searchAbove {
		p.state.Options = append(p.state.Options, func(gtx C) D {
			return layout.UniformInset(6).Layout(gtx, func(gtx C) D {
				return editorBox(gtx, l, &p.search, "Search", 220, false)
			})
		})
	}
	for _, i := range idx {
		o := opts[i]
		p.state.Options = append(p.state.Options, func(gtx C) D {
			mi := component.MenuItem(l.Mat, &p.clicks[i], o.Label)
			mi.Label.Color = l.C("--fg")
			if o.Value == c.value {
				mi.Label.Font.Weight = font.Bold
			}
			mi.HoverColor = l.C("--bg-hover")
			if o.Description != "" {
				mi.Hint = l.caption(o.Description, "--fg-muted")
			}
			return mi.Layout(gtx)
		})
	}
	if len(idx) == 0 {
		p.state.Options = append(p.state.Options, func(gtx C) D {
			return layout.UniformInset(8).Layout(gtx, l.label("Nothing matches.", "--fg-muted").Layout)
		})
	}
	gtx.Constraints.Min = image.Point{}
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(360))
	gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(320))
	ms := component.Menu(l.Mat, &p.state)
	ms.Inset = layout.Inset{Top: 4, Bottom: 4}
	ms.SurfaceStyle.ShadowStyle = component.ShadowStyle{}
	ms.SurfaceStyle.Fill = l.C("--bg-raised")
	return ms.Layout(gtx)
}
