package extviews

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

var refreshIcon = sync.OnceValue(func() *widget.Icon {
	ic, _ := widget.NewIcon(icons.NavigationRefresh)
	return ic
})

// Spec says which panel or tab view a Panel shows: the manifest's
// contributes.panels or contributes.tabViews entry (protocol.md).
type Spec struct {
	// Ext is the extension's id ("publisher.name").
	Ext string
	// View is the panel's or tab view's id.
	View string
	// Title is shown in the header.
	Title string
	// Kind is the declared view: "tree", "list", "table", "form", "chart" or
	// "webview" (manifest.Panel.View).
	Kind string
	// Key is the tab's key; "" for a sidebar panel.
	Key string
	// Data is the tab's saved data, passed to view/resolve.
	Data json.RawMessage
}

// Options configure a Panel.
type Options struct {
	// Invalidate asks the window for another frame; the Panel calls it from
	// goroutines when an answer arrived. Gio draws on demand, so without it
	// an answer would not show until the next input event.
	Invalidate func()
	// Location is the time zone for dates and times; nil is time.Local.
	Location *time.Location
}

// Panel is one declarative panel or tab view of an extension: a header with
// a Refresh button and, below it, the view the extension answers view/resolve
// with. It follows DeclarativeView.tsx and ExtensionPanel.tsx: it loads when
// first shown, shows "Loading…", an error with "Try again", or the view; a
// view/refresh from the extension (Refresh) loads it again, keeping what the
// user expanded in a tree and what they typed in an unchanged form.
//
// A Panel is used from the UI goroutine (Layout, Refresh, SetActive, Close);
// the Host is called from goroutines the Panel starts.
type Panel struct {
	host Host
	spec Spec
	opts Options

	ctx    context.Context
	cancel context.CancelFunc

	refresh widget.Clickable
	notice  widget.Clickable

	mu      sync.Mutex
	started bool
	active  bool
	loading bool
	seq     int
	loadCtx context.CancelFunc
	view    *View
	body    body
	err     string
	errBody body   // the error shown, with its button (its state must outlive frames)
	flash   string // an action that failed (the web UI shows a toast)

	// view/visible goes out from one goroutine at a time, newest state last:
	// separate goroutines could deliver "hidden" before "visible".
	visWant, visSent, visSending bool
}

// NewPanel makes a Panel; nothing is asked of the extension until it is
// first laid out.
func NewPanel(host Host, spec Spec, opts Options) *Panel {
	p := &Panel{host: host, spec: spec, opts: opts, active: true}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	return p
}

func (p *Panel) redraw() {
	if p.opts.Invalidate != nil {
		p.opts.Invalidate()
	}
}

func (p *Panel) isWebview() bool { return p.spec.Kind == "webview" }

// Close cancels what is in flight and tells the extension the view is hidden.
func (p *Panel) Close() {
	p.cancel()
	p.mu.Lock()
	started, active := p.started, p.active
	p.active = false
	p.mu.Unlock()
	if started && active && !p.isWebview() {
		p.setVisible(false)
	}
}

// SetActive says whether the panel is on screen (view/visible). A panel is
// active until told otherwise.
func (p *Panel) SetActive(active bool) {
	p.mu.Lock()
	changed := p.active != active
	p.active = active
	started := p.started
	p.mu.Unlock()
	if changed && started && !p.isWebview() {
		p.setVisible(active)
	}
}

// setVisible tells the extension the panel's visibility (view/visible)
// without blocking. Calls are sent in order by one goroutine, which sends
// only the latest state; a failure is not shown, as in the web UI.
func (p *Panel) setVisible(v bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.visWant = v
	if !p.visSending {
		p.visSending = true
		go p.sendVisible()
	}
}

func (p *Panel) sendVisible() {
	for {
		p.mu.Lock()
		if p.visWant == p.visSent {
			p.visSending = false
			p.mu.Unlock()
			return
		}
		v := p.visWant
		p.mu.Unlock()
		_ = p.host.SetViewVisible(p.spec.View, p.spec.Key, v)
		p.mu.Lock()
		p.visSent = v
		p.mu.Unlock()
	}
}

// Refresh loads the view again: the Refresh button, or the extension's
// view/refresh notification (protocol.md).
func (p *Panel) Refresh() {
	if p.isWebview() {
		return
	}
	p.load()
}

