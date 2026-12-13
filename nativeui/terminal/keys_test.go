package terminal

import (
	"testing"

	"charm.land/cvt"
	"gioui.org/io/key"
)

// The cases marked "terminalKeys.test.ts" are ported from
// frontend/src/lib/terminalKeys.test.ts.
func TestTranslateKey(t *testing.T) {
	type tc struct {
		name   string
		ev     key.Event
		mac    bool
		sel    bool
		kind   keyKind
		text   string
		encode cvt.KeyPressEvent
	}
	ctrlShift := key.ModCtrl | key.ModShift
	tests := []tc{
		// isNewlineKey
		{"terminalKeys.test.ts: Shift+Enter is a newline", key.Event{Name: key.NameReturn, Modifiers: key.ModShift}, false, false, keySendText, "\x1b\r", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: plain Enter submits", key.Event{Name: key.NameReturn}, false, false, keySendKey, "", cvt.KeyPressEvent{Code: cvt.KeyEnter}},
		{"terminalKeys.test.ts: Ctrl+Enter is not a newline", key.Event{Name: key.NameReturn, Modifiers: key.ModCtrl}, false, false, keySendKey, "", cvt.KeyPressEvent{Code: cvt.KeyEnter, Mod: cvt.ModCtrl}},
		{"terminalKeys.test.ts: Alt+Enter is not a newline", key.Event{Name: key.NameReturn, Modifiers: key.ModAlt}, false, false, keySendKey, "", cvt.KeyPressEvent{Code: cvt.KeyEnter, Mod: cvt.ModAlt}},
		{"terminalKeys.test.ts: ⌘+Enter is not a newline", key.Event{Name: key.NameReturn, Modifiers: key.ModCommand}, true, false, keyIgnore, "", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: Shift+A is not a newline", key.Event{Name: "A", Modifiers: key.ModShift}, false, false, keyIgnore, "", cvt.KeyPressEvent{}},
		// terminalClipboardKey
		{"terminalKeys.test.ts: Ctrl+Shift+C copies", key.Event{Name: "C", Modifiers: ctrlShift}, false, true, keyCopy, "", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: Ctrl+Shift+V pastes", key.Event{Name: "V", Modifiers: ctrlShift}, false, false, keyPaste, "", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: nothing selected", key.Event{Name: "C", Modifiers: ctrlShift}, false, false, keyConsume, "", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: Ctrl+C is an interrupt", key.Event{Name: "C", Modifiers: key.ModCtrl}, false, true, keySendKey, "", cvt.KeyPressEvent{Code: 'c', Mod: cvt.ModCtrl}},
		{"terminalKeys.test.ts: Ctrl+Shift+P goes to the terminal", key.Event{Name: "P", Modifiers: ctrlShift}, false, true, keySendKey, "", cvt.KeyPressEvent{Code: 'p', Mod: cvt.ModCtrl | cvt.ModShift}},
		{"terminalKeys.test.ts: Ctrl+Shift+Alt+C goes to the terminal", key.Event{Name: "C", Modifiers: ctrlShift | key.ModAlt}, false, true, keySendKey, "", cvt.KeyPressEvent{Code: 'c', Mod: cvt.ModCtrl | cvt.ModShift | cvt.ModAlt}},
		// macLineKey
		{"terminalKeys.test.ts: ⌘← is Ctrl+A", key.Event{Name: key.NameLeftArrow, Modifiers: key.ModCommand}, true, false, keySendText, "\x01", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: ⌘→ is Ctrl+E", key.Event{Name: key.NameRightArrow, Modifiers: key.ModCommand}, true, false, keySendText, "\x05", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: ⌘↑ scrolls to the top", key.Event{Name: key.NameUpArrow, Modifiers: key.ModCommand}, true, false, keyScrollTop, "", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: ⌘↓ scrolls to the bottom", key.Event{Name: key.NameDownArrow, Modifiers: key.ModCommand}, true, false, keyScrollBottom, "", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: plain ← is a key", key.Event{Name: key.NameLeftArrow}, true, false, keySendKey, "", cvt.KeyPressEvent{Code: cvt.KeyLeft}},
		{"⌘K clears the scrollback (TerminalView.tsx)", key.Event{Name: "K", Modifiers: key.ModCommand}, true, false, keyClear, "", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: ⌘⇧← is left alone", key.Event{Name: key.NameLeftArrow, Modifiers: key.ModCommand | key.ModShift}, true, false, keyIgnore, "", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: ⌘⌥→ is left alone", key.Event{Name: key.NameRightArrow, Modifiers: key.ModCommand | key.ModAlt}, true, false, keyIgnore, "", cvt.KeyPressEvent{}},
		{"terminalKeys.test.ts: ⌘⌃↑ is left alone", key.Event{Name: key.NameUpArrow, Modifiers: key.ModCommand | key.ModCtrl}, true, false, keyIgnore, "", cvt.KeyPressEvent{}},
		// macOS clipboard and Option, Linux chords.
		{"⌘C copies on macOS", key.Event{Name: "C", Modifiers: key.ModCommand}, true, true, keyCopy, "", cvt.KeyPressEvent{}},
		{"⌘V pastes on macOS", key.Event{Name: "V", Modifiers: key.ModCommand}, true, false, keyPaste, "", cvt.KeyPressEvent{}},
		{"Ctrl+Shift+C is Ctrl+C on macOS", key.Event{Name: "C", Modifiers: ctrlShift}, true, true, keySendKey, "", cvt.KeyPressEvent{Code: 'c', Mod: cvt.ModCtrl | cvt.ModShift}},
		{"other ⌘ keys are the app's", key.Event{Name: "P", Modifiers: key.ModCommand}, true, false, keyIgnore, "", cvt.KeyPressEvent{}},
		{"Option composes on macOS", key.Event{Name: "E", Modifiers: key.ModAlt}, true, false, keyIgnore, "", cvt.KeyPressEvent{}},
		{"Alt+letter is a meta key elsewhere", key.Event{Name: "E", Modifiers: key.ModAlt}, false, false, keySendKey, "", cvt.KeyPressEvent{Code: 'e', Mod: cvt.ModAlt}},
		{"Alt+Shift+letter keeps the capital", key.Event{Name: "E", Modifiers: key.ModAlt | key.ModShift}, false, false, keySendKey, "", cvt.KeyPressEvent{Code: 'E', Text: "E", Mod: cvt.ModAlt}},
		{"Ctrl+Space", key.Event{Name: key.NameSpace, Modifiers: key.ModCtrl}, false, false, keySendKey, "", cvt.KeyPressEvent{Code: cvt.KeySpace, Mod: cvt.ModCtrl}},
		{"plain Space is text", key.Event{Name: key.NameSpace}, false, false, keyIgnore, "", cvt.KeyPressEvent{}},
		{"plain letter is text", key.Event{Name: "A"}, false, false, keyIgnore, "", cvt.KeyPressEvent{}},
		{"F5", key.Event{Name: key.NameF5}, false, false, keySendKey, "", cvt.KeyPressEvent{Code: cvt.KeyF5}},
		{"Shift+Tab", key.Event{Name: key.NameTab, Modifiers: key.ModShift}, false, false, keySendKey, "", cvt.KeyPressEvent{Code: cvt.KeyTab, Mod: cvt.ModShift}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := translateKey(tt.ev, tt.mac, tt.sel)
			if a.kind != tt.kind || a.text != tt.text || a.key != tt.encode {
				t.Errorf("got %+v, want kind %d text %q key %+v", a, tt.kind, tt.text, tt.encode)
			}
		})
	}
}
