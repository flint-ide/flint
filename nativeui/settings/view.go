package settings

import (
	"image"
	"image/color"
	"runtime"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The Settings tab (components/settings/SettingsView.tsx, fields.tsx): the
// pages on the left, the chosen page on the right. Every change applies and
// saves right away (Area.update).

type (
	C = layout.Context
	D = layout.Dimensions
)

// page is one entry of the nav (SECTIONS in SettingsView.tsx).
type page struct {
	id, label string
	order     int
}

// isMac is where the window runs; the pages and texts that differ by
// platform follow it, as the web UI's isMac() does.
var isMac = runtime.GOOS == "darwin"

// pages are Flint's own pages (SECTIONS). Windows (150) is added while Go
// says it applies, and other areas add theirs (AddPage): allPages.
func pages() []page {
	ps := []page{
		{"appearance", "Appearance", 10},
		{"editor", "Editor", 20},
		{"terminal", "Terminal", 30},
		{"machines", "Machines", 35},
		{"accounts", "Accounts", 40},
		{"agents", "Agents", 50},
		{"agentContext", "Agent Context", 60},
		{"usage", "Usage", 70},
		{"editorAi", "AI in the Editor", 80},
		{"lsp", "Language Servers", 90},
		{"debugger", "Debugger", 95},
	}
	if !isMac { // only Linux has something to set here (WatchSection)
		ps = append(ps, page{"watch", "File Watching", 100})
	}
	return append(ps, page{"ci", "CI", 120}, page{"keymap", "Keymap", 140}, page{"import", "Import", 160})
}

// view is the Settings tab's content.
type view struct {
	a       *Area
	k       *controls.Kit
	section string
	active  bool
	list    widget.List
	nav     map[string]*controls.Button
	state   map[string]any // the controls' state by id, kept between frames
	blocker int            // the import dialog's scrim
	keymap  keymapState
	notify  notifyState
}

func newView(a *Area) *view {
	v := &view{a: a, k: controls.NewKit(a.s.Theme, a.s.UIShaper), section: "appearance",
		nav: map[string]*controls.Button{}, state: map[string]any{}}
	v.list.Axis = layout.Vertical
	return v
}

// get is the state of the control with this id (made on first use).
func get[T any](v *view, id string) *T {
	if x, ok := v.state[id].(*T); ok {
		return x
	}
	t := new(T)
	v.state[id] = t
	return t
}

// show makes id the page shown.
func (v *view) show(id string) {
	for _, p := range v.allPages() {
		if p.id == id {
			if v.section != id {
				v.leavePage()
			}
			v.section = id
			v.list.Position = layout.Position{}
			v.enterPage()
			v.a.s.Invalidate() // the nav was drawn before the click
			return
		}
	}
}

// Page is the page shown.
func (v *view) Page() string { return v.section }

// SetActive is told when the tab is shown or hidden (shell.Activator).
func (v *view) SetActive(on bool) {
	v.active = on
	if on {
		v.enterPage()
	} else {
		v.stopRecording()
	}
}

// enterPage does what a page does when it opens (the web UI's effects).
func (v *view) enterPage() {
	switch v.section {
	case "appearance":
		v.a.loadThemes()
	case "accounts":
		v.a.loadAccounts()
	case "agents":
		v.a.loadNotificationStatus()
		v.sectionsShown("agents")
	case "machines":
		v.a.loadMachines()
	case "editorAi":
		v.a.loadAPIKey()
	case "lsp":
		v.a.loadLanguages()
	case "debugger":
		v.a.loadDebugTools()
	case "windows":
		v.a.loadUnconfined()
	default:
		if p := v.contributedPage(v.section); p != nil && p.Shown != nil {
			p.Shown()
		}
	}
}

func (v *view) leavePage() { v.stopRecording() }

// Layout draws the tab.
func (v *view) Layout(gtx C) D {
	size := gtx.Constraints.Max
	shell.FillMax(gtx, v.c("--bg-editor"))
	v.record(gtx, size)
	layout.Flex{}.Layout(gtx,
		layout.Rigid(v.layoutNav),
		layout.Flexed(1, v.layoutBody),
	)
	if v.a.imp.open {
		v.layoutImportDialog(gtx, size)
	}
	return D{Size: size}
}

func (v *view) c(name string) color.NRGBA { return v.a.s.Color(name) }

func (v *view) layoutNav(gtx C) D {
	w := gtx.Dp(170)
	gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
	shell.FillMax(gtx, v.c("--bg-sidebar"))
	shell.Fill(gtx, v.c("--border"), image.Rect(w-gtx.Dp(1), 0, w, gtx.Constraints.Max.Y))
	ps := v.allPages()
	children := make([]layout.FlexChild, 0, len(ps))
	for _, p := range ps {
		b := v.nav[p.id]
		if b == nil {
			b = new(controls.Button)
			v.nav[p.id] = b
		}
		children = append(children, layout.Rigid(func(gtx C) D {
			variant := controls.Ghost
			if p.id == v.section {
				variant = controls.Tint
			}
			d := layout.Inset{Bottom: 2}.Layout(gtx, func(gtx C) D {
				return navButton(gtx, v.k, b, p.label, variant)
			})
			if b.Clicked() {
				v.show(p.id)
			}
			return d
		}))
	}
	return layout.Inset{Top: 16, Bottom: 16, Left: 8, Right: 9}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

// navButton is a nav entry: a small button as wide as the nav, its label
// at the start (.settings-nav-item).
func navButton(gtx C, k *controls.Kit, b *controls.Button, label string, variant controls.Variant) D {
	m := op.Record(gtx.Ops)
	d := b.Layout(gtx, k, controls.ButtonProps{Label: " ", Variant: variant, Size: controls.SM, Block: true})
	call := m.Stop()
	call.Add(gtx.Ops)
	defer op.Offset(image.Pt(gtx.Dp(12), (d.Size.Y-gtx.Sp(13)*4/3)/2)).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(d.Size.X-gtx.Dp(24), d.Size.Y)}
	col := k.C("--fg")
	if variant == controls.Tint {
		col = k.C("--accent")
	}
	k.Text(g, label, controls.TextStyle{Size: 13, Color: col, Weight: font.Medium})
	return d
}

func (v *view) layoutBody(gtx C) D {
	items := v.items()
	return material.List(v.a.s.Mat, &v.list).Layout(gtx, len(items), func(gtx C, i int) D {
		in := layout.Inset{Left: 28, Right: 28}
		if i == 0 {
			in.Top = 18
		}
		if i == len(items)-1 {
			in.Bottom = 40
		}
		return in.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(760))
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return items[i](gtx)
		})
	})
}

