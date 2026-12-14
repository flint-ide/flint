package main

import (
	"image"
	"image/color"
	"runtime"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"flint/nativeui/widgets/controls"
	"flint/nativeui/widgets/icons"
)

var scenes = []controls.SegmentOption{
	{Value: "controls", Label: "Controls"},
	{Value: "fields", Label: "Fields"},
	{Value: "icons", Label: "Icons"},
	{Value: "grid", Label: "Grid"},
}

type gallery struct {
	nav   controls.Segment
	first bool
	open  string

	// controls
	btn                   [8]controls.Button
	sized                 [3][6]controls.Button
	badgeSt               map[int]*controls.Badge
	iconBtn               [5]controls.IconButton
	check, check2, check3 controls.Checkbox
	sw, sw2, sw3          controls.Switch
	seg, seg2             controls.Segment
	badges                [4]controls.Badge
	tips                  [3]controls.Tooltip
	ctx                   controls.ContextMenu
	menuBtn               controls.Button
	menu                  controls.Menu

	// fields
	name, email, pass, num, url, dis, errIn controls.Input
	area                                    controls.TextArea
	sel1, sel2, sel3, sel4                  controls.Select

	grid *gridScene
}

func newGallery(scene, open string) *gallery {
	g := &gallery{first: true, open: open}
	g.nav.Value = scene
	g.check.Checked, g.check3.Checked = true, true
	g.sw.On, g.sw3.On = true, true
	g.seg.Value, g.seg2.Value = "week", "list"
	g.name.SetText("Ada Lovelace")
	g.email.SetText("ada@example")
	g.pass.SetText("hunter2hunter2")
	g.num.SetText("25")
	g.url.SetText("api.example.com/v1")
	g.dis.SetText("read only value")
	g.errIn.SetText("not a number")
	g.area.SetText("SELECT id, name\nFROM users\nWHERE active")
	g.sel1.Value, g.sel2.Value, g.sel3.Value = "postgres", "50", "main"
	g.grid = newGridScene()
	return g
}

func (g *gallery) layout(gtx C, k *controls.Kit) {
	if g.first {
		g.first = false
		switch g.open {
		case "select":
			g.nav.Value = "fields"
			g.sel3.Open()
		case "menu":
			g.nav.Value = "controls"
			g.menu.Open()
		case "context":
			g.nav.Value = "controls"
			g.ctx.OpenAt(image.Pt(60, 60))
		}
	}
	gtx.Constraints.Min = image.Point{}
	layout.Inset{Left: 20, Right: 20, Top: 16, Bottom: 16}.Layout(gtx, func(gtx C) D {
		return vcol(gtx, 16,
			func(gtx C) D {
				return hrowAlign(gtx, layout.Middle, 16,
					func(gtx C) D { return k.Text(gtx, "Flint control kit", controls.TextStyle{Size: 18, Weight: 600}) },
					func(gtx C) D {
						return g.nav.Layout(gtx, k, controls.SegmentProps{Options: scenes, Size: controls.SegSM})
					},
				)
			},
			func(gtx C) D {
				switch g.nav.Value {
				case "fields":
					return g.fields(gtx, k)
				case "icons":
					return g.icons(gtx, k)
				case "grid":
					return g.grid.layout(gtx, k)
				}
				return g.controls(gtx, k)
			})
	})
}

// ---- controls scene ----

