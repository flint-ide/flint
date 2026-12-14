package controls

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/op"
	"gioui.org/unit"
)

// kbdSymbols are the key glyphs the kit's Kbd draws as icons (KEY_ICONS in
// @wunderui/react), by icon name.
var kbdSymbols = map[rune]string{
	'⌘': "command", '⇧': "shift", '⌥': "option", '⌃': "chevronUp",
	'↑': "arrowUp", '↓': "arrowDown", '←': "arrowLeft", '→': "arrowRight",
	'↵': "enter", '⏎': "enter", '⌫': "backspace", '⇥': "tabKey",
}

// tooltipKey is the key cap colour inside a tooltip (--bg-tooltip-key, a fixed
// dark of the kit).
var tooltipKey = color.NRGBA{R: 0x3a, G: 0x3c, B: 0x40, A: 0xff}

// KbdProps say how a key cap looks.
type KbdProps struct {
	// Small is the 18 dp cap with 10 px text used in menu rows (.dd-item kbd).
	Small bool
	// OnDark is the cap inside a tooltip (tone "tooltip"): 18 dp, semibold,
	// white on a dark key colour.
	OnDark bool
}

// Kbd draws a key cap with text (the kit's Kbd): 22 dp high, at least 22 wide,
// 4 px corners, 1 px --border border on --bg-hover, 11 px medium text in the
// secondary colour. The glyphs ⌘ ⇧ ⌥ ⌃ ↑ ↓ ← → ↵ ⌫ ⇥ are drawn as icons.
func (k *Kit) Kbd(gtx C, text string, p KbdProps) D {
	h, minW, padX, size, wgt := gtx.Dp(22), gtx.Dp(22), gtx.Dp(6), 11, font.Medium
	bg, border, fg := k.C("--bg-hover"), k.C("--border"), mix(k.C("--fg"), k.C("--fg-muted"), 0.28)
	switch {
	case p.OnDark:
		h, minW, padX, size, wgt = gtx.Dp(18), gtx.Dp(18), gtx.Dp(5), 12, font.SemiBold
		bg, border, fg = tooltipKey, tooltipKey, white
	case p.Small:
		h, minW, size = gtx.Dp(18), gtx.Dp(18), 10
		border = k.C("--border")
	}
	ts := TextStyle{Size: unit.Sp(size), Weight: wgt, Color: fg}
	glyph := unit.Dp(float32(size) * 1.1)
	// Split into runs of text and symbols and measure.
	type part struct {
		text string
		icon string
		w    int
	}
	var parts []part
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			s := run.String()
			parts = append(parts, part{text: s, w: k.TextWidth(gtx, s, ts)})
			run.Reset()
		}
	}
	for _, r := range text {
		if name, ok := kbdSymbols[r]; ok {
			flush()
			parts = append(parts, part{icon: name, w: gtx.Dp(glyph)})
			continue
		}
		run.WriteRune(r)
	}
	flush()
	cw := 0
	for _, pt := range parts {
		cw += pt.w
	}
	w := max(cw+2*padX, minW)
	box := image.Rect(0, 0, w, h)
	surface(gtx, box, gtx.Dp(4), bg, border)
	x := (w - cw) / 2
	for _, pt := range parts {
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		center(gtx, image.Pt(pt.w, h), func(gtx C) D {
			if pt.icon != "" {
				return iconsLayout(gtx, pt.icon, glyph, fg, 2.25)
			}
			return k.Text(gtx, pt.text, ts)
		})
		st.Pop()
		x += pt.w
	}
	return D{Size: box.Size()}
}

// Keys draws one cap per element, 4 dp apart (the kit's KbdGroup / ui Keys).
func (k *Kit) Keys(gtx C, keys []string, p KbdProps) D {
	x, h := 0, 0
	for i, key := range keys {
		if i > 0 {
			x += gtx.Dp(4)
		}
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		d := k.Kbd(gtx, key, p)
		st.Pop()
		x += d.Size.X
		h = max(h, d.Size.Y)
	}
	return D{Size: image.Pt(x, h)}
}

// FormatKeys turns a Flint shortcut such as "Mod+Shift+P" into what the UI
// shows: on macOS "⇧⌘P" (modifiers in the order ⌃⌥⇧⌘), elsewhere
// "Ctrl+Shift+P" (frontend/src/lib/commands.ts formatKeys; "Mod" is ⌘ on macOS
// and Ctrl elsewhere, and Cmd/Meta/Super is "Super" off macOS). Key names:
// Enter ↵, Backspace ⌫, Tab ⇥ and the arrows as glyphs on macOS, words (Esc,
// Enter, …) elsewhere, arrows always as glyphs. An unknown modifier gives ok=false.
func FormatKeys(spec string, mac bool) (string, bool) {
	var key string
	var mods []string
	if strings.HasSuffix(spec, "++") {
		key, mods = "+", strings.Split(strings.TrimSuffix(spec, "++"), "+")
	} else {
		parts := strings.Split(spec, "+")
		key, mods = parts[len(parts)-1], parts[:len(parts)-1]
	}
	var ctrl, meta, alt, shift bool
	for _, m := range mods {
		switch strings.ToLower(m) {
		case "mod":
			if mac {
				meta = true
			} else {
				ctrl = true
			}
		case "cmd", "meta", "super":
			meta = true
		case "ctrl", "control":
			ctrl = true
		case "alt", "option":
			alt = true
		case "shift":
			shift = true
		case "":
			if len(mods) == 1 && mods[0] == "" {
				continue
			}
			return "", false
		default:
			return "", false
		}
	}
	lk := strings.ToLower(key)
	arrows := map[string]string{"arrowup": "↑", "arrowdown": "↓", "arrowleft": "←", "arrowright": "→"}
	if !mac {
		words := map[string]string{
			"enter": "Enter", "escape": "Esc", "backspace": "Backspace", "delete": "Delete", "tab": "Tab", "space": "Space",
			"home": "Home", "end": "End", "pageup": "PageUp", "pagedown": "PageDown",
		}
		name, ok := arrows[lk]
		if !ok {
			name, ok = words[lk]
		}
		if !ok {
			name = strings.ToUpper(key)
		}
		var out []string
		for _, m := range []struct {
			on   bool
			name string
		}{{ctrl, "Ctrl"}, {meta, "Super"}, {alt, "Alt"}, {shift, "Shift"}} {
			if m.on {
				out = append(out, m.name)
			}
		}
		return strings.Join(append(out, name), "+"), true
	}
	glyphs := map[string]string{
		"enter": "↵", "escape": "Esc", "backspace": "⌫", "delete": "⌦", "tab": "⇥", "space": "Space",
		"arrowup": "↑", "arrowdown": "↓", "arrowleft": "←", "arrowright": "→",
	}
	name, ok := glyphs[lk]
	if !ok {
		name = strings.ToUpper(key)
	}
	var sb strings.Builder
	for _, m := range []struct {
		on bool
		g  string
	}{{ctrl, "⌃"}, {alt, "⌥"}, {shift, "⇧"}, {meta, "⌘"}} {
		if m.on {
			sb.WriteString(m.g)
		}
	}
	sb.WriteString(name)
	return sb.String(), true
}