// items are the shown page's rows, the problem banner first.
func (v *view) items() []layout.Widget {
	var out []layout.Widget
	if p := v.a.problem; p != nil {
		out = append(out, v.problemBanner(notAppliedText(p)))
	}
	switch v.section {
	case "appearance":
		out = append(out, v.appearancePage()...)
	case "editor":
		out = append(out, v.editorPage()...)
	case "terminal":
		out = append(out, v.terminalPage()...)
	case "accounts":
		out = append(out, v.accountsPage()...)
	case "agents":
		out = append(out, v.agentsPage()...)
	case "agentContext":
		out = append(out, v.agentContextPage()...)
	case "usage":
		out = append(out, v.usagePage()...)
	case "watch":
		out = append(out, v.watchPage()...)
	case "ci":
		out = append(out, v.ciPage()...)
	case "keymap":
		out = append(out, v.keymapPage()...)
	case "import":
		out = append(out, v.importPage()...)
	case "machines":
		out = append(out, v.machinesPage()...)
	case "editorAi":
		out = append(out, v.editorAiPage()...)
	case "lsp":
		out = append(out, v.lspPage()...)
	case "debugger":
		out = append(out, v.debuggerPage()...)
	case "windows":
		if v.a.unconfined != nil && v.a.unconfined.Applies {
			out = append(out, v.windowsPage()...)
		}
	default:
		if p := v.contributedPage(v.section); p != nil && p.Rows != nil {
			out = append(out, p.Rows(&Form{v: v, page: p.ID})...)
		}
	}
	return out
}

