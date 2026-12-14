package settings

import (
	"image"
	"strconv"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"

	isettings "flint/internal/settings"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Settings ▸ Keymap (KeymapSection.tsx): every command with its shortcut;
// search, record a new chord, reset or remove it. While a chord is recorded
// the shell's dispatcher is off (shell.SetKeyCapture), so the keys pressed
// reach the recorder instead of running commands.

type keymapState struct {
	query     controls.Input
	recording string // the command whose chord is being recorded
	focus     bool   // the recorder asks for the focus at the next frame
	tag       int    // the recorder's key handler
	notice    struct{ id, text string }
}

// startRecording records a chord for the command id (or stops, when it is
// the one being recorded).
func (v *view) startRecording(id string) {
	if v.keymap.recording == id {
		v.stopRecording()
		return
	}
	v.keymap.recording, v.keymap.focus = id, true
	v.a.s.SetKeyCapture(true)
}

func (v *view) stopRecording() {
	if v.keymap.recording == "" {
		return
	}
	v.keymap.recording = ""
	v.a.s.SetKeyCapture(false)
}

// Recording is the id of the command whose chord is being recorded.
func (v *view) Recording() string { return v.keymap.recording }

// record takes the keys pressed while recording (every key: the
// dispatcher is off), over the whole tab.
func (v *view) record(gtx C, size image.Point) {
	km := &v.keymap
	if km.recording == "" {
		return
	}
	if !v.active || v.section != "keymap" {
		v.stopRecording()
		return
	}
	all := key.ModCtrl | key.ModShift | key.ModAlt | key.ModSuper | key.ModCommand
	for {
		ev, ok := gtx.Event(key.FocusFilter{Target: &km.tag},
			key.Filter{Focus: &km.tag, Optional: all},
			key.Filter{Focus: &km.tag, Name: key.NameTab, Optional: all})
		if !ok {
			break
		}
		switch e := ev.(type) {
		case key.FocusEvent:
			if !e.Focus && !km.focus {
				v.stopRecording() // onBlur
			}
		case key.Event:
			if e.State == key.Press {
				v.recordKey(e)
			}
		}
	}
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &km.tag)
	if km.focus && km.recording != "" {
		km.focus = false
		gtx.Execute(key.FocusCmd{Tag: &km.tag})
	}
}

// recordKey handles one key press while recording.
func (v *view) recordKey(e key.Event) {
	km := &v.keymap
	if e.Name == key.NameEscape && e.Modifiers == 0 {
		v.stopRecording()
		return
	}
	keys := keysFromEvent(e, v.a.s.Mac)
	if keys == "" {
		return
	}
	cmd, ok := v.a.s.Commands.Get(km.recording)
	v.stopRecording()
	if ok {
		v.setKeys(cmd, &keys)
	}
}

// setKeys sets (nil: resets) a command's shortcut and says which other
// commands show the same keys.
func (v *view) setKeys(cmd shell.Command, keys *string) {
	a := v.a
	mac := a.s.Mac
	next := withOverride(a.cur.Keymap, cmd, keys, mac)
	a.update(func(s *isettings.Settings) { s.Keymap = next })
	v.keymap.notice.id, v.keymap.notice.text = "", ""
	if keys != nil && *keys != "" {
		if clash := keyConflicts(*keys, cmd.ID, a.s.Commands.List(), next, mac); len(clash) > 0 {
			v.keymap.notice.id = cmd.ID
			v.keymap.notice.text = shell.FormatKeys(*keys, mac) + " is also bound to " + titles(clash)
		}
	}
}

func titles(cmds []shell.Command) string {
	t := make([]string, len(cmds))
	for i, c := range cmds {
		t[i] = c.Title
	}
	return strings.Join(t, ", ")
}

func (v *view) keymapPage() []layout.Widget {
	a := v.a
	mac := a.s.Mac
	keymap := a.cur.Keymap
	commands := sortCommands(a.s.Commands.List())
	byKeys := map[string][]shell.Command{}
	for _, c := range commands {
		if k := shownKeys(c, keymap); k != "" {
			ck, _ := canonicalKeys(k, mac)
			byKeys[ck] = append(byKeys[ck], c)
		}
	}
	rows := filterCommands(commands, keymap, v.keymap.query.Text(), mac)
	overrides := len(keymap)
	reset := "Reset All"
	if overrides > 0 {
		reset += " (" + strconv.Itoa(overrides) + ")"
	}
	note := "Click a shortcut and press the new keys; Esc cancels. "
	if mac {
		note += "Keys of the macOS menu (⌘Q, ⌘C, ⌘V, ⌘O, ⌘,) stay with the menu."
	} else {
		note += "Ctrl+C, Ctrl+V, Ctrl+X, Ctrl+Z and Ctrl+A stay with text fields, and plain Ctrl+letter keys in a terminal go to the shell."
	}
	out := []layout.Widget{
		v.h2("Keymap"),
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return v.keymap.query.Layout(gtx, v.k, controls.InputProps{Size: controls.SM, Icon: "search",
						Placeholder: "Search actions or shortcuts (e.g. push, " + shell.FormatKeys("Mod+K", mac) + ")…"})
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(v.button("keymap.resetAll", reset, controls.Plain, overrides == 0, func() {
					a.update(func(s *isettings.Settings) { s.Keymap = map[string]string{} })
				})),
			)
		},
		v.note(note),
	}
	category := "\x00"
	for _, cmd := range rows {
		if cmd.Category != category {
			category = cmd.Category
			title := category
			if title == "" {
				title = "Other"
			}
			out = append(out, v.keymapCategory(strings.ToUpper(title)))
		}
		keys := shownKeys(cmd, keymap)
		var shared []shell.Command
		if keys != "" {
			ck, _ := canonicalKeys(keys, mac)
			for _, c := range byKeys[ck] {
				if c.ID != cmd.ID {
					shared = append(shared, c)
				}
			}
		}
		out = append(out, v.keymapRow(cmd, keys, shared, isOverridden(cmd, keymap, mac)))
	}
	if len(rows) == 0 {
		out = append(out, v.note("No matching actions"))
	}
	return out
}

