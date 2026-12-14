package app

import (
	"fmt"
	"image"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/internal/tools"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The tool check (components/layout/ToolCheck.tsx, store/toolCheck.ts,
// lib/toolCheck.ts): which external tools are installed, what each enables
// and how to install the missing ones. Nothing is installed from here:
// commands are copied for the user to run. It opens by itself on the first
// launch, and from Help ▸ Check Tools…, the palette and the Welcome screen.
// The web UI shows it in a modal; the native window has no modal of its own
// for content, so it is a tab (ToolCheckKind).

// ToolCheckKind and ToolCheckTabID are the tool check's tab.
const (
	ToolCheckKind  = "toolcheck"
	ToolCheckTabID = "toolcheck"
)

type toolCheck struct {
	a        *Area
	kit      *controls.Kit
	tools    []tools.Status // nil until the first check finished
	checking bool
	err      string

	list    widget.List
	recheck controls.Button
	done    controls.Button
	rows    map[string]*toolRow
}

type toolRow struct{ docs, copy controls.Button }

func (a *Area) installToolCheck() {
	a.tools = &toolCheck{a: a, kit: controls.NewKit(a.s.Theme, a.s.UIShaper), rows: map[string]*toolRow{}}
	a.tools.list.Axis = layout.Vertical
	_, _ = a.s.RegisterTabKind(shell.TabKind{ID: ToolCheckKind, Icon: "wrench"})
	a.s.Commands.Register(shell.Command{ID: "help.checkTools", Title: "Check Tools…", Category: "Help",
		Keywords: "install setup missing path version git ripgrep claude codex delve language server", Run: a.openToolCheck})
	shell.Subscribe(a.s.Bus, func(CheckToolsRequest) { a.openToolCheck() })
	a.s.Welcome().CheckTools = a.openToolCheck
}

// startToolCheck opens it on the first launch only.
func (a *Area) startToolCheck() {
	shell.Go(a.s, func() (bool, error) { return a.b.ToolCheckOnFirstRun(), nil }, func(first bool, _ error) {
		if first {
			a.openToolCheck()
		}
	})
}

func (a *Area) openToolCheck() {
	a.s.OpenTab(shell.Tab{ID: ToolCheckTabID, Kind: ToolCheckKind, Title: "Tools", Content: a.tools})
	a.tools.recheckTools()
}

// recheckTools runs the check again (Go runs version commands in parallel,
// with timeouts).
func (t *toolCheck) recheckTools() {
	if t.checking {
		return
	}
	t.checking, t.err = true, ""
	shell.Go(t.a.s, func() ([]tools.Status, error) { return t.a.b.Tools(), nil }, func(l []tools.Status, _ error) {
		t.checking = false
		if l == nil {
			l = []tools.Status{}
		}
		t.tools = l
	})
}

// toolGroups are Go's tools.Group* in display order (GROUPS).
var toolGroups = [][2]string{{"core", "Essentials"}, {"agents", "AI agents"}, {"languages", "Languages and debugging"}, {"infra", "Containers and cloud"}}

type toolGroup struct {
	id, title string
	tools     []tools.Status
}

// toolTone: installed is fine; a missing optional tool is not used, a
// missing required one is a problem.
func toolTone(t tools.Status) string {
	switch {
	case t.State == "ok":
		return "ok"
	case t.State == "error":
		return "warn"
	case t.Required:
		return "bad"
	}
	return "muted"
}

// toneColor is the tone's theme variable.
func toneColor(tone string) string {
	switch tone {
	case "ok":
		return "--ok"
	case "warn":
		return "--warn"
	case "bad":
		return "--danger"
	}
	return "--fg-muted"
}

// statusLabel: "2.43.0", "vtsls 0.2.3", "Installed", "Not working", "Not installed".
func statusLabel(t tools.Status) string {
	switch t.State {
	case "missing":
		return "Not installed"
	case "error":
		return "Not working"
	}
	if len(t.Binaries) > 1 {
		return strings.TrimSpace(t.Binary + " " + t.Version)
	}
	if t.Version != "" {
		return t.Version
	}
	return "Installed"
}

func toolRank(t tools.Status) int {
	switch {
	case t.State == "missing" && t.Required:
		return 0
	case t.State == "error":
		return 1
	}
	return 2
}

// groupTools: by group in display order, problems first; empty groups left
// out, unknown ones last ("Other").
func groupTools(list []tools.Status) []toolGroup {
	known := map[string]bool{}
	for _, g := range toolGroups {
		known[g[0]] = true
	}
	var out []toolGroup
	for _, g := range append(slices.Clone(toolGroups), [2]string{"", "Other"}) {
		var ts []tools.Status
		for _, t := range list {
			if (g[0] != "" && t.Group == g[0]) || (g[0] == "" && !known[t.Group]) {
				ts = append(ts, t)
			}
		}
		slices.SortStableFunc(ts, func(a, b tools.Status) int { return toolRank(a) - toolRank(b) })
		if len(ts) > 0 {
			id := g[0]
			if id == "" {
				id = "other"
			}
			out = append(out, toolGroup{id: id, title: g[1], tools: ts})
		}
	}
	return out
}

// summarize is the footer's line and its tone.
func summarize(list []tools.Status) (text, tone string) {
	installed := 0
	var missingRequired, broken []string
	for _, t := range list {
		if t.State == "ok" {
			installed++
		}
		if t.Required && t.State == "missing" {
			missingRequired = append(missingRequired, t.Name)
		}
		if t.State == "error" {
			broken = append(broken, t.Name)
		}
	}
	parts := []string{fmt.Sprintf("%d of %d installed", installed, len(list))}
	if installed == len(list) {
		parts[0] = fmt.Sprintf("All %d tools installed", len(list))
	}
	if len(missingRequired) > 0 {
		parts = append(parts, strings.Join(missingRequired, ", ")+" required")
	}
	if len(broken) > 0 {
		parts = append(parts, strings.Join(broken, ", ")+" not working")
	}
	tone = "ok"
	if len(missingRequired) > 0 {
		tone = "bad"
	} else if len(broken) > 0 {
		tone = "warn"
	}
	return strings.Join(parts, " · "), tone
}

// ---- the tab

type (
	C = layout.Context
	D = layout.Dimensions
)

func (t *toolCheck) Layout(gtx C) D {
	k := t.kit
	paint.FillShape(gtx.Ops, k.C("--bg-editor"), clip.Rect{Max: gtx.Constraints.Max}.Op())
	if t.recheck.Clicked() {
		t.recheckTools()
	}
	if t.done.Clicked() {
		t.a.s.CloseTab(ToolCheckTabID)
		return D{Size: gtx.Constraints.Max}
	}
	muted := k.C("--fg-muted")
	var items []layout.Widget
	text := func(s string, st controls.TextStyle) layout.Widget {
		return func(gtx C) D { return k.Text(gtx, s, st) }
	}
	gap := func(dp unit.Dp) layout.Widget { return layout.Spacer{Height: dp}.Layout }
	items = append(items,
		text("Tools", controls.TextStyle{Size: 18, Weight: font.SemiBold}), gap(8),
		text("Flint uses the tools already on your computer. Only Git is required; each of the others turns on the features listed next to it.",
			controls.TextStyle{Color: muted, Wrap: true}), gap(12))
	switch {
	case t.err != "":
		items = append(items, text(t.err, controls.TextStyle{Color: k.C("--danger"), Wrap: true}))
	case t.tools == nil:
		items = append(items, text("Checking…", controls.TextStyle{Color: muted}))
	}
	for _, g := range groupTools(t.tools) {
		items = append(items, gap(8), text(g.title, controls.TextStyle{Weight: font.SemiBold}), gap(4))
		for _, tool := range g.tools {
			items = append(items, t.row(tool), gap(6))
		}
	}
	items = append(items, gap(8), text("Flint looks for tools on your login shell's PATH. If a tool you installed still shows as missing, check that it runs in a new terminal window, then restart Flint.",
		controls.TextStyle{Color: muted, Wrap: true}), gap(12), t.footer)
	return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(760))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return t.list.List.Layout(gtx, len(items), func(gtx C, i int) D { return items[i](gtx) })
	})
}

