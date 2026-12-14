package extensions

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/internal/extensions/host"
	"flint/internal/extensions/index"
	"flint/internal/extensions/manifest"
	fext "flint/internal/features/extensions"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

type (
	// C and D are Gio's layout context and dimensions.
	C = layout.Context
	D = layout.Dimensions
)

// manageView is the Extensions tab's content: the pages on the left, the
// chosen one on the right, like the Settings tab.
type manageView struct {
	m       *manager
	k       *controls.Kit
	page    string
	list    widget.List
	state   map[string]any // controls by id, kept between frames
	form    sourceForm
	adding  bool
	formErr string
}

func newManageView(m *manager) *manageView {
	v := &manageView{m: m, k: controls.NewKit(m.a.s.Theme, m.a.s.UIShaper), page: MainPage, state: map[string]any{}}
	v.list.Axis = layout.Vertical
	return v
}

func get[T any](v *manageView, id string) *T {
	if x, ok := v.state[id].(*T); ok {
		return x
	}
	t := new(T)
	v.state[id] = t
	return t
}

type navPage struct{ id, label string }

// pages: Extensions, then a page per extension with settings (model.ts
// settingsPages).
func (v *manageView) pages() []navPage {
	out := []navPage{{MainPage, "Extensions"}}
	for _, i := range v.m.a.list {
		if contributes(i) && i.Settings != nil && len(i.Settings.Properties) > 0 {
			label := i.Settings.Title
			if label == "" {
				label = i.Name
			}
			out = append(out, navPage{"extension:" + i.ID, label})
		}
	}
	return out
}

func (v *manageView) show(page string) {
	if page != v.page {
		v.list.Position = layout.Position{}
	}
	v.page = page
	if page == MainPage {
		v.m.entered()
	}
	v.m.a.s.Invalidate()
}

// SetActive: shown again, the page loads again (the web UI's effects).
func (v *manageView) SetActive(on bool) {
	if on && v.page == MainPage {
		v.m.entered()
	}
}

// Dispose: the tab was closed.
func (v *manageView) Dispose() { v.m.isOpen = false }

func (v *manageView) c(name string) color.NRGBA { return v.m.a.s.Color(name) }

// Layout draws the tab.
func (v *manageView) Layout(gtx C) D {
	size := gtx.Constraints.Max
	shell.FillMax(gtx, v.c("--bg-editor"))
	ps := v.pages()
	if !slices.ContainsFunc(ps, func(p navPage) bool { return p.id == v.page }) {
		v.page = MainPage // the extension went
	}
	layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return v.nav(gtx, ps) }),
		layout.Flexed(1, v.body),
	)
	return D{Size: size}
}

func (v *manageView) nav(gtx C, ps []navPage) D {
	w := gtx.Dp(170)
	gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
	shell.FillMax(gtx, v.c("--bg-sidebar"))
	shell.Fill(gtx, v.c("--border"), image.Rect(w-gtx.Dp(1), 0, w, gtx.Constraints.Max.Y))
	children := make([]layout.FlexChild, 0, len(ps))
	for _, p := range ps {
		children = append(children, layout.Rigid(func(gtx C) D {
			b := get[controls.Button](v, "nav."+p.id)
			variant := controls.Ghost
			if p.id == v.page {
				variant = controls.Tint
			}
			d := layout.Inset{Bottom: 2}.Layout(gtx, func(gtx C) D {
				return b.Layout(gtx, v.k, controls.ButtonProps{Label: p.label, Variant: variant, Size: controls.SM, Block: true})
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

func (v *manageView) body(gtx C) D {
	var items []layout.Widget
	if v.page == MainPage {
		items = v.mainPage()
	} else {
		items = v.settingsPage(strings.TrimPrefix(v.page, "extension:"))
	}
	return material.List(v.m.a.s.Mat, &v.list).Layout(gtx, len(items), func(gtx C, i int) D {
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

// ---- text and rows ----

func (v *manageView) h2(t string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Bottom: 14}.Layout(gtx, func(gtx C) D {
			return v.k.Text(gtx, t, controls.TextStyle{Size: 16, Weight: font.SemiBold})
		})
	}
}

func (v *manageView) h3(t string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 22, Bottom: 8}.Layout(gtx, func(gtx C) D {
			return v.k.Text(gtx, t, controls.TextStyle{Size: 13, Weight: font.SemiBold})
		})
	}
}

func (v *manageView) note(t string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
			return v.k.Text(gtx, t, controls.TextStyle{Size: 12, Color: v.c("--fg-muted"), Wrap: true})
		})
	}
}

func (v *manageView) textIn(t, col string, size float32, mono bool) layout.Widget {
	return func(gtx C) D {
		return v.k.Text(gtx, t, controls.TextStyle{Size: unit.Sp(size), Color: v.c(col), Wrap: true, Mono: mono})
	}
}

func (v *manageView) errorText(t string) layout.Widget { return v.textIn(t, "--danger", 12, false) }

func (v *manageView) row(label, hint string, ws ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		m := op.Record(gtx.Ops)
		d := layout.Inset{Top: 9, Bottom: 9}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					w := gtx.Dp(260)
					gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
					return vbox(gtx, v.textIn(label, "--fg", 13, false), func(gtx C) D {
						if hint == "" {
							return D{}
						}
						return v.k.Text(gtx, hint, controls.TextStyle{Size: 11.5, Color: v.c("--fg-muted"), Wrap: true})
					})
				}),
				layout.Rigid(layout.Spacer{Width: 20}.Layout),
				layout.Flexed(1, func(gtx C) D { return v.vstack(gtx, ws...) }),
			)
		})
		call := m.Stop()
		call.Add(gtx.Ops)
		shell.Fill(gtx, v.c("--border"), image.Rect(0, d.Size.Y-gtx.Dp(1), gtx.Constraints.Max.X, d.Size.Y))
		return D{Size: image.Pt(gtx.Constraints.Max.X, d.Size.Y)}
	}
}

