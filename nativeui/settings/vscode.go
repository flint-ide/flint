package settings

import (
	"image"
	"strconv"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	isettings "flint/internal/settings"
	"flint/internal/vscodeimport"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// "Import from VS Code…" (store/vscodeImport.ts, ImportVSCodeDialog.tsx):
// pick an editor (VS Code, Cursor, VSCodium), preview what Go would change,
// and save only when the user confirms. Go keeps the previewed plan; Apply
// names it by id, so what is saved is what was shown. The web UI shows it in
// a modal over the window; here it is a modal over the Settings tab, which
// opens at its Import page.

type importState struct {
	open bool
	// sources is nil until the editors were looked for.
	sources     []vscodeimport.Source
	looked      bool
	plan        *vscodeimport.Plan
	busy        bool
	err         string
	seq         int
	showSkipped bool
	list        widget.List
}

// OpenImport opens the dialog and previews the first editor found.
func (a *Area) OpenImport() {
	a.Open("import")
	a.imp = importState{open: true, busy: true}
	a.imp.list.Axis = layout.Vertical
	a.imp.seq++
	seq := a.imp.seq
	shell.Go(a.s, a.b.Sources, func(sources []vscodeimport.Source, err error) {
		if seq != a.imp.seq {
			return
		}
		a.imp.busy = false
		if err != nil {
			a.imp.err = err.Error()
			return
		}
		a.imp.sources, a.imp.looked = sources, true
		if len(sources) > 0 {
			a.previewImport(sources[0].ID)
		}
	})
}

// previewImport reads the chosen editor's files; nothing is written.
func (a *Area) previewImport(sourceID string) {
	a.imp.busy, a.imp.err, a.imp.plan = true, "", nil
	a.imp.seq++
	seq := a.imp.seq
	shell.Go(a.s, func() (vscodeimport.Plan, error) { return a.b.Preview(sourceID) }, func(p vscodeimport.Plan, err error) {
		if seq != a.imp.seq || !a.imp.open {
			return
		}
		a.imp.busy = false
		if err != nil {
			a.imp.err = err.Error()
			return
		}
		a.imp.plan = &p
	})
}

// applyImport saves the previewed plan through Go's settings validation and
// applies it: pending edits are written first, so the import builds on them.
func (a *Area) applyImport() {
	plan := a.imp.plan
	if plan == nil || a.imp.busy {
		return
	}
	a.imp.busy, a.imp.err = true, ""
	a.imp.seq++
	seq := a.imp.seq
	a.Flush()
	a.enqueue(func(done func()) {
		shell.Go(a.s, func() (isettings.Settings, error) { return a.b.Apply(plan.ID) }, func(saved isettings.Settings, err error) {
			defer done()
			if seq != a.imp.seq {
				return
			}
			if err != nil {
				a.imp.busy, a.imp.err = false, err.Error()
				return
			}
			a.replace(saved)
			a.CloseImport()
			n := len(plan.Items)
			what := "settings"
			if n == 1 {
				what = "setting"
			}
			a.s.Toast("Imported "+strconv.Itoa(n)+" "+what+" from "+plan.Source.Name, shell.ToastInfo)
		})
	})
}

// CloseImport closes the dialog.
func (a *Area) CloseImport() {
	a.imp.seq++
	a.imp.open, a.imp.busy = false, false
}

// importedKeymap is the keymap after the import: the imported shortcuts
// over the user's own.
func importedKeymap(items []vscodeimport.Item, cur map[string]string) map[string]string {
	next := cloneMap(cur)
	for _, it := range items {
		if it.Kind == vscodeimport.KindKeybinding {
			next[it.Target] = it.Value
		}
	}
	return next
}

// commandTitle is a command's title, the id when Flint doesn't know it.
func commandTitle(id string, list []shell.Command) string {
	for _, c := range list {
		if c.ID == id {
			return c.Title
		}
	}
	return id
}

// keybindingNote is the shortcut as shown plus the commands that would
// share it.
func keybindingNote(it vscodeimport.Item, list []shell.Command, keymap map[string]string, mac bool) string {
	keys := shell.FormatKeys(it.Value, mac)
	if clash := keyConflicts(it.Value, it.Target, list, keymap, mac); len(clash) > 0 {
		return keys + " — also " + titles(clash)
	}
	return keys
}

func (v *view) layoutImportDialog(gtx C, size image.Point) {
	a := v.a
	imp := &a.imp
	shell.Fill(gtx, scrim(v.c("--bg")), image.Rectangle{Max: size})
	v.block(gtx, image.Rectangle{Max: size})
	w := min(size.X-gtx.Dp(48), gtx.Dp(640))
	h := min(size.Y-gtx.Dp(48), gtx.Dp(560))
	if w <= 0 || h <= 0 {
		return
	}
	off := image.Pt((size.X-w)/2, (size.Y-h)/2)
	g := gtx
	g.Constraints = layout.Exact(image.Pt(w, h))
	stack := opPush(g, off)
	defer stack.Pop()
	shell.Card(g, v.c("--bg-raised"), v.c("--border"), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		return layout.UniformInset(18).Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
						return v.k.Text(gtx, "Import from VS Code", controls.TextStyle{Size: 15, Weight: 600})
					})
				}),
				layout.Rigid(v.muted("Flint reads your editor's settings.json, keybindings.json and color theme. Nothing changes until you click Import; afterwards everything can be changed in Settings.")),
				layout.Rigid(func(gtx C) D {
					if !imp.looked || len(imp.sources) < 2 {
						return D{}
					}
					return layout.Inset{Top: 10}.Layout(gtx, v.importSources)
				}),
				layout.Flexed(1, func(gtx C) D {
					return layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, v.importList)
				}),
				layout.Rigid(func(gtx C) D {
					if imp.err == "" {
						return D{}
					}
					return layout.Inset{Bottom: 8}.Layout(gtx, v.errorText(imp.err))
				}),
				layout.Rigid(func(gtx C) D {
					label := "Import"
					if imp.busy && imp.plan != nil {
						label = "Importing…"
					}
					return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
						layout.Rigid(v.button("import.cancel", "Cancel", controls.Plain, false, a.CloseImport)),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(v.button("import.apply", label, controls.Primary, imp.busy || imp.plan == nil || len(imp.plan.Items) == 0, a.applyImport)),
					)
				}),
			)
		})
	})
}

