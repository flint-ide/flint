package extviews

import (
	"fmt"

	"gioui.org/layout"
	"gioui.org/widget"
)

// notice is a centred text with buttons: a message view (its buttons send
// view/action with item ""), an error with "Try again", or a placeholder.
type notice struct {
	text    string
	col     string // theme variable of the text; "--fg" when empty
	muted   string // a second, smaller line (the placeholder's TODO)
	buttons []noticeButton
}

type noticeButton struct {
	label string
	click widget.Clickable
	do    func()
}

func (n *notice) Layout(gtx C, l *Look) D {
	for i := range n.buttons {
		for n.buttons[i].click.Clicked(gtx) {
			n.buttons[i].do()
		}
	}
	col := n.col
	if col == "" {
		col = "--fg"
	}
	return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
		kids := []layout.FlexChild{layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 10}.Layout(gtx, l.label(n.text, col).Layout)
		})}
		if n.muted != "" {
			kids = append(kids, layout.Rigid(func(gtx C) D {
				return layout.Inset{Bottom: 10}.Layout(gtx, l.caption(n.muted, "--fg-muted").Layout)
			}))
		}
		for i := range n.buttons {
			b := &n.buttons[i]
			kids = append(kids, layout.Rigid(func(gtx C) D {
				return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
					return layout.W.Layout(gtx, l.button(&b.click, b.label).Layout)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}

// newMessage draws a message view: its text and its buttons.
func newMessage(v View, cb callbacks) body {
	n := &notice{text: v.Text}
	for _, a := range v.Actions {
		n.buttons = append(n.buttons, noticeButton{label: a.Label, do: func() { cb.action("", a.ID) }})
	}
	return n
}

// newUnknown is what an unknown view kind shows (DeclarativeView.tsx).
func newUnknown(kind string) body {
	return &notice{text: fmt.Sprintf("This Flint can't draw a “%s” view.", kind), col: "--fg-muted"}
}

// newWebviewPlaceholder stands in for a webview panel or tab. Gio has no
// webview on Linux (spikes/gio/platform/REPORT.md, "Webview"), and
// protocol.md's webviews are HTML pages in a sandboxed frame.
//
// TODO: decide how webview extensions work in the native UI (a contract
// change to declarative views, or a platform webview where one exists).
func newWebviewPlaceholder(ext, view string) body {
	return &notice{
		text:  fmt.Sprintf("%s: the view %q is a webview.", ext, view),
		muted: "TODO: the native UI can't draw webviews yet (Gio has no webview on Linux).",
		col:   "--fg",
	}
}

// newErrorBody shows why a view couldn't be loaded, with a retry button.
func newErrorBody(err string, retry func()) body {
	return &notice{text: err, col: "--danger", buttons: []noticeButton{{label: "Try again", do: retry}}}
}