// ---- text ----

func (v *view) h2(title string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Bottom: 14}.Layout(gtx, func(gtx C) D {
			return v.k.Text(gtx, title, controls.TextStyle{Size: 16, Weight: font.SemiBold})
		})
	}
}

func (v *view) h3(title string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 22, Bottom: 8}.Layout(gtx, func(gtx C) D {
			return v.k.Text(gtx, title, controls.TextStyle{Size: 13, Weight: font.SemiBold})
		})
	}
}

// note is a muted paragraph (.settings-note).
func (v *view) note(text string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
			return v.k.Text(gtx, text, controls.TextStyle{Size: 12, Color: v.c("--fg-muted"), Wrap: true})
		})
	}
}

func (v *view) muted(text string) layout.Widget {
	return func(gtx C) D {
		return v.k.Text(gtx, text, controls.TextStyle{Size: 12, Color: v.c("--fg-muted"), Wrap: true})
	}
}

func (v *view) errorText(text string) layout.Widget {
	return func(gtx C) D {
		return v.k.Text(gtx, text, controls.TextStyle{Size: 12, Color: v.c("--danger"), Wrap: true})
	}
}

// ---- rows ----

// row is a labelled settings row with an optional hint under the label
// (Row in fields.tsx): the label 260 dp wide, the controls after it.
func (v *view) row(label, hint string, controls ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		m := op.Record(gtx.Ops)
		d := layout.Inset{Top: 9, Bottom: 9}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					w := gtx.Dp(260)
					gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
					return v.labelBlock(gtx, label, hint)
				}),
				layout.Rigid(layout.Spacer{Width: 20}.Layout),
				layout.Flexed(1, func(gtx C) D { return v.hbox(gtx, controls...) }),
			)
		})
		call := m.Stop()
		call.Add(gtx.Ops)
		shell.Fill(gtx, v.c("--border"), image.Rect(0, d.Size.Y-gtx.Dp(1), gtx.Constraints.Max.X, d.Size.Y))
		return D{Size: image.Pt(gtx.Constraints.Max.X, d.Size.Y)}
	}
}

func (v *view) labelBlock(gtx C, label, hint string) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return v.k.Text(gtx, label, controls.TextStyle{Size: 13, Wrap: true}) }),
		layout.Rigid(func(gtx C) D {
			if hint == "" {
				return D{}
			}
			return layout.Inset{Top: 2}.Layout(gtx, func(gtx C) D {
				return v.k.Text(gtx, hint, controls.TextStyle{Size: 11.5, Color: v.c("--fg-muted"), Wrap: true})
			})
		}),
	)
}

// hbox lays widgets out in a row, 8 dp apart, centred vertically.
func (v *view) hbox(gtx C, ws ...layout.Widget) D {
	children := make([]layout.FlexChild, 0, 2*len(ws))
	for i, w := range ws {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout))
		}
		children = append(children, layout.Rigid(w))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// vbox stacks widgets, 4 dp apart.
func vbox(gtx C, ws ...layout.Widget) D {
	children := make([]layout.FlexChild, 0, 2*len(ws))
	for i, w := range ws {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Height: 4}.Layout))
		}
		children = append(children, layout.Rigid(w))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// actions is a row of buttons (.settings-actions).
func (v *view) actions(ws ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 12, Bottom: 12}.Layout(gtx, func(gtx C) D { return v.hbox(gtx, ws...) })
	}
}

// width limits a widget to w dp.
func width(w unit.Dp, wd layout.Widget) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(w))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return wd(gtx)
	}
}

// ---- controls ----