func (t *toolCheck) footer(gtx C) D {
	k := t.kit
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			if t.tools == nil {
				return D{}
			}
			s, tone := summarize(t.tools)
			return k.Text(gtx, s, controls.TextStyle{Color: k.C(toneColor(tone))})
		}),
		layout.Rigid(func(gtx C) D {
			label := "Recheck"
			if t.checking {
				label = "Checking…"
			}
			return t.recheck.Layout(gtx, k, controls.ButtonProps{Label: label, Variant: controls.Plain, Size: controls.SM, Disabled: t.checking})
		}),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			return t.done.Layout(gtx, k, controls.ButtonProps{Label: "Done", Size: controls.SM})
		}),
	)
}

// row is ToolRow: a dot, the name, the status, what it enables with its
// Docs link and, for one that isn't working, the install command to copy.
func (t *toolCheck) row(tool tools.Status) layout.Widget {
	r := t.rows[tool.ID]
	if r == nil {
		r = &toolRow{}
		t.rows[tool.ID] = r
	}
	k := t.kit
	return func(gtx C) D {
		if r.docs.Clicked() {
			link := tool.DocsURL
			go func() {
				if err := t.a.b.OpenURL(link); err != nil {
					t.a.s.Toast(err.Error(), shell.ToastError)
				}
			}()
		}
		if r.copy.Clicked() {
			t.a.s.CopyText(tool.Install)
			t.a.s.Toast("Copied: "+tool.Install, shell.ToastInfo)
		}
		tone := toolTone(tool)
		muted := k.C("--fg-muted")
		return layout.Flex{Alignment: layout.Start}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				sz := gtx.Dp(8)
				off := gtx.Dp(6)
				rr := image.Rect(0, off, sz, off+sz)
				paint.FillShape(gtx.Ops, k.C(toneColor(tone)), clip.Ellipse(rr).Op(gtx.Ops))
				return D{Size: image.Pt(sz+gtx.Dp(10), off+sz)}
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return k.Text(gtx, tool.Name, controls.TextStyle{Weight: font.SemiBold}) }),
							layout.Rigid(func(gtx C) D {
								if !tool.Required {
									return D{}
								}
								return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return k.Text(gtx, "required", controls.TextStyle{Color: muted}) })
							}),
							layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
							layout.Rigid(func(gtx C) D {
								return k.Text(gtx, statusLabel(tool), controls.TextStyle{Color: k.C(toneColor(tone))})
							}),
						)
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								return k.Text(gtx, tool.Feature, controls.TextStyle{Color: muted, Wrap: true})
							}),
							layout.Rigid(func(gtx C) D {
								return r.docs.Layout(gtx, k, controls.ButtonProps{Label: "Docs", Variant: controls.Link, Size: controls.SM})
							}),
						)
					}),
					layout.Rigid(func(gtx C) D {
						if tool.State == "error" && tool.Detail != "" {
							return k.Text(gtx, tool.Detail, controls.TextStyle{Color: muted, Mono: true, Wrap: true})
						}
						return D{}
					}),
					layout.Rigid(func(gtx C) D {
						if tool.State == "ok" {
							return D{}
						}
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								return k.Text(gtx, tool.Install, controls.TextStyle{Mono: true, Wrap: true})
							}),
							layout.Rigid(func(gtx C) D {
								return r.copy.Layout(gtx, k, controls.ButtonProps{Label: "Copy", Variant: controls.Plain, Size: controls.SM})
							}),
						)
					}),
				)
			}),
		)
	}
}