func (v *manageView) vstack(gtx C, ws ...layout.Widget) D { return vbox(gtx, ws...) }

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

func hbox(gtx C, ws ...layout.Widget) D {
	children := make([]layout.FlexChild, 0, 2*len(ws))
	for i, w := range ws {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout))
		}
		children = append(children, layout.Rigid(w))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func (v *manageView) actions(ws ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D { return hbox(gtx, ws...) })
	}
}

func (v *manageView) button(id, label string, variant controls.Variant, disabled bool, onClick func()) layout.Widget {
	return func(gtx C) D {
		b := get[controls.Button](v, id)
		d := b.Layout(gtx, v.k, controls.ButtonProps{Label: label, Variant: variant, Size: controls.SM, Disabled: disabled})
		if b.Clicked() && !disabled && onClick != nil {
			onClick()
			v.m.a.s.Invalidate()
		}
		return d
	}
}

func (v *manageView) check(id, label string, on, disabled bool, set func(bool)) layout.Widget {
	return func(gtx C) D {
		cb := get[controls.Checkbox](v, id)
		cb.Checked = on
		d := cb.Layout(gtx, v.k, controls.CheckboxProps{Label: label, Disabled: disabled})
		if cb.Changed() && !disabled {
			set(cb.Checked)
		}
		return d
	}
}

func (v *manageView) badge(text string, tone string) layout.Widget {
	return func(gtx C) D {
		c := controls.BadgeGrey
		switch tone {
		case "ok":
			c = controls.BadgeGreen
		case "bad":
			c = controls.BadgeRed
		}
		return new(controls.Badge).Layout(gtx, v.k, controls.BadgeProps{Text: text, Color: c})
	}
}

// card is an .extension-card: a bordered box with rows inside.
func (v *manageView) card(ws ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
			return shell.Card(gtx, v.c("--bg-raised"), v.c("--border"), func(gtx C) D {
				return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return vbox(gtx, ws...)
				})
			})
		})
	}
}

// head is a card's first line: name, muted facts, then a badge.
func (v *manageView) head(name string, facts []string, badges ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		ws := []layout.Widget{func(gtx C) D { return v.k.Text(gtx, name, controls.TextStyle{Size: 13, Weight: font.SemiBold}) }}
		for _, f := range facts {
			if f != "" {
				ws = append(ws, func(gtx C) D { return v.k.Text(gtx, f, controls.TextStyle{Size: 12, Color: v.c("--fg-muted")}) })
			}
		}
		return hbox(gtx, append(ws, badges...)...)
	}
}

// fact is a "dt: dd" line of a card (.extension-facts).
func (v *manageView) fact(label string, lines ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				w := gtx.Dp(130)
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
				return v.k.Text(gtx, label, controls.TextStyle{Size: 12, Color: v.c("--fg-muted")})
			}),
			layout.Flexed(1, func(gtx C) D { return vbox(gtx, lines...) }),
		)
	}
}

// textField is a text input saved on Enter or when it loses the focus, if
// valid (fields.tsx TextField).
type textField struct {
	in      controls.Input
	value   string
	init    bool
	focused bool
	err     string
}