func (g *gallery) controls(gtx C, k *controls.Kit) D {
	col1 := func(gtx C) D {
		return vcol(gtx, 12,
			heading(k, "BUTTON  primary / plain / ghost / danger / link / tint"),
			func(gtx C) D {
				vs := []controls.Variant{controls.Primary, controls.Plain, controls.Ghost, controls.Danger, controls.Link, controls.Tint}
				names := []string{"Primary", "Plain", "Ghost", "Danger", "Link", "Tint"}
				return hrow(gtx, 8, g.buttons(k, vs, names, controls.SM)...)
			},
			func(gtx C) D {
				return hrow(gtx, 8, g.buttons(k, []controls.Variant{controls.Primary, controls.Plain, controls.Ghost, controls.Danger}, []string{"Medium", "Medium", "Medium", "Medium"}, controls.MD)...)
			},
			func(gtx C) D {
				return hrow(gtx, 8,
					func(gtx C) D {
						return g.btn[1].Layout(gtx, k, controls.ButtonProps{Label: "Large", Size: controls.LG, Icon: "plus"})
					},
					func(gtx C) D {
						return g.btn[2].Layout(gtx, k, controls.ButtonProps{Label: "Saving", Pending: true, Size: controls.SM})
					},
					func(gtx C) D {
						return g.btn[3].Layout(gtx, k, controls.ButtonProps{Label: "Disabled", Disabled: true, Size: controls.SM})
					},
					func(gtx C) D {
						return g.btn[4].Layout(gtx, k, controls.ButtonProps{Label: "Run query", Icon: "play", IconEnd: "chevronDown", Size: controls.SM, Variant: controls.Plain})
					},
				)
			},
			heading(k, "ICON BUTTON  (with tooltip)"),
			func(gtx C) D {
				names := []string{"refresh", "settings", "search", "trash", "plus"}
				var ws []layout.Widget
				for i := range g.iconBtn {
					i := i
					ws = append(ws, func(gtx C) D {
						v := controls.Ghost
						if i == 3 {
							v = controls.Danger
						}
						return g.tips[i%3].Layout(gtx, k, controls.TooltipProps{Text: strings.Title(names[i]), Shortcut: shortcut("Mod+" + string(rune('A'+i))), Force: g.open == "tooltip" && i == 1}, func(gtx C) D {
							return g.iconBtn[i].Layout(gtx, k, controls.IconButtonProps{Icon: names[i], Variant: v, Size: controls.SM, Active: i == 2})
						})
					})
				}
				return hrow(gtx, 6, ws...)
			},
			heading(k, "CHECKBOX  /  SWITCH"),
			func(gtx C) D {
				return hrow(gtx, 28,
					func(gtx C) D {
						return vcol(gtx, 10,
							func(gtx C) D { return g.check.Layout(gtx, k, controls.CheckboxProps{Label: "Open on startup"}) },
							func(gtx C) D {
								return g.check3.Layout(gtx, k, controls.CheckboxProps{Label: "Keep the last session", Description: "Restores tabs and the layout"})
							},
							func(gtx C) D {
								return g.check2.Layout(gtx, k, controls.CheckboxProps{Label: "Mixed", Indeterminate: true})
							},
						)
					},
					func(gtx C) D {
						return vcol(gtx, 10,
							func(gtx C) D {
								return g.labelled(gtx, k, "Auto-save", func(gtx C) D { return g.sw.Layout(gtx, k, controls.SwitchProps{}) })
							},
							func(gtx C) D {
								return g.labelled(gtx, k, "Compact", func(gtx C) D { return g.sw3.Layout(gtx, k, controls.SwitchProps{Small: true}) })
							},
							func(gtx C) D {
								return g.labelled(gtx, k, "Saving", func(gtx C) D { return g.sw2.Layout(gtx, k, controls.SwitchProps{Saving: true}) })
							},
						)
					},
				)
			},
			heading(k, "SEGMENT"),
			func(gtx C) D {
				return hrowAlign(gtx, layout.Middle, 16,
					func(gtx C) D {
						return g.seg.Layout(gtx, k, controls.SegmentProps{Size: controls.SegSM, Options: []controls.SegmentOption{{Value: "day", Label: "Day"}, {Value: "week", Label: "Week"}, {Value: "month", Label: "Month"}}})
					},
					func(gtx C) D {
						return g.seg2.Layout(gtx, k, controls.SegmentProps{Size: controls.SegSM, Options: []controls.SegmentOption{{Value: "list", Icon: "menu", Label: "List"}, {Value: "grid", Icon: "table", Label: "Grid"}, {Value: "off", Label: "Off", Disabled: true}}})
					},
				)
			},
		)
	}
	col2 := func(gtx C) D {
		return vcol(gtx, 12,
			heading(k, "BADGE  light / light border / outline / plain"),
			func(gtx C) D { return hrow(gtx, 6, g.badgeRow(k, controls.BadgeLight)...) },
			func(gtx C) D { return hrow(gtx, 6, g.badgeRow(k, controls.BadgeLightBorder)...) },
			func(gtx C) D { return hrow(gtx, 6, g.badgeRow(k, controls.BadgePlain)...) },
			heading(k, "KBD  /  SPINNER"),
			func(gtx C) D {
				return hrowAlign(gtx, layout.Middle, 16,
					func(gtx C) D { return k.Keys(gtx, []string{"⌘", "⇧", "P"}, controls.KbdProps{}) },
					func(gtx C) D { return k.Keys(gtx, []string{"Ctrl", "K"}, controls.KbdProps{}) },
					func(gtx C) D { return k.Keys(gtx, []string{"↵"}, controls.KbdProps{}) },
					func(gtx C) D { return k.Kbd(gtx, "Esc", controls.KbdProps{Small: true}) },
					func(gtx C) D { return controls.Spinner{}.Layout(gtx, k, 16) },
					func(gtx C) D { return controls.Spinner{}.Layout(gtx, k, 24) },
				)
			},
			heading(k, "MENU  /  CONTEXT MENU  (right click the box)"),
			func(gtx C) D {
				return hrowAlign(gtx, layout.Start, 16,
					func(gtx C) D {
						d := g.menuBtn.Layout(gtx, k, controls.ButtonProps{Label: "Actions", IconEnd: "chevronDown", Variant: controls.Plain, Size: controls.SM})
						if g.menuBtn.Clicked() {
							g.menu.Toggle()
						}
						g.menu.ReturnTo(&g.menuBtn)
						g.menu.Layout(gtx, k, image.Pt(0, d.Size.Y+4), controls.MenuProps{Entries: sampleMenu(), Search: controls.SearchOff, MinWidth: 220})
						return d
					},
					func(gtx C) D {
						return g.ctx.Layout(gtx, k, controls.MenuProps{Entries: sampleMenu(), Search: controls.SearchOff, MinWidth: 220}, func(gtx C) D {
							sz := image.Pt(gtx.Dp(260), gtx.Dp(110))
							paintBox(gtx, k, sz)
							return D{Size: sz}
						})
					},
				)
			},
			heading(k, "EMPTY STATE"),
			func(gtx C) D {
				gtx.Constraints.Max.X = gtx.Dp(520)
				return k.Empty(gtx, controls.EmptyProps{
					Icon: "database", Title: "No connections yet", Description: "Add a database connection to browse its tables and run queries.",
					Action: func(gtx C) D {
						return g.btn[5].Layout(gtx, k, controls.ButtonProps{Label: "Add connection", Icon: "plus", Size: controls.SM})
					},
				})
			},
		)
	}
	return hrow(gtx, 56, fixedW(560, col1), fixedW(560, col2))
}