func (v *view) button(id, label string, variant controls.Variant, disabled bool, onClick func()) layout.Widget {
	return func(gtx C) D {
		b := get[controls.Button](v, id)
		d := b.Layout(gtx, v.k, controls.ButtonProps{Label: label, Variant: variant, Size: controls.SM, Disabled: disabled})
		if b.Clicked() && !disabled && onClick != nil {
			onClick()
			v.a.s.Invalidate()
		}
		return d
	}
}

// toggle is a Switch showing on; set gets the new state.
func (v *view) toggle(id string, on, disabled bool, set func(bool)) layout.Widget {
	return func(gtx C) D {
		sw := get[controls.Switch](v, id)
		sw.On = on
		d := sw.Layout(gtx, v.k, controls.SwitchProps{Disabled: disabled})
		if sw.Changed() && !disabled {
			set(sw.On)
		}
		return d
	}
}

// checkbox is a Checkbox showing on; set gets the new state.
func (v *view) checkbox(id string, on, disabled bool, set func(bool)) layout.Widget {
	return func(gtx C) D {
		c := get[controls.Checkbox](v, id)
		c.Checked = on
		d := c.Layout(gtx, v.k, controls.CheckboxProps{Disabled: disabled})
		if c.Changed() && !disabled {
			set(c.Checked)
		}
		return d
	}
}

// selectField is a Select showing value; set gets the chosen one.
func (v *view) selectField(id, value string, options []controls.Option, disabled bool, set func(string)) layout.Widget {
	return func(gtx C) D {
		sel := get[controls.Select](v, id)
		sel.Value = value
		d := sel.Layout(gtx, v.k, controls.SelectProps{Options: options, Size: controls.SM, Disabled: disabled})
		if sel.Changed() && !disabled {
			set(sel.Value)
		}
		return d
	}
}

// switchRow is a row with a switch.
func (v *view) switchRow(id, label, hint string, on bool, set func(bool), extra ...layout.Widget) layout.Widget {
	return v.row(label, hint, append([]layout.Widget{v.toggle(id, on, false, set)}, extra...)...)
}

// numField is NumberField: a number input that saves valid values as you
// type and shows the saved one again when it loses the focus.
type numField struct {
	in      controls.Input
	value   float64
	init    bool
	focused bool
}

func jsNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func parseNum(s string, lo, hi float64) (float64, bool) {
	if strings.TrimSpace(s) == "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return n, err == nil && n >= lo && n <= hi
}

func (v *view) number(id string, value, lo, hi, step float64, suffix string, disabled bool, commit func(float64)) layout.Widget {
	return func(gtx C) D {
		f := get[numField](v, id)
		if !f.init || value != f.value {
			// The draft follows the value, unless it already says it.
			if n, ok := parseNum(f.in.Text(), lo, hi); !f.init || !ok || n != value {
				f.in.SetText(jsNum(value))
			}
			f.init, f.value = true, value
		}
		errText := ""
		if _, ok := parseNum(f.in.Text(), lo, hi); !ok {
			errText = jsNum(lo) + "–" + jsNum(hi)
		}
		d := width(200, func(gtx C) D {
			return f.in.Layout(gtx, v.k, controls.InputProps{Kind: controls.InputNumber, Size: controls.SM, Min: &lo, Max: &hi,
				Step: step, Suffix: suffix, Error: errText, Disabled: disabled})
		})(gtx)
		if f.in.Changed() && !disabled {
			if n, ok := parseNum(f.in.Text(), lo, hi); ok && n != value {
				commit(n)
			}
		}
		focused := f.in.Focused(gtx)
		if f.focused && !focused {
			f.in.SetText(jsNum(value))
		}
		f.focused = focused
		return d
	}
}

// textField is TextField: a text input that saves on Enter or when it loses
// the focus, if valid; check says why a draft is not ("" when it is).
type textField struct {
	in      controls.Input
	value   string
	init    bool
	focused bool
	err     string
}

