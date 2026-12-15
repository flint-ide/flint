package shell

import (
	"image"
	"path/filepath"
	"slices"

	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/hand"
)

// Welcome is what the editor area shows with no tab open
// (components/layout/Welcome.tsx): the logo; without a folder, "Open
// folder…" and the recent folders; with one, the "Work with agents"
// starting points areas add; the main shortcuts; "Check installed tools…".
// The workspace area fills in the folder parts, others add actions.
type Welcome struct {
	// HasFolder reports whether a folder is open.
	HasFolder func() bool
	// OpenFolder picks a folder and opens it.
	OpenFolder func()
	// Recent are the recent folders (called each frame: return a cached
	// list); OpenRecent opens one.
	Recent     func() []string
	OpenRecent func(path string)
	// CheckTools opens the tool check (Help ▸ Check Tools…); nil hides it.
	CheckTools func()

	actions []*welcomeAction
	open    widget.Clickable
	tools   widget.Clickable
	recent  map[string]*widget.Clickable
}

// WelcomeAction is a "Work with agents" entry, shown while a folder is open.
type WelcomeAction struct {
	Label, Detail string
	Order         int
	When          func() bool
	Run           func()
}

type welcomeAction struct {
	WelcomeAction
	click widget.Clickable
}

// Welcome returns the welcome screen, for areas to fill in.
func (s *Shell) Welcome() *Welcome { return &s.welcome }

// AddAction adds a "Work with agents" entry.
func (w *Welcome) AddAction(a WelcomeAction) {
	w.actions = append(w.actions, &welcomeAction{WelcomeAction: a})
	slices.SortStableFunc(w.actions, func(x, y *welcomeAction) int { return x.Order - y.Order })
}

// welcomeShortcuts are the web UI's (SHORTCUTS in Welcome.tsx).
var welcomeShortcuts = [][2]string{
	{"Mod+P", "Go to file"},
	{"Mod+Shift+F", "Find in files"},
	{"Mod+K", "Commit"},
	{"Mod+Shift+K", "Push"},
	{"Mod+J", "Terminal ↔ last file"},
	{"Mod+[ / Mod+]", "Back / forward"},
	{"Mod+N", "New SQL console"},
	{"Mod+Enter", "Run statement"},
	{"Mod+B", "Toggle sidebar"},
}

func (w *Welcome) layout(gtx C, s *Shell) D {
	FillMax(gtx, s.Color("--bg-editor"))
	hasFolder := w.HasFolder != nil && w.HasFolder()
	if w.open.Clicked(gtx) && w.OpenFolder != nil {
		w.OpenFolder()
	}
	if w.tools.Clicked(gtx) && w.CheckTools != nil {
		w.CheckTools()
	}
	var rows []layout.FlexChild
	gap := func(h float32) layout.FlexChild { return layout.Rigid(layout.Spacer{Height: dp(h)}.Layout) }
	rows = append(rows, layout.Rigid(func(gtx C) D {
		l := material.Label(s.Mat, s.Mat.TextSize*44/13, "flint")
		l.Font.Weight = 800
		l.Color = s.Color("--fg-faint")
		return l.Layout(gtx)
	}), gap(28))
	if !hasFolder {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			b := material.Button(s.Mat, &w.open, "Open folder…")
			b.Background, b.Color = s.Color("--accent"), s.Color("--accent-fg")
			return hand.Over(gtx, b.Layout)
		}))
		if w.Recent != nil {
			if w.recent == nil {
				w.recent = map[string]*widget.Clickable{}
			}
			for _, p := range w.Recent() {
				c := w.recent[p]
				if c == nil {
					c = new(widget.Clickable)
					w.recent[p] = c
				}
				if c.Clicked(gtx) && w.OpenRecent != nil {
					w.OpenRecent(p)
				}
				rows = append(rows, gap(6), layout.Rigid(func(gtx C) D {
					return hand.Layout(gtx, c, func(gtx C) D {
						return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return s.Label(gtx, filepath.Base(p), "--fg") }),
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Left: dp(6)}.Layout(gtx, func(gtx C) D { return s.Caption(gtx, p, "--fg-muted") })
							}))
					})
				}))
			}
		}
		rows = append(rows, gap(28))
	} else {
		var shown []*welcomeAction
		for _, a := range w.actions {
			if available(a.When) {
				shown = append(shown, a)
			}
		}
		if len(shown) > 0 {
			rows = append(rows, layout.Rigid(func(gtx C) D { return s.Caption(gtx, "Work with agents", "--fg-muted") }), gap(6))
			for _, a := range shown {
				if a.click.Clicked(gtx) && a.Run != nil {
					a.Run()
				}
				rows = append(rows, layout.Rigid(func(gtx C) D {
					return hand.Layout(gtx, &a.click, func(gtx C) D {
						return layout.Inset{Top: dp(4), Bottom: dp(4)}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return s.Label(gtx, a.Label, "--fg") }),
								layout.Rigid(func(gtx C) D { return s.Caption(gtx, a.Detail, "--fg-muted") }))
						})
					})
				}))
			}
			rows = append(rows, gap(28))
		}
	}
	for _, sc := range welcomeShortcuts {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(300)
			gtx.Constraints.Max.X = gtx.Constraints.Min.X
			return layout.Inset{Bottom: dp(6)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return s.Label(gtx, sc[1], "--fg-muted") }),
					layout.Flexed(1, func(gtx C) D {
						l := material.Body2(s.Mat, s.formatKeyList(sc[0]))
						l.Color = s.Color("--fg-muted")
						l.Alignment = text.End
						l.MaxLines = 1
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return l.Layout(gtx)
					}))
			})
		}))
	}
	if w.CheckTools != nil {
		rows = append(rows, gap(20), layout.Rigid(func(gtx C) D {
			return hand.Layout(gtx, &w.tools, func(gtx C) D { return s.Label(gtx, "Check installed tools…", "--accent") })
		}))
	}
	return layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, rows...)
	})
}

// formatKeyList formats "Mod+[ / Mod+]" part by part.
func (s *Shell) formatKeyList(keys string) string {
	parts := splitKeyList(keys)
	for i, p := range parts {
		parts[i] = s.FormatKeys(p)
	}
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " / "
		}
		out += p
	}
	return out
}

func splitKeyList(keys string) []string {
	var out []string
	for _, p := range regexpSlash.Split(keys, -1) {
		out = append(out, p)
	}
	return out
}