func (g *gallery) buttons(k *controls.Kit, vs []controls.Variant, names []string, size controls.Size) []layout.Widget {
	var ws []layout.Widget
	for i, v := range vs {
		i, v := i, v
		b := &g.sized[size][i]
		ws = append(ws, func(gtx C) D { return b.Layout(gtx, k, controls.ButtonProps{Label: names[i], Variant: v, Size: size}) })
	}
	return ws
}

func (g *gallery) labelled(gtx C, k *controls.Kit, s string, w layout.Widget) D {
	return hrowAlign(gtx, layout.Middle, 10, w, func(gtx C) D { return k.Text(gtx, s, controls.TextStyle{Size: 13, Color: k.C("--fg-muted")}) })
}

func (g *gallery) badgeRow(k *controls.Kit, st controls.BadgeStyle) []layout.Widget {
	cs := []controls.BadgeColor{controls.BadgeGrey, controls.BadgeBlue, controls.BadgeGreen, controls.BadgeRed, controls.BadgeYellow, controls.BadgeOrange}
	names := []string{"idle", "running", "passed", "failed", "pending", "stale"}
	var ws []layout.Widget
	for i, c := range cs {
		i, c := i, c
		ws = append(ws, func(gtx C) D {
			return g.badgeState(i, st).Layout(gtx, k, controls.BadgeProps{Text: names[i], Color: c, Style: st, Removable: i == 1 && st == controls.BadgeLightBorder, Pill: i%2 == 1})
		})
	}
	return ws
}