func (v *view) text(id, value, placeholder string, check func(string) string, commit func(string)) layout.Widget {
	return func(gtx C) D {
		f := get[textField](v, id)
		if !f.init || value != f.value {
			f.in.SetText(value)
			f.init, f.value, f.err = true, value, ""
		}
		d := width(420, func(gtx C) D {
			return f.in.Layout(gtx, v.k, controls.InputProps{Size: controls.SM, Mono: true, Placeholder: placeholder, Error: f.err})
		})(gtx)
		draft := f.in.Text()
		if f.in.Changed() {
			f.err = check(draft)
		}
		doCommit := func() {
			draft := f.in.Text()
			if draft != value && check(draft) == "" {
				commit(draft)
			} else {
				f.in.SetText(value)
				f.err = ""
			}
		}
		if _, ok := f.in.Submitted(); ok {
			doCommit()
		}
		if f.in.Cancelled() {
			f.in.SetText(value)
			f.err = ""
		}
		focused := f.in.Focused(gtx)
		if f.focused && !focused {
			doCommit()
		}
		f.focused = focused
		return d
	}
}

// areaField is a multi-line field saved when it loses the focus, if parse
// finds nothing invalid (WatchSection, PricesField, the arguments of an
// agent). parse returns what to save and the message for invalid lines.
type areaField struct {
	ta      controls.TextArea
	value   string
	init    bool
	focused bool
	err     string
}

func (v *view) area(id, value, placeholder string, parse func(string) (save func(), errText string)) layout.Widget {
	return v.areaField(id, value, placeholder, false, parse)
}

func (v *view) areaField(id, value, placeholder string, disabled bool, parse func(string) (save func(), errText string)) layout.Widget {
	return func(gtx C) D {
		f := get[areaField](v, id)
		if !f.init || value != f.value {
			f.ta.SetText(value)
			f.init, f.value = true, value
			_, f.err = parse(value)
		}
		d := width(420, func(gtx C) D {
			return f.ta.Layout(gtx, v.k, controls.TextAreaProps{Size: controls.SM, Mono: true, Placeholder: placeholder, Error: f.err, Disabled: disabled})
		})(gtx)
		if f.ta.Changed() {
			_, f.err = parse(f.ta.Text())
		}
		focused := f.ta.Focused(gtx)
		if f.focused && !focused {
			if save, errText := parse(f.ta.Text()); errText == "" && f.ta.Text() != value && save != nil {
				save()
			}
		}
		f.focused = focused
		return d
	}
}

// problemBanner is SettingsProblemBanner: above the pages while
// settings.json on disk cannot be applied.
func (v *view) problemBanner(text string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Bottom: 16}.Layout(gtx, func(gtx C) D {
			return shell.Card(gtx, v.c("--bg-editor"), v.c("--danger"), func(gtx C) D {
				return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							return v.k.Text(gtx, text, controls.TextStyle{Size: 13, Wrap: true})
						}),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Rigid(v.button("problem.open", "Open settings.json", controls.Tint, false, v.a.openSettingsFile)),
					)
				})
			})
		})
	}
}

// restartNote is RestartNote: "Takes effect after restart" next to a value
// saved but read once.
func (v *view) restartNote(key string) layout.Widget {
	return func(gtx C) D {
		t := restartText(v.a.restart, key)
		if t == "" {
			return D{}
		}
		return v.k.Text(gtx, t, controls.TextStyle{Size: 12, Color: v.c("--fg-muted")})
	}
}

// block keeps pointer events from reaching what is under r (a modal's scrim).
func (v *view) block(gtx C, r image.Rectangle) {
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &v.blocker, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}); !ok {
			break
		}
	}
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &v.blocker)
}

// scrim is a modal's backdrop colour: c, mostly opaque.
func scrim(c color.NRGBA) color.NRGBA {
	c.A = 0xc0
	return c
}

func opPush(gtx C, off image.Point) op.TransformStack { return op.Offset(off).Push(gtx.Ops) }
