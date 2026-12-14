package shell

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"gioui.org/io/key"
)

// Shortcuts are written as in the web UI (frontend/src/lib/commands.ts):
// modifiers and a key joined by '+', "Mod+Shift+P". Mod is ⌘ on macOS and
// Ctrl elsewhere; Meta (Cmd, Super) is ⌘ on macOS and the Super key
// elsewhere; Ctrl, Alt (Option) and Shift are themselves. "Mod++" names the
// plus key.

// Chord is a parsed shortcut: a Gio key name and the exact modifiers.
type Chord struct {
	Name key.Name
	Mods key.Modifiers
}

// keyNames maps the web UI's lower-case key names to Gio's.
var keyNames = map[string]key.Name{
	"enter": key.NameReturn, "escape": key.NameEscape, "esc": key.NameEscape,
	"backspace": key.NameDeleteBackward, "delete": key.NameDeleteForward,
	"tab": key.NameTab, "space": key.NameSpace,
	"arrowup": key.NameUpArrow, "arrowdown": key.NameDownArrow,
	"arrowleft": key.NameLeftArrow, "arrowright": key.NameRightArrow,
	"home": key.NameHome, "end": key.NameEnd, "pageup": key.NamePageUp, "pagedown": key.NamePageDown,
	"f1": key.NameF1, "f2": key.NameF2, "f3": key.NameF3, "f4": key.NameF4, "f5": key.NameF5, "f6": key.NameF6,
	"f7": key.NameF7, "f8": key.NameF8, "f9": key.NameF9, "f10": key.NameF10, "f11": key.NameF11, "f12": key.NameF12,
}

// ParseKeys parses a shortcut for a platform (mac: Mod is ⌘).
func ParseKeys(keys string, mac bool) (Chord, error) {
	parts := strings.Split(keys, "+")
	k := parts[len(parts)-1]
	mods := parts[:len(parts)-1]
	if strings.HasSuffix(keys, "++") {
		k, mods = "+", parts[:len(parts)-2]
	}
	var c Chord
	for _, m := range mods {
		switch strings.ToLower(m) {
		case "mod":
			if mac {
				c.Mods |= key.ModCommand
			} else {
				c.Mods |= key.ModCtrl
			}
		case "cmd", "meta", "super":
			if mac {
				c.Mods |= key.ModCommand
			} else {
				c.Mods |= key.ModSuper
			}
		case "ctrl", "control":
			c.Mods |= key.ModCtrl
		case "alt", "option":
			c.Mods |= key.ModAlt
		case "shift":
			c.Mods |= key.ModShift
		default:
			return Chord{}, fmt.Errorf("unknown modifier %q in shortcut %q", m, keys)
		}
	}
	lower := strings.ToLower(k)
	switch {
	case keyNames[lower] != "":
		c.Name = keyNames[lower]
	case utf8.RuneCountInString(k) == 1 && k != " ":
		c.Name = key.Name(strings.ToUpper(k))
	default:
		return Chord{}, fmt.Errorf("unknown key %q in shortcut %q", k, keys)
	}
	return c, nil
}

// Filter is the Gio key filter that matches exactly this chord.
func (c Chord) Filter() key.Filter {
	return key.Filter{Name: c.Name, Required: c.Mods}
}

// Matches reports whether a key event is this chord: the same key and
// exactly the same modifiers (⌘P never fires on ⇧⌘P). Return and the
// keypad's Enter are one key.
func (c Chord) Matches(e key.Event) bool {
	name := e.Name
	if name == key.NameEnter {
		name = key.NameReturn
	}
	return name == c.Name && e.Modifiers == c.Mods
}

var keyGlyphs = map[key.Name]string{
	key.NameReturn: "↵", key.NameEscape: "Esc", key.NameDeleteBackward: "⌫", key.NameDeleteForward: "⌦",
	key.NameTab: "⇥", key.NameSpace: "Space",
	key.NameUpArrow: "↑", key.NameDownArrow: "↓", key.NameLeftArrow: "←", key.NameRightArrow: "→",
}

var keyWords = map[key.Name]string{
	key.NameReturn: "Enter", key.NameEscape: "Esc", key.NameDeleteBackward: "Backspace", key.NameDeleteForward: "Delete",
	key.NameTab: "Tab", key.NameSpace: "Space", key.NameHome: "Home", key.NameEnd: "End",
	key.NamePageUp: "PageUp", key.NamePageDown: "PageDown",
	key.NameUpArrow: "↑", key.NameDownArrow: "↓", key.NameLeftArrow: "←", key.NameRightArrow: "→",
}

// FormatKeys shows a shortcut as the web UI does: glyphs on macOS in the
// order ⌃⌥⇧⌘ ("⇧⌘P"), spelled out elsewhere ("Ctrl+Shift+P"). A shortcut
// that doesn't parse is shown as written.
func FormatKeys(keys string, mac bool) string {
	c, err := ParseKeys(keys, mac)
	if err != nil {
		return keys
	}
	if !mac {
		k := keyWords[c.Name]
		if k == "" {
			k = string(c.Name)
		}
		var out []string
		for _, m := range []struct {
			mod  key.Modifiers
			name string
		}{{key.ModCtrl, "Ctrl"}, {key.ModSuper, "Super"}, {key.ModAlt, "Alt"}, {key.ModShift, "Shift"}} {
			if c.Mods.Contain(m.mod) {
				out = append(out, m.name)
			}
		}
		return strings.Join(append(out, k), "+")
	}
	k := keyGlyphs[c.Name]
	if k == "" {
		k = string(c.Name)
	}
	var b strings.Builder
	for _, m := range []struct {
		mod   key.Modifiers
		glyph string
	}{{key.ModCtrl, "⌃"}, {key.ModAlt, "⌥"}, {key.ModShift, "⇧"}, {key.ModCommand, "⌘"}} {
		if c.Mods.Contain(m.mod) {
			b.WriteString(m.glyph)
		}
	}
	b.WriteString(k)
	return b.String()
}

// TerminalOwnsKey ports terminalOwnsKey (lib/commands.ts): where Ctrl is
// Flint's modifier (not macOS), a focused terminal keeps Ctrl with a letter,
// [, ] or \ and no other modifier (Ctrl+C, Ctrl+R, Ctrl+W…), except Ctrl+J
// (Toggle Terminal), and Ctrl+Shift+C / Ctrl+Shift+V (copy, paste).
func TerminalOwnsKey(c Chord, mac bool) bool {
	if mac {
		return false
	}
	n := string(c.Name)
	switch c.Mods {
	case key.ModCtrl | key.ModShift:
		return n == "C" || n == "V"
	case key.ModCtrl:
		if len(n) != 1 {
			return false
		}
		r := n[0]
		return r != 'J' && (('A' <= r && r <= 'Z') || r == '[' || r == ']' || r == '\\')
	}
	return false
}