func sampleMenu() []controls.Entry {
	return []controls.Entry{
		controls.Section("Run"),
		{Label: "Run query", Icon: "play", Kbd: "Ctrl+Enter"},
		{Label: "Explain", Icon: "search"},
		controls.Separator(),
		{Label: "Copy as SQL", Icon: "copy", Kbd: "Ctrl+Shift+C"},
		{Label: "Export results", Icon: "download", Disabled: true},
		controls.Separator(),
		{Label: "Delete connection", Icon: "trash", Danger: true},
	}
}

func paintBox(gtx C, k *controls.Kit, sz image.Point) {
	r := image.Rectangle{Max: sz}
	defer clip.UniformRRect(r, gtx.Dp(8)).Push(gtx.Ops).Pop()
	fillR(gtx, k.C("--bg-raised"), r)
	defer op.Offset(image.Pt(gtx.Dp(12), gtx.Dp(12))).Push(gtx.Ops).Pop()
	k.Text(gtx, "Right-click for the context menu", controls.TextStyle{Size: 13, Color: k.C("--fg-muted")})
}

// ---- fields scene ----

func (g *gallery) fields(gtx C, k *controls.Kit) D {
	zero, hundred := 0.0, 100.0
	left := func(gtx C) D {
		return vcol(gtx, 14,
			heading(k, "INPUT"),
			func(gtx C) D {
				return g.name.Layout(gtx, k, controls.InputProps{Label: "Name", Placeholder: "Full name", Helper: "Shown on your commits"})
			},
			func(gtx C) D {
				return g.url.Layout(gtx, k, controls.InputProps{Label: "Base URL", Prefix: "https://", Suffix: "/", Icon: "globe", Mono: true, Size: controls.SM})
			},
			func(gtx C) D {
				return g.pass.Layout(gtx, k, controls.InputProps{Label: "Password", Kind: controls.InputPassword, Optional: true})
			},
			func(gtx C) D {
				return hrow(gtx, 12,
					fixedW(160, func(gtx C) D {
						return g.num.Layout(gtx, k, controls.InputProps{Label: "Limit (0..100)", Kind: controls.InputNumber, Min: &zero, Max: &hundred, Step: 5})
					}),
					fixedW(240, func(gtx C) D {
						return g.errIn.Layout(gtx, k, controls.InputProps{Label: "Port", Error: "Must be a number between 1 and 65535"})
					}),
				)
			},
			func(gtx C) D {
				return g.dis.Layout(gtx, k, controls.InputProps{Label: "Disabled", Disabled: true})
			},
			func(gtx C) D {
				return g.email.Layout(gtx, k, controls.InputProps{Placeholder: "Email", Icon: "search", Size: controls.LG})
			},
		)
	}
	right := func(gtx C) D {
		return vcol(gtx, 14,
			heading(k, "TEXTAREA"),
			func(gtx C) D {
				return g.area.Layout(gtx, k, controls.TextAreaProps{Label: "Query", Mono: true, Helper: "Ctrl+Enter runs it", MaxLen: 200, ShowCount: true})
			},
			heading(k, "SELECT  (list look, menu look with search, groups)"),
			func(gtx C) D {
				return hrow(gtx, 12,
					fixedW(200, func(gtx C) D {
						return g.sel1.Layout(gtx, k, controls.SelectProps{Block: true, Size: controls.SM, Options: []controls.Option{{Value: "postgres", Label: "PostgreSQL", Icon: "database"}, {Value: "mysql", Label: "MySQL", Icon: "database"}, {Value: "sqlite", Label: "SQLite", Icon: "database", Disabled: true}}})
					}),
					fixedW(150, func(gtx C) D {
						return g.sel2.Layout(gtx, k, controls.SelectProps{Block: true, Size: controls.SM, Label: "limit", Options: []controls.Option{{Value: "10", Label: "10"}, {Value: "50", Label: "50"}, {Value: "200", Label: "200"}}})
					}),
				)
			},
			func(gtx C) D {
				var opts []controls.Option
				for _, b := range []string{"main", "develop", "feature/grid", "feature/menu", "fix/focus-ring", "fix/arrow-keys", "docs/readme", "chore/deps", "release/1.4", "release/1.5"} {
					grp := "Local"
					if strings.HasPrefix(b, "release") {
						grp = "Releases"
					}
					opts = append(opts, controls.Option{Value: b, Label: b, Group: grp, Hint: map[bool]string{true: "ahead 2"}[b == "main"]})
				}
				return fixedW(300, func(gtx C) D {
					return g.sel3.Layout(gtx, k, controls.SelectProps{Block: true, Size: controls.MD, Options: opts})
				})(gtx)
			},
			func(gtx C) D {
				return fixedW(300, func(gtx C) D {
					return g.sel4.Layout(gtx, k, controls.SelectProps{Block: true, Size: controls.SM, Invalid: true, AllowEmpty: true, EmptyLabel: "— none —", Placeholder: "Select a role…", Options: []controls.Option{{Value: "a", Label: "Admin"}, {Value: "b", Label: "Reader"}}})
				})(gtx)
			},
		)
	}
	return hrow(gtx, 56, fixedW(560, left), fixedW(560, right))
}