func (v *manageView) text(id, value, placeholder string, check func(string) string, commit func(string)) layout.Widget {
	return func(gtx C) D {
		f := get[textField](v, id)
		if !f.init || value != f.value {
			f.in.SetText(value)
			f.init, f.value, f.err = true, value, ""
		}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		d := f.in.Layout(gtx, v.k, controls.InputProps{Size: controls.SM, Mono: true, Placeholder: placeholder, Error: f.err})
		if f.in.Changed() {
			f.err = check(f.in.Text())
		}
		doCommit := func() {
			draft := f.in.Text()
			if draft != value && check(draft) == "" {
				commit(draft)
			} else if check(draft) != "" {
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

// draft is a plain input whose text the caller reads (the Add Source form).
func (v *manageView) draft(id, placeholder string, value *string) layout.Widget {
	return func(gtx C) D {
		in := get[controls.Input](v, id)
		if in.Text() != *value {
			in.SetText(*value)
		}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		d := in.Layout(gtx, v.k, controls.InputProps{Size: controls.SM, Placeholder: placeholder})
		if in.Changed() {
			*value = in.Text()
			v.formErr = ""
		}
		return d
	}
}

// ---- Settings ▸ Extensions ----

func (v *manageView) mainPage() []layout.Widget {
	a := v.m.a
	s := a.settings
	out := []layout.Widget{
		v.h2("Extensions"),
		v.note("Extensions add color themes, or are programs that add commands, panels, settings, status bar items and agent tools. Flint draws everything they show and checks every request against the permissions they declare. A program that declares a sandbox is confined by the operating system to the files and network access shown on its card; one that doesn't runs with your user's permissions. Install only ones you trust. One starts when you first use it and stops after five idle minutes. A theme-only extension has no program and runs no code."),
		v.row("Only run sandboxed extensions", "Extensions whose program would run unconfined (no sandbox declared, or none on this system) stay installed but are not started.",
			v.check("requireSandbox", "", s.RequireSandbox, false, func(on bool) {
				a.updateSettings(func(s fext.Settings) fext.Settings { s.RequireSandbox = on; return s })
			})),
		v.actions(
			v.button("installFolder", "Install from Folder…", controls.Plain, false, a.InstallFromFolder),
			v.button("reload", "Reload Installed", controls.Plain, false, func() { a.load(true, nil) }),
		),
	}
	out = append(out, v.indexSection()...)
	out = append(out, v.catalogSection()...)
	out = append(out, v.sourcesSection()...)
	out = append(out, v.h3("Installed"))
	if a.loaded && len(a.list) == 0 {
		out = append(out, v.note("No extensions installed."))
	}
	for _, i := range a.list {
		out = append(out, v.extensionCard(i))
	}
	return out
}

func (v *manageView) extensionCard(info host.Info) layout.Widget {
	a, m := v.m.a, v.m
	s := a.settings
	id := info.ID
	enabled := enabledIn(s, id)
	broken := info.State == "invalid"
	tone := "none"
	switch info.State {
	case "running":
		tone = "ok"
	case "invalid", "crashed", "failed":
		tone = "bad"
	}
	var newer string
	if m.index.status != nil {
		newer = availableUpdates(m.index.status.Entries, []host.Info{info})[id]
	}
	updating := slices.Contains(m.index.busy, id)
	origin := ""
	if n := m.sources.origins[id]; n != "" {
		origin = "From " + n
	}
	facts := []string{info.Version, "", id, origin}
	if info.Publisher != "" {
		facts[1] = "by " + info.Publisher
	}
	ws := []layout.Widget{
		func(gtx C) D {
			return hbox(gtx, v.check("enabled."+id, "", enabled, broken, func(on bool) { m.setFlag(false, id, on) }),
				v.head(info.Name, facts, v.badge(stateLabel(info.State), tone)))
		},
	}
	if info.Description != "" {
		ws = append(ws, v.textIn(info.Description, "--fg", 12.5, false))
	}
	if info.Error != "" {
		ws = append(ws, v.errorText(info.Error))
	}
	for _, w := range append(slices.Clone(info.Warnings), a.conflicts[id]...) {
		ws = append(ws, v.textIn(w, "--fg-muted", 12, false))
	}
	if !broken {
		ws = append(ws, v.facts(info)...)
	}
	var btns []layout.Widget
	if newer != "" {
		label := "Update to " + newer + "…"
		if updating {
			label = "Downloading…"
		}
		btns = append(btns, v.button("update."+id, label, controls.Plain, updating, func() { m.installFromIndex(id) }))
	}
	_, logShown := m.logs[id]
	if logShown {
		btns = append(btns, v.button("log."+id, "Hide Log", controls.Plain, false, func() { delete(m.logs, id) }),
			v.button("relog."+id, "Refresh Log", controls.Plain, false, func() { m.showLog(id) }))
	} else {
		btns = append(btns, v.button("log."+id, "Show Log", controls.Plain, false, func() { m.showLog(id) }))
	}
	if info.State == "failed" || info.State == "crashed" {
		btns = append(btns, v.button("restart."+id, "Restart", controls.Plain, false, func() { a.restart(id) }))
	}
	btns = append(btns, v.button("uninstall."+id, "Uninstall…", controls.Danger, false, func() { a.uninstall(id) }))
	ws = append(ws, v.actions(btns...))
	if logShown {
		ws = append(ws, v.textIn(m.logs[id], "--fg", 11.5, true))
	}
	return v.card(ws...)
}

// facts are the card's dl.extension-facts.
func (v *manageView) facts(info host.Info) []layout.Widget {
	a, m := v.m.a, v.m
	s := a.settings
	muted := func(t string) layout.Widget { return v.textIn(t, "--fg-muted", 12, false) }
	plain := func(t string) layout.Widget { return v.textIn(t, "--fg", 12, false) }
	var out []layout.Widget
	if info.Program != "" {
		t := info.Program + " in " + info.Dir
		if info.RunsAtStartup {
			t += " (starts with Flint)"
		}
		out = append(out, v.fact("Program", plain(t)))
	} else {
		out = append(out, v.fact("Program", plain("None: it only adds data and runs no code ("+info.Dir+")")))
	}
	if len(info.Themes) > 0 {
		var names []string
		for _, t := range info.Themes {
			names = append(names, t.Label)
		}
		// Choosing one is Settings ▸ Appearance (the settings area).
		out = append(out, v.fact("Color themes", plain(strings.Join(names, ", "))))
	}
	if len(info.Languages) > 0 {
		var ls []layout.Widget
		for _, l := range info.Languages {
			ls = append(ls, plain(l.Label+" ("+strings.Join(append(slices.Clone(l.Extensions), l.Filenames...), ", ")+")"))
			if l.Server != nil {
				ls = append(ls, muted("Language server: "+candidates(l.Server.Candidates)+" (in trusted folders)"))
			}
		}
		out = append(out, v.fact("Languages", ls...))
	}
	if len(info.Debuggers) > 0 {
		var ls []layout.Widget
		for _, d := range info.Debuggers {
			ls = append(ls, plain(d.Label+" (for "+strings.Join(d.Languages, ", ")+" files)"))
			if d.Adapter != nil {
				t := "Runs the first one installed: " + candidates(d.Adapter.Candidates) + " (in trusted folders)"
				if d.Adapter.Install != "" {
					t += " · install with " + d.Adapter.Install
				}
				ls = append(ls, muted(t))
			}
		}
		out = append(out, v.fact("Debuggers", ls...))
	}
	if len(info.TestRunners) > 0 {
		var ls []layout.Widget
		for _, r := range info.TestRunners {
			ls = append(ls, plain(r.Label+" (for "+strings.Join(r.Languages, ", ")+" files)"),
				muted("Runs: "+strings.Join(r.Command, " ")+" (in trusted folders)"))
		}
		out = append(out, v.fact("Test runners", ls...))
	}
	if len(info.DecorationSets) > 0 {
		var ls []layout.Widget
		for _, set := range info.DecorationSets {
			t := set.Title + " (in " + set.Files + " files"
			if set.UnsavedText {
				t += "; sees their text as you type, unsaved edits included"
			}
			ls = append(ls, v.check("set."+set.ID, t+")", setEnabled(s, set.ID, set.Default), false,
				func(on bool) { m.setDecorationSet(set.ID, on, set.Default) }))
		}
		ls = append(ls, muted("It starts when a matching file in a trusted folder is opened, and keeps running while one is open."))
		out = append(out, v.fact("Editor decorations", ls...))
	}
	var perms []layout.Widget
	for _, p := range info.PermissionTexts {
		perms = append(perms, plain(p))
	}
	if len(perms) == 0 {
		perms = []layout.Widget{plain("None")}
	}
	out = append(out, v.fact("Permissions", perms...))
	if info.Program != "" && info.Sandbox.Summary != "" {
		col := "--fg"
		if info.Sandbox.State != "sandboxed" {
			col = "--warn"
		}
		ls := []layout.Widget{v.textIn(info.Sandbox.Summary, col, 12, false)}
		for _, d := range info.Sandbox.Details {
			ls = append(ls, muted(d))
		}
		out = append(out, v.fact("Sandbox", ls...))
	}
	if len(info.AgentTools) > 0 {
		id := info.ID
		ls := []layout.Widget{v.check("tools."+id, "Offer to agents (in trusted folders, when Settings ▸ Agent Context is on)",
			toolsOffered(s, id), false, func(on bool) { m.setFlag(true, id, on) })}
		for _, t := range info.AgentTools {
			name := t.AgentName
			if name == "" {
				name = t.Name
			}
			what := "Read-only. "
			if t.Acts {
				what = "Acts (Flint asks you before each call). "
			}
			ls = append(ls, muted(name+" "+what+t.Description))
		}
		out = append(out, v.fact("Agent tools", ls...))
	}
	return out
}

func candidates(cs [][]string) string {
	var out []string
	for _, c := range cs {
		out = append(out, strings.Join(c, " "))
	}
	return strings.Join(out, " | ")
}

// ---- Extension index (IndexSection.tsx) ----

func (v *manageView) indexSection() []layout.Widget {
	a, m := v.m.a, v.m
	s := a.settings
	st := m.index.status
	addr := s.IndexURL
	if st != nil {
		addr = st.URL
	} else if addr == "" {
		addr = index.DefaultURL
	}
	out := []layout.Widget{
		v.h3("Extension index"),
		v.note("Prebuilt extensions from one signed index, " + addr + ". Flint downloads it only when you click a button here, checks its signature before showing anything, checks each download against it, and asks you to confirm every install and update."),
	}
	if st != nil && !st.Configured {
		t := "No public key is configured for this index, so nothing is downloaded."
		if st.Official {
			t = "The official index is not configured yet: this build of Flint has no public key for it, so nothing is downloaded. A maintainer sets it up by generating a key pair with flint-extindex keygen, storing the secret key as the signing secret of flint-ide/extensions and building the public key into Flint. Until then, use the repository below or Install from Folder…."
		}
		out = append(out, v.note(t+" To use an index of your own, set its address and public key below."))
	}
	label := "Browse Extensions"
	switch {
	case m.index.loading:
		label = "Downloading…"
	case st != nil && st.Fetched:
		label = "Check for Updates"
	}
	var stamp []string
	if st != nil && st.Fetched {
		if w := when(st.FetchedAt); w != "" {
			stamp = append(stamp, "Downloaded "+w)
		}
		if w := when(st.GeneratedAt); w != "" {
			stamp = append(stamp, "built "+w)
		}
	}
	out = append(out, v.actions(
		v.button("index.fetch", label, controls.Plain, m.index.loading || st == nil || !st.Configured, func() { m.fetchIndex(nil) }),
		v.textIn(strings.Join(stamp, ", "), "--fg-muted", 12, false),
	))
	if m.index.err != "" {
		out = append(out, v.errorText(sentence(m.index.err)))
	}
	if st != nil && st.Fetched && len(st.Entries) == 0 {
		out = append(out, v.note("The index lists no extensions."))
	}
	if st != nil {
		have := versions(a.list)
		for _, e := range st.Entries {
			out = append(out, v.indexCard(e, have))
		}
	}
	out = append(out,
		v.row("Index address", "The index.json Flint downloads; its signature is at the same address plus .sig. Empty: "+index.DefaultURL,
			v.text("index.url", s.IndexURL, "", func(t string) string {
				if validIndexURL(strings.TrimSpace(t)) {
					return ""
				}
				return "Not an address Flint accepts"
			}, func(t string) {
				a.updateSettings(func(s fext.Settings) fext.Settings { s.IndexURL = strings.TrimSpace(t); return s })
			})),
		v.row("Index public key", "The Ed25519 public key (base64) the index must be signed with, for an index of your own. Empty: the key built into Flint.",
			v.text("index.key", s.IndexPublicKey, "", func(t string) string {
				if validIndexKey(strings.TrimSpace(t)) {
					return ""
				}
				return "Not a base64 Ed25519 key"
			}, func(t string) {
				a.updateSettings(func(s fext.Settings) fext.Settings { s.IndexPublicKey = strings.TrimSpace(t); return s })
			})),
	)
	return out
}

func (v *manageView) indexCard(e fext.IndexEntry, have map[string]string) layout.Widget {
	a, m := v.m.a, v.m
	status, inst := rowStatus(e.ID, e.Version, e.Error, have)
	busy := slices.Contains(m.index.busy, e.ID)
	pub := ""
	if e.Publisher != "" {
		pub = "by " + e.Publisher
	}
	ws := []layout.Widget{v.head(e.Name, []string{e.Version, pub, e.ID, kindLabel(e.Kind), formatSize(e.Size)},
		v.badge(statusLabel(status, inst, true), toneOf(status)))}
	if e.Description != "" {
		ws = append(ws, v.textIn(e.Description, "--fg", 12.5, false))
	}
	if e.Error != "" {
		ws = append(ws, v.errorText(sentence(e.Error)))
	}
	if e.Kind == "program" {
		t := "Permissions: none"
		if len(e.PermissionTexts) > 0 {
			t = "Permissions: " + strings.Join(e.PermissionTexts, "; ")
		}
		if len(e.AgentTools) > 0 {
			var names []string
			for _, tool := range e.AgentTools {
				n := tool.Name
				if tool.Acts {
					n += " (acts)"
				}
				names = append(names, n)
			}
			t += ". Agent tools: " + strings.Join(names, ", ")
		}
		ws = append(ws, v.textIn(t, "--fg-muted", 12, false))
	}
	var btns []layout.Widget
	if status == Available || status == Update {
		label := "Install…"
		if status == Update {
			label = "Update to " + e.Version + "…"
		}
		if busy {
			label = "Downloading…"
		}
		btns = append(btns, v.button("index.install."+e.ID, label, controls.Plain, busy, func() { m.installFromIndex(e.ID) }))
	}
	if status == Installed || status == Update || status == Newer {
		btns = append(btns, v.button("index.uninstall."+e.ID, "Uninstall…", controls.Danger, busy, func() { a.uninstall(e.ID) }))
	}
	if len(btns) > 0 {
		ws = append(ws, v.actions(btns...))
	}
	return v.card(ws...)
}

func toneOf(s rowState) string {
	switch s {
	case Installed:
		return "ok"
	case Broken:
		return "bad"
	}
	return "none"
}

// ---- Repository (CatalogSection.tsx) ----

func (v *manageView) catalogSection() []layout.Widget {
	a, m := v.m.a, v.m
	l := m.catalog.listing
	src, rev := "flint-ide/extensions", ""
	if l != nil {
		src = l.Source
		if l.Revision != "" {
			rev = " (" + l.Revision + ")"
		}
	}
	label := "Refresh Repository"
	if m.catalog.loading {
		label = "Fetching…"
	}
	out := []layout.Widget{
		v.h3("Repository"),
		v.note("Extensions from " + src + rev + ", read with git and your own credentials. Programs are built with Go on this machine before Flint asks you to confirm the install."),
		v.actions(v.button("catalog.refresh", label, controls.Plain, m.catalog.loading, func() { m.loadCatalog(true) })),
	}
	if m.catalog.err != "" {
		out = append(out, v.errorText(sentence(m.catalog.err)))
	}
	if m.catalog.loading && l == nil {
		out = append(out, v.note("Fetching the extensions repository…"))
	}
	if l == nil {
		return out
	}
	if len(l.Entries) == 0 {
		out = append(out, v.note("The repository has no extensions."))
	}
	have := versions(a.list)
	for _, e := range l.Entries {
		status, inst := rowStatus(e.ID, e.Version, e.Error, have)
		busy := slices.Contains(m.catalog.busy, e.Folder)
		kind := "Data only"
		switch {
		case e.Program:
			kind = "Program"
		case e.Themes > 0:
			kind = fmt.Sprintf("%d color theme", e.Themes)
			if e.Themes != 1 {
				kind += "s"
			}
		}
		pub := ""
		if e.Publisher != "" {
			pub = "by " + e.Publisher
		}
		ws := []layout.Widget{v.head(e.Name, []string{e.Version, pub, kind}, v.badge(statusLabel(status, inst, false), toneOf(status)))}
		if e.Description != "" {
			ws = append(ws, v.textIn(e.Description, "--fg", 12.5, false))
		}
		if e.Error != "" {
			ws = append(ws, v.errorText(e.Error))
		}
		if len(e.Permissions) > 0 {
			ws = append(ws, v.textIn("Permissions: "+strings.Join(e.Permissions, ", "), "--fg-muted", 12, false))
		}
		var btns []layout.Widget
		if status == Available || status == Update {
			label := "Install…"
			switch {
			case busy && e.Program:
				label = "Building…"
			case busy:
				label = "Installing…"
			case status == Update:
				label = "Update…"
			}
			folder := e.Folder
			btns = append(btns, v.button("catalog.install."+folder, label, controls.Plain, busy, func() { m.installFromCatalog(folder) }))
		}
		if status == Installed || status == Update || status == Newer {
			id := e.ID
			btns = append(btns, v.button("catalog.uninstall."+e.Folder, "Uninstall…", controls.Danger, busy, func() { a.uninstall(id) }))
		}
		if len(btns) > 0 {
			ws = append(ws, v.actions(btns...))
		}
		out = append(out, v.card(ws...))
	}
	return out
}

// ---- Sources (SourcesSection.tsx) ----

func (v *manageView) sourcesSection() []layout.Widget {
	m := v.m
	out := []layout.Widget{
		v.h3("Sources"),
		v.note("Extra catalogs next to Flint’s own, for example your company’s: a GitHub repository laid out like flint-ide/extensions, or a signed index built with flint-extindex. Flint reads one only when you click Refresh, runs the same checks as for its own catalog, and asks once whether to trust a source before installing from it. An extension whose id Flint’s catalog or a source listed above it already has can’t be installed from that source."),
	}
	if len(m.sources.list) == 0 {
		out = append(out, v.note("No sources added."))
	}
	for _, src := range m.sources.list {
		out = append(out, v.sourceBlock(src))
	}
	return append(out, v.addSource()...)
}

func (v *manageView) sourceBlock(src fext.SourceStatus) layout.Widget {
	a, m := v.m.a, v.m
	loading := slices.Contains(m.sources.loading, src.ID)
	var fetched []string
	if src.Revision != "" {
		fetched = append(fetched, "at "+src.Revision)
	}
	if w := when(src.FetchedAt); w != "" {
		fetched = append(fetched, "downloaded "+w)
	}
	facts := []string{src.Where}
	if src.Fetched {
		facts = append(facts, strings.Join(fetched, ", "))
	}
	tone := "none"
	if src.Trusted {
		tone = "ok"
	}
	label := "Fetch Extensions"
	switch {
	case loading:
		label = "Fetching…"
	case src.Fetched:
		label = "Refresh"
	}
	id := src.ID
	btns := []layout.Widget{v.button("src.refresh."+id, label, controls.Plain, loading, func() { m.refreshSource(id, nil) })}
	if src.Trusted {
		btns = append(btns, v.button("src.forget."+id, "Forget Trust", controls.Plain, false, func() { m.forgetTrust(id) }))
	}
	btns = append(btns, v.button("src.remove."+id, "Remove", controls.Danger, false, func() { m.removeSource(id) }))
	ws := []layout.Widget{v.head(src.Label, facts, v.badge(trustLabel(src.Trusted), tone)), v.actions(btns...)}
	if e := m.sources.errs[id]; e != "" {
		ws = append(ws, v.errorText(sentence(e)))
	}
	if src.Truncated {
		ws = append(ws, v.textIn("The source has more folders than Flint reads; the rest are ignored.", "--fg-muted", 12, false))
	}
	if src.Fetched && len(src.Entries) == 0 {
		ws = append(ws, v.note("This source lists no extensions."))
	}
	have := versions(a.list)
	for _, e := range src.Entries {
		status, inst := rowStatus(e.ID, e.Version, e.Error, have)
		token := id + "\n" + e.Key
		busy := slices.Contains(m.sources.busy, token)
		t := "none"
		switch {
		case e.Refused != "" || status == Broken:
			t = "bad"
		case status == Installed:
			t = "ok"
		}
		pub := ""
		if e.Publisher != "" {
			pub = "by " + e.Publisher
		}
		cw := []layout.Widget{v.head(e.Name, []string{e.Version, pub, e.ID, "From " + src.Label, formatSize(e.Size)}, v.badge(sourceRowLabel(e, status, inst), t))}
		if e.Description != "" {
			cw = append(cw, v.textIn(e.Description, "--fg", 12.5, false))
		}
		if e.Refused != "" {
			cw = append(cw, v.errorText(sentence(e.Refused)))
		}
		if e.Error != "" {
			cw = append(cw, v.errorText(sentence(e.Error)))
		}
		if e.Program {
			p := "none"
			if len(e.PermissionTexts) > 0 {
				p = strings.Join(e.PermissionTexts, "; ")
			}
			cw = append(cw, v.textIn("Permissions: "+p, "--fg-muted", 12, false))
		}
		var btns []layout.Widget
		if e.Refused == "" && (status == Available || status == Update) {
			label := "Install…"
			if status == Update {
				label = "Update to " + e.Version + "…"
			}
			if busy {
				label = "Working…"
			}
			key := e.Key
			btns = append(btns, v.button("src.install."+token, label, controls.Plain, busy, func() { m.installFromSource(id, key) }))
		}
		if e.Refused == "" && (status == Installed || status == Update || status == Newer) {
			eid := e.ID
			btns = append(btns, v.button("src.uninstall."+token, "Uninstall…", controls.Danger, busy, func() { a.uninstall(eid) }))
		}
		if len(btns) > 0 {
			cw = append(cw, v.actions(btns...))
		}
		ws = append(ws, v.card(cw...))
	}
	return v.card(ws...)
}

func (v *manageView) addSource() []layout.Widget {
	m := v.m
	if !v.adding {
		return []layout.Widget{v.actions(v.button("src.add", "Add Source…", controls.Plain, false, func() { v.adding = true }))}
	}
	kind := func(gtx C) D {
		sel := get[controls.Select](v, "src.kind")
		if sel.Value == "" {
			sel.Value = "repo"
		}
		d := sel.Layout(gtx, v.k, controls.SelectProps{Size: controls.SM, Options: []controls.Option{
			{Value: "repo", Label: "GitHub repository"}, {Value: "index", Label: "Signed index"}}})
		if sel.Changed() {
			v.form.index = sel.Value == "index"
			v.formErr = ""
		}
		return d
	}
	addrLabel, addrHint, ph := "Repository", "owner/repo on github.com, one folder per extension.", "acme/flint-extensions"
	if v.form.index {
		addrLabel, addrHint, ph = "Index address", "The https address of the index.json that flint-extindex built.", "https://extensions.acme.dev/index.json"
	}
	ws := []layout.Widget{
		v.row("Kind", "", kind),
		v.row(addrLabel, addrHint, v.draft("src.address", ph, &v.form.address)),
	}
	if v.form.index {
		ws = append(ws, v.row("Public key", "The Ed25519 key (base64) the index is signed with: flint-extindex keygen prints it.",
			v.draft("src.key", "", &v.form.publicKey)))
	}
	ws = append(ws, v.row("Name", "Optional: how Flint calls this source.", v.draft("src.name", "", &v.form.name)))
	if v.formErr != "" {
		ws = append(ws, v.errorText(v.formErr))
	}
	ws = append(ws, v.actions(
		v.button("src.save", "Add", controls.Plain, false, func() {
			src, why := sourceFromForm(v.form, v.m.a.settings.Sources)
			if why != "" {
				v.formErr = why
				return
			}
			m.addSource(src)
			v.form = sourceForm{index: v.form.index}
			v.adding = false
		}),
		v.button("src.cancel", "Cancel", controls.Plain, false, func() { v.adding = false; v.formErr = "" }),
	))
	return []layout.Widget{v.card(ws...)}
}

// ---- an extension's settings page (ExtensionSettingsPage.tsx) ----

func (v *manageView) settingsPage(id string) []layout.Widget {
	a, m := v.m.a, v.m
	info, ok := a.info(id)
	if !ok || info.Settings == nil {
		return nil
	}
	title := info.Settings.Title
	if title == "" {
		title = info.Name
	}
	values := info.Settings.Values(a.settings.Values[id])
	out := []layout.Widget{
		v.h2(title),
		v.note("Settings of the " + info.Name + " extension (" + info.ID + "), saved in settings.json under \"extensions\". The extension is told when they change."),
	}
	for i := range info.Settings.Properties {
		p := &info.Settings.Properties[i]
		label := p.Title
		if label == "" {
			label = p.Key
		}
		commit := func(val any) { m.setValue(id, p.Key, val) }
		out = append(out, v.row(label, p.Description, v.field(id+"."+p.Key, p, values[p.Key], commit)))
	}
	return out
}

// field is the control of one setting (ExtensionSettingsPage.tsx Field).
func (v *manageView) field(id string, p *manifest.Property, value any, commit func(any)) layout.Widget {
	switch p.Type {
	case "boolean":
		on, _ := value.(bool)
		return v.check(id, "", on, false, func(b bool) { commit(b) })
	case "integer", "number":
		n, _ := value.(float64)
		return v.text(id, strconv.FormatFloat(n, 'f', -1, 64), "", func(t string) string {
			f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
			if err != nil {
				return "a number"
			}
			return checkValue(p, f)
		}, func(t string) {
			f, _ := strconv.ParseFloat(strings.TrimSpace(t), 64)
			commit(f)
		})
	case "array":
		var list []string
		if xs, ok := value.([]any); ok {
			for _, x := range xs {
				if s, ok := x.(string); ok {
					list = append(list, s)
				}
			}
		}
		return v.listField(id, p, list, commit)
	}
	s, _ := value.(string)
	if len(p.Enum) > 0 {
		return func(gtx C) D {
			sel := get[controls.Select](v, id)
			sel.Value = s
			opts := make([]controls.Option, len(p.Enum))
			for i, e := range p.Enum {
				opts[i] = controls.Option{Value: e, Label: e}
			}
			d := sel.Layout(gtx, v.k, controls.SelectProps{Size: controls.SM, Options: opts})
			if sel.Changed() {
				commit(sel.Value)
			}
			return d
		}
	}
	return v.text(id, s, "", func(t string) string { return checkValue(p, t) }, func(t string) { commit(t) })
}

// listField is a list of text, one entry per line, saved when the field
// loses the focus.
type listState struct {
	ta      controls.TextArea
	saved   string
	init    bool
	focused bool
}

func (v *manageView) listField(id string, p *manifest.Property, value []string, commit func(any)) layout.Widget {
	return func(gtx C) D {
		f := get[listState](v, id)
		saved := strings.Join(value, "\n")
		if !f.init || saved != f.saved {
			f.ta.SetText(saved)
			f.init, f.saved = true, saved
		}
		list := linesToList(f.ta.Text())
		why := checkValue(p, list)
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		d := f.ta.Layout(gtx, v.k, controls.TextAreaProps{Size: controls.SM, Mono: true, Error: why})
		focused := f.ta.Focused(gtx)
		if f.focused && !focused && why == "" && strings.Join(list, "\n") != saved {
			out := make([]any, len(list))
			for i, s := range list {
				out[i] = s
			}
			commit(out)
		}
		f.focused = focused
		return d
	}
}
