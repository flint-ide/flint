package terminal

import (
	"unicode"
	"unicode/utf8"

	"charm.land/cvt"
	"gioui.org/io/key"
)

// keyKind is what a key press does in the terminal.
type keyKind uint8

const (
	keyIgnore       keyKind = iota // not the terminal's: nothing happens
	keyConsume                     // handled, nothing to do (copy with no selection)
	keySendKey                     // send key, encoded for the program's modes
	keySendText                    // send text as it is
	keyCopy                        // copy the selection
	keyPaste                       // paste the clipboard
	keyScrollTop                   // scroll to the top of the scrollback
	keyScrollBottom                // scroll to the bottom
	keyClear                       // clear the scrollback (⌘K)
)

type keyAction struct {
	kind keyKind
	key  cvt.KeyPressEvent
	text string
}

// newlineSequence is what Shift+Enter sends: ESC CR (Meta+Enter), a newline
// in claude / codex prompts (frontend lib/terminalKeys.ts NEWLINE_SEQUENCE).
const newlineSequence = "\x1b\r"

// translateKey decides what a key press does, following Flint's xterm.js
// terminal (frontend lib/terminalKeys.ts and TerminalView.tsx):
//
//   - Shift+Enter sends ESC CR.
//   - Not on macOS, Ctrl+Shift+C copies (and does nothing without a
//     selection) and Ctrl+Shift+V pastes; Ctrl+C stays an interrupt.
//   - On macOS, ⌘← and ⌘→ send Ctrl+A and Ctrl+E (start and end of line),
//     ⌘↑ and ⌘↓ scroll to the top and bottom, ⌘K clears the scrollback.
//     The web UI copies and pastes with ⌘C and ⌘V through the Edit menu; a
//     native window has no Edit menu here, so the widget does it. Other ⌘
//     shortcuts are left to the app, and Option composes characters (xterm's
//     macOptionIsMeta is false in Flint) so Option+key is left to text input.
//   - Other keys go through cvt's key encoder; typed text arrives as
//     key.EditEvent and is not handled here.
func translateKey(e key.Event, mac, hasSelection bool) keyAction {
	mods := e.Modifiers
	only := func(m key.Modifiers) bool { return mods == m }
	if e.Name == key.NameReturn || e.Name == key.NameEnter {
		if only(key.ModShift) {
			return keyAction{kind: keySendText, text: newlineSequence}
		}
	}
	if mac {
		if only(key.ModCommand) {
			switch e.Name {
			case "C":
				if hasSelection {
					return keyAction{kind: keyCopy}
				}
				return keyAction{kind: keyConsume}
			case "V":
				return keyAction{kind: keyPaste}
			case "K":
				return keyAction{kind: keyClear}
			case key.NameLeftArrow:
				return keyAction{kind: keySendText, text: "\x01"}
			case key.NameRightArrow:
				return keyAction{kind: keySendText, text: "\x05"}
			case key.NameUpArrow:
				return keyAction{kind: keyScrollTop}
			case key.NameDownArrow:
				return keyAction{kind: keyScrollBottom}
			}
		}
		if mods.Contain(key.ModCommand) {
			return keyAction{kind: keyIgnore}
		}
		if mods&key.ModAlt != 0 && mods&key.ModCtrl == 0 && utf8.RuneCountInString(string(e.Name)) == 1 {
			return keyAction{kind: keyIgnore} // Option composes
		}
	} else if only(key.ModCtrl | key.ModShift) {
		switch e.Name {
		case "C":
			if hasSelection {
				return keyAction{kind: keyCopy}
			}
			return keyAction{kind: keyConsume}
		case "V":
			return keyAction{kind: keyPaste}
		}
	}
	if k, ok := encodeKey(e); ok {
		return keyAction{kind: keySendKey, key: k}
	}
	return keyAction{kind: keyIgnore}
}

// specialKeys maps Gio's names of non-text keys to cvt's key codes.
var specialKeys = map[key.Name]rune{
	key.NameLeftArrow: cvt.KeyLeft, key.NameRightArrow: cvt.KeyRight,
	key.NameUpArrow: cvt.KeyUp, key.NameDownArrow: cvt.KeyDown,
	key.NameReturn: cvt.KeyEnter, key.NameEnter: cvt.KeyEnter,
	key.NameEscape: cvt.KeyEscape, key.NameHome: cvt.KeyHome, key.NameEnd: cvt.KeyEnd,
	key.NameDeleteBackward: cvt.KeyBackspace, key.NameDeleteForward: cvt.KeyDelete,
	key.NamePageUp: cvt.KeyPgUp, key.NamePageDown: cvt.KeyPgDown, key.NameTab: cvt.KeyTab,
	key.NameF1: cvt.KeyF1, key.NameF2: cvt.KeyF2, key.NameF3: cvt.KeyF3, key.NameF4: cvt.KeyF4,
	key.NameF5: cvt.KeyF5, key.NameF6: cvt.KeyF6, key.NameF7: cvt.KeyF7, key.NameF8: cvt.KeyF8,
	key.NameF9: cvt.KeyF9, key.NameF10: cvt.KeyF10, key.NameF11: cvt.KeyF11, key.NameF12: cvt.KeyF12,
}

// encodeKey converts a Gio key press to cvt's key event (the spike's mapKey):
// non-text keys with any modifiers, and Ctrl or Alt chords of a character.
// Plain characters and Shift+character come as text (key.EditEvent).
//
// TODO(keys): Insert and the keypad have no key.Name in Gio v0.10.3, so
// they are not sent. cvt has no Kitty keyboard protocol, CSI u or
// modifyOtherKeys (its own TODO).
func encodeKey(e key.Event) (cvt.KeyPressEvent, bool) {
	var m cvt.KeyMod
	if e.Modifiers.Contain(key.ModCtrl) {
		m |= cvt.ModCtrl
	}
	if e.Modifiers.Contain(key.ModShift) {
		m |= cvt.ModShift
	}
	if e.Modifiers.Contain(key.ModAlt) {
		m |= cvt.ModAlt
	}
	if c, ok := specialKeys[e.Name]; ok {
		return cvt.KeyPressEvent{Code: c, Mod: m}, true
	}
	if e.Name == key.NameSpace {
		if m&(cvt.ModCtrl|cvt.ModAlt) != 0 {
			return cvt.KeyPressEvent{Code: cvt.KeySpace, Mod: m}, true
		}
		return cvt.KeyPressEvent{}, false
	}
	r, size := utf8.DecodeRuneInString(string(e.Name))
	if size == 0 || size != len(e.Name) || m&(cvt.ModCtrl|cvt.ModAlt) == 0 {
		return cvt.KeyPressEvent{}, false
	}
	if m&cvt.ModCtrl == 0 && m&cvt.ModShift != 0 {
		// Alt+Shift+letter: ESC and the capital letter.
		u := unicode.ToUpper(r)
		return cvt.KeyPressEvent{Code: u, Text: string(u), Mod: m &^ cvt.ModShift}, true
	}
	// Gio names letters in upper case; the control character and Alt+letter
	// use the lower case.
	return cvt.KeyPressEvent{Code: unicode.ToLower(r), Mod: m}, true
}