// ---- icons scene ----

func (g *gallery) icons(gtx C, k *controls.Kit) D {
	names := icons.Names()
	cellW, cellH := gtx.Dp(150), gtx.Dp(64)
	perRow := max(gtx.Constraints.Max.X/cellW, 1)
	for i, n := range names {
		x, y := (i%perRow)*cellW, (i/perRow)*cellH
		st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		k.Icon(gtx, n, 24, k.C("--fg"))
		o2 := op.Offset(image.Pt(0, gtx.Dp(30))).Push(gtx.Ops)
		gx := gtx
		gx.Constraints.Max.X = cellW - gtx.Dp(8)
		k.Text(gx, n, controls.TextStyle{Size: 11, Color: k.C("--fg-muted"), Mono: true})
		o2.Pop()
		st.Pop()
	}
	rows := (len(names) + perRow - 1) / perRow
	return D{Size: image.Pt(gtx.Constraints.Max.X, rows*cellH)}
}

func (g *gallery) badgeState(i int, st controls.BadgeStyle) *controls.Badge {
	if g.badgeSt == nil {
		g.badgeSt = map[int]*controls.Badge{}
	}
	id := i*10 + int(st)
	if g.badgeSt[id] == nil {
		g.badgeSt[id] = new(controls.Badge)
	}
	return g.badgeSt[id]
}

func fillR(gtx C, c color.NRGBA, r image.Rectangle) {
	paint.FillShape(gtx.Ops, c, clip.Rect(r).Op())
}

// shortcut formats a key spec for this platform, as the commands do.
func shortcut(spec string) string {
	s, _ := controls.FormatKeys(spec, runtime.GOOS == "darwin")
	return s
}