// load asks for the root view. Only the latest answer is applied.
func (p *Panel) load() {
	p.mu.Lock()
	p.seq++
	seq := p.seq
	if p.loadCtx != nil {
		p.loadCtx()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.loadCtx = cancel
	p.loading = true
	p.flash = ""
	p.mu.Unlock()
	go func() {
		v, err := p.host.ResolveView(ctx, p.spec.View, p.spec.Key, p.spec.Data, "")
		p.mu.Lock()
		defer p.mu.Unlock()
		if seq != p.seq || ctx.Err() != nil {
			return // a later load answers
		}
		p.loading = false
		if err != nil {
			p.err = err.Error()
			p.errBody = newErrorBody(p.err, p.Refresh)
		} else {
			p.err = ""
			p.setView(v)
		}
		p.redraw()
	}()
}

// callbacks binds a body's calls to the host. The calls block in goroutines
// of their own; a failed action or command is shown under the view.
func (p *Panel) callbacks() callbacks {
	return callbacks{
		invalidate: p.redraw,
		action: func(item, action string) {
			go p.report(p.host.ViewAction(p.ctx, p.spec.View, p.spec.Key, item, action))
		},
		command: func(c CommandRef) {
			go p.report(p.host.Execute(p.ctx, c.ID, c.Args))
		},
		resolve: func(parent string) (View, error) {
			return p.host.ResolveView(p.ctx, p.spec.View, p.spec.Key, p.spec.Data, parent)
		},
		submit: func(values map[string]any) (FormResult, error) {
			return p.host.SubmitForm(p.ctx, p.spec.View, p.spec.Key, values)
		},
		accepted: p.load,
	}
}

func (p *Panel) report(err error) {
	if err == nil || p.ctx.Err() != nil {
		return
	}
	p.mu.Lock()
	p.flash = err.Error()
	p.mu.Unlock()
	p.redraw()
}

// setView builds the widget for an answer. The caller holds p.mu.
func (p *Panel) setView(v View) {
	cb := p.callbacks()
	loc := p.opts.Location
	compact := p.spec.Key == ""
	prev := p.body
	p.view = &v
	switch {
	case v.Kind == "message":
		p.body = newMessage(v, cb)
	case v.Kind != p.spec.Kind:
		// The host already turns a mismatch into a message; a kind this
		// package doesn't know is said, like DeclarativeView.tsx does.
		p.body = newUnknown(v.Kind)
	case v.Kind == "tree":
		old, _ := prev.(*treeView)
		p.body = newTree(v, cb, old)
	case v.Kind == "list":
		p.body = newList(v, cb)
	case v.Kind == "table" && v.Table != nil:
		p.body = newTable(v, cb, loc)
	case v.Kind == "form" && v.Form != nil:
		// The same form again (a refresh that changed nothing) keeps what was typed.
		if old, ok := prev.(*formView); ok && old.form != nil && reflect.DeepEqual(old.form, v.Form) {
			return
		}
		p.body = newForm(v, cb)
	case v.Kind == "chart" && v.Chart != nil:
		p.body = newChart(v, compact, loc)
	default:
		p.body = newUnknown(v.Kind)
	}
}

// Layout draws the panel.
func (p *Panel) Layout(gtx C, l *Look) D {
	p.mu.Lock()
	first := !p.started
	p.started = true
	active := p.active
	p.mu.Unlock()
	if first && !p.isWebview() {
		if active {
			p.setVisible(true)
		}
		p.load()
	}
	for p.refresh.Clicked(gtx) {
		p.mu.Lock()
		busy := p.loading
		p.mu.Unlock()
		if !busy {
			p.Refresh()
		}
	}
	for p.notice.Clicked(gtx) {
		p.mu.Lock()
		p.flash = ""
		p.mu.Unlock()
	}
	p.mu.Lock()
	b, errText, errBody, loading, flash := p.body, p.err, p.errBody, p.loading, p.flash
	p.mu.Unlock()
	switch {
	case p.isWebview():
		b = newWebviewPlaceholder(p.spec.Ext, p.spec.View)
	case errText != "":
		b = errBody
	case b == nil && loading:
		b = &notice{text: "Loading…", col: "--fg-muted"}
	case b == nil:
		b = &notice{}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return p.header(gtx, l, loading) }),
		layout.Flexed(1, func(gtx C) D { return b.Layout(gtx, l) }),
		layout.Rigid(func(gtx C) D {
			if flash == "" {
				return D{}
			}
			// A click dismisses it.
			return p.notice.Layout(gtx, func(gtx C) D { return banner(gtx, l, "--danger", flash) })
		}),
	)
}

func (p *Panel) header(gtx C, l *Look, loading bool) D {
	ic := refreshIcon()
	return layout.Inset{Left: 12, Right: 4, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				lb := l.label(p.spec.Title, "--fg-muted")
				lb.Font.Weight = 700
				lb.MaxLines = 1
				return lb.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				if p.isWebview() {
					return D{}
				}
				b := material.IconButton(l.Mat, &p.refresh, ic, "Refresh")
				b.Size, b.Inset = 16, layout.UniformInset(6)
				b.Background = l.C("--bg-raised")
				b.Color = l.C("--fg")
				if loading {
					b.Color = l.C("--fg-faint")
				}
				return b.Layout(gtx)
			}),
		)
	})
}
