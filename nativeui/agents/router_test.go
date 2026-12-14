package agents

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	as "flint/internal/agentsession"
)

// routed lays a chat view out through Gio's real input.Router, playing
// the platform's side.
type routed struct {
	r   input.Router
	ops op.Ops
	v   *chatView
	now time.Time
}

func (r *routed) frame() {
	r.ops.Reset()
	r.now = r.now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops: &r.ops, Source: r.r.Source(), Constraints: layout.Exact(image.Pt(700, 500)), Now: r.now,
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
	r.v.Layout(gtx)
	r.r.Frame(&r.ops)
}

func (r *routed) key(name key.Name, mods key.Modifiers) {
	r.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press}, key.Event{Name: name, Modifiers: mods, State: key.Release})
	r.frame()
}

func (r *routed) typ(s string) {
	n, _ := r.v.editor.Selection() // the platform edits at the caret
	r.r.Queue(key.EditEvent{Range: key.Range{Start: n, End: n}, Text: s})
	r.frame()
}

func TestComposerKeys(t *testing.T) {
	_, h, a, b := setup(t)
	id := startChat(t, h, a)
	var r routed
	h.Do(func() {
		r.v = a.chats[id].view
		r.v.Focus()
		r.frame()
		r.frame()
		r.typ("one")
		r.v.editor.SetCaret(3, 3)
		r.key(key.NameReturn, key.ModShift) // a newline, not a send
		if got := r.v.draft(); got != "one\n" {
			t.Errorf("draft %q", got)
		}
		r.key(key.NameReturn, 0)
		t.Logf("after return %q busy %v", r.v.draft(), a.Chat(id).Busy)
	})
	h.Eventually(t, func() bool { return b.has("Prompt s1 one") })
	h.Do(func() {
		a.agentEvent(as.Event{SessionID: id, Kind: as.KindTurnStart})
		r.frame()
		r.key(key.NameEscape, 0)
	})
	h.Eventually(t, func() bool { return b.has("Cancel s1") })
}

// The "/" picker takes Down and Enter from the input; the editor keeps the
// caret keys while no picker shows.
func TestComposerSlashKeys(t *testing.T) {
	_, h, a, b := setupWith(t, func(b *fakeBackend) { b.prompts = testPrompts })
	id := startChat(t, h, a)
	var r routed
	h.Do(func() {
		r.v = a.chats[id].view
		r.v.Focus()
		r.frame()
		r.frame()
		r.typ("/")
		r.frame()
	})
	h.Eventually(t, func() bool { return r.v.slashShown() })
	h.Do(func() {
		r.frame() // the list keys are asked for from the next frame
		r.key(key.NameDownArrow, 0)
		if r.v.slash.cursor != 1 {
			t.Errorf("cursor %d", r.v.slash.cursor)
		}
		r.key(key.NameReturn, 0)
	})
	h.Eventually(t, func() bool { return r.v.draft() == "expanded test" || a.Dialog() == "args" })
	if b.has("Prompt ") {
		t.Error("Enter sent the draft")
	}
}