func (v *view) keymapCategory(title string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 14, Bottom: 4}.Layout(gtx, func(gtx C) D {
			return v.k.Text(gtx, title, controls.TextStyle{Size: 11, Weight: 600, Color: v.c("--fg-faint")})
		})
	}
}

// keymapRow is one command: its title (• when changed), its chord, reset and
// remove, and the commands sharing the keys.
func (v *view) keymapRow(cmd shell.Command, keys string, shared []shell.Command, changed bool) layout.Widget {
	mac := v.a.s.Mac
	return func(gtx C) D {
		return layout.Inset{Top: 2, Bottom: 2, Left: 6, Right: 6}.Layout(gtx, func(gtx C) D {
			line := func(gtx C) D {
				// Flex lays out the rigid children first: the title is
				// centred in the chord's height.
				rowH := gtx.Dp(30)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						gtx.Constraints.Min.Y = rowH
						d := layout.W.Layout(gtx, func(gtx C) D {
							gtx.Constraints.Min.Y = 0 // W keeps Min.Y: the label would sit at the top
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return v.k.Text(gtx, cmd.Title, controls.TextStyle{Size: 13}) }),
								layout.Rigid(func(gtx C) D {
									if !changed {
										return D{}
									}
									return v.k.Text(gtx, " •", controls.TextStyle{Size: 13, Color: v.c("--accent")})
								}),
							)
						})
						return D{Size: image.Pt(gtx.Constraints.Max.X, d.Size.Y)}
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						w := gtx.Dp(190)
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = 0, w
						d := v.chord(gtx, cmd, keys)
						rowH = max(rowH, d.Size.Y)
						return D{Size: image.Pt(w, d.Size.Y), Baseline: d.Baseline}
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(64), gtx.Dp(64)
						return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								if !changed {
									return D{}
								}
								to := "no shortcut"
								if cmd.Keys != "" {
									to = shell.FormatKeys(cmd.Keys, mac)
								}
								return v.iconButton("keymap.reset."+cmd.ID, "reset", "Reset to "+to, func() { v.setKeys(cmd, nil) })(gtx)
							}),
							layout.Rigid(func(gtx C) D {
								if !isRebindable(cmd) || keys == "" {
									return D{}
								}
								none := ""
								return v.iconButton("keymap.remove."+cmd.ID, "close", "Remove the shortcut", func() { v.setKeys(cmd, &none) })(gtx)
							}),
						)
					}),
				)
			}
			var under layout.Widget
			switch {
			case v.keymap.notice.id == cmd.ID:
				text := v.keymap.notice.text
				under = func(gtx C) D {
					return v.k.Text(gtx, text, controls.TextStyle{Size: 11.5, Color: v.c("--warn"), Wrap: true})
				}
			case len(shared) > 0:
				text := "Also: " + titles(shared)
				under = func(gtx C) D {
					return v.k.Text(gtx, text, controls.TextStyle{Size: 11.5, Color: v.c("--fg-muted"), Wrap: true})
				}
			}
			if under == nil {
				return line(gtx)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(line),
				layout.Rigid(func(gtx C) D { return layout.Inset{Bottom: 3}.Layout(gtx, under) }))
		})
	}
}

// chord is the shortcut: a button that records a new one, or the fixed
// editor-owned keys.
func (v *view) chord(gtx C, cmd shell.Command, keys string) D {
	mac := v.a.s.Mac
	if !isRebindable(cmd) {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if keys == "" {
					return D{}
				}
				return v.k.Kbd(gtx, shell.FormatKeys(keys, mac), controls.KbdProps{})
			}),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				return v.k.Text(gtx, "editor", controls.TextStyle{Size: 12, Color: v.c("--fg-muted")})
			}),
		)
	}
	label, variant := "—", controls.Ghost
	switch {
	case v.keymap.recording == cmd.ID:
		label, variant = "Press keys…", controls.Tint
	case keys != "":
		label = shell.FormatKeys(keys, mac)
	}
	b := get[controls.Button](v, "keymap.chord."+cmd.ID)
	d := b.Layout(gtx, v.k, controls.ButtonProps{Label: label, Variant: variant, Size: controls.SM})
	if b.Hovered() {
		v.a.s.Tooltip("Click, then press the new shortcut")
	}
	if b.Clicked() {
		v.startRecording(cmd.ID)
		v.a.s.Invalidate()
	}
	return d
}

// iconButton is a small ghost icon button with a tooltip.
func (v *view) iconButton(id, icon, tip string, onClick func()) layout.Widget {
	return func(gtx C) D {
		b := get[controls.IconButton](v, id)
		d := b.Layout(gtx, v.k, controls.IconButtonProps{Icon: icon, Variant: controls.Ghost, Size: controls.SM})
		if b.Hovered() {
			v.a.s.Tooltip(tip)
		}
		if b.Clicked() {
			onClick()
			v.a.s.Invalidate()
		}
		return d
	}
}