func (v *view) importSources(gtx C) D {
	imp := &v.a.imp
	seg := get[controls.Segment](v, "import.source")
	if imp.plan != nil {
		seg.Value = imp.plan.Source.ID
	}
	opts := make([]controls.SegmentOption, len(imp.sources))
	for i, s := range imp.sources {
		opts[i] = controls.SegmentOption{Value: s.ID, Label: s.Name, Disabled: imp.busy}
	}
	d := seg.Layout(gtx, v.k, controls.SegmentProps{Options: opts, Size: controls.SegSM})
	if seg.Changed() {
		v.a.previewImport(seg.Value)
	}
	return d
}

// importList is what would change, by group, then what is skipped.
func (v *view) importList(gtx C) D {
	a := v.a
	imp := &a.imp
	var rows []layout.Widget
	switch {
	case imp.looked && len(imp.sources) == 0:
		rows = append(rows, v.muted("No VS Code, Cursor or VSCodium settings were found in your home folder."))
	case imp.busy && imp.plan == nil:
		rows = append(rows, v.muted("Reading…"))
	case imp.plan != nil && len(imp.plan.Items) == 0:
		rows = append(rows, v.muted("Nothing to import from "+imp.plan.Source.Name+"."))
	}
	if p := imp.plan; p != nil {
		cmds := a.s.Commands.List()
		next := importedKeymap(p.Items, a.cur.Keymap)
		for _, g := range groupByKind(p.Items, func(it vscodeimport.Item) string { return it.Kind }) {
			rows = append(rows, v.groupTitle(g.Title))
			for _, it := range g.Entries {
				value, target := it.Value, it.Target
				if it.Kind == vscodeimport.KindKeybinding {
					value = keybindingNote(it, cmds, next, a.s.Mac)
					target = commandTitle(it.Target, cmds)
				}
				rows = append(rows, v.importRow(true, it.Name, value, target))
			}
		}
		if len(p.Skipped) > 0 {
			chevron := "chevronRight"
			if imp.showSkipped {
				chevron = "chevronDown"
			}
			label := "Skipped (" + strconv.Itoa(len(p.Skipped)) + ")"
			rows = append(rows, func(gtx C) D {
				gtx.Constraints.Min.X = 0
				b := get[controls.Button](v, "import.skipped")
				d := b.Layout(gtx, v.k, controls.ButtonProps{Label: label, Icon: chevron, Variant: controls.Ghost, Size: controls.SM})
				if b.Clicked() {
					imp.showSkipped = !imp.showSkipped
					a.s.Invalidate()
				}
				return d
			})
			if imp.showSkipped {
				for _, g := range groupByKind(p.Skipped, func(s vscodeimport.Skipped) string { return s.Kind }) {
					rows = append(rows, v.groupTitle(g.Title))
					for _, s := range g.Entries {
						rows = append(rows, v.importRow(false, s.Name, "", s.Reason))
					}
				}
			}
		}
	}
	return material.List(a.s.Mat, &imp.list).Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
}

func (v *view) groupTitle(t string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 10, Bottom: 4}.Layout(gtx, func(gtx C) D {
			return v.k.Text(gtx, t, controls.TextStyle{Size: 12, Weight: 600, Color: v.c("--fg-muted")})
		})
	}
}

// importRow is one entry: a dot (green when it is imported), the VS Code
// name, the value Flint gets and where it goes (or why it is skipped).
func (v *view) importRow(ok bool, name, value, target string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
			dot := v.c("--fg-faint")
			if ok {
				dot = v.c("--ok")
			}
			third := gtx.Constraints.Max.X / 3
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					s := gtx.Dp(8)
					shell.FillRRect(gtx, dot, image.Rect(0, 0, s, s), s/2)
					return D{Size: image.Pt(s+gtx.Dp(8), s)}
				}),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X, gtx.Constraints.Max.X = third, third
					return v.k.Text(gtx, name, controls.TextStyle{Size: 12, Mono: true})
				}),
				layout.Flexed(1, func(gtx C) D {
					if value == "" {
						return v.k.Text(gtx, target, controls.TextStyle{Size: 12, Color: v.c("--fg-muted"), Wrap: true})
					}
					return layout.Flex{}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D { return v.k.Text(gtx, value, controls.TextStyle{Size: 12}) }),
						layout.Flexed(1, func(gtx C) D {
							return v.k.Text(gtx, target, controls.TextStyle{Size: 12, Color: v.c("--fg-muted")})
						}),
					)
				}),
			)
		})
	}
}
