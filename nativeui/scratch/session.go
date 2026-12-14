package scratch

import (
	"encoding/json"

	"flint/internal/scratch"
	"flint/nativeui/session"
	"flint/nativeui/shell"
)

// The scratchpad tabs' part of the session (store/session.ts captureTab and
// apply, kind "scratch"): reopened while the scratchpad still exists, with
// the saved title.

func (a *Area) publishSession() {
	a.s.Bus.Publish(session.Kind{Saved: "scratch", Tab: TabKind, Save: saveTab, Prepare: a.prepare, Restore: a.restoreTab})
}

func saveTab(t *shell.Tab, _ session.Folders) func() any {
	p, ok := t.Content.(*pad)
	if !ok {
		return nil
	}
	v := session.ScratchTab{Kind: "scratch", ScratchID: p.sc.ID, ScratchKind: string(p.sc.Kind), Title: t.Title}
	return func() any { return v }
}

// prepare lists the scratchpads (Scratch.List), by id.
func (a *Area) prepare([]json.RawMessage, session.Folders) any {
	out := map[string]scratch.Scratch{}
	for _, sc := range a.b.List() {
		out[sc.ID] = sc
	}
	return out
}

func (a *Area) restoreTab(raw json.RawMessage, prep any, _ session.Folders) string {
	var t session.ScratchTab
	pads, _ := prep.(map[string]scratch.Scratch)
	if !session.Decode(raw, &t) {
		return ""
	}
	sc, ok := pads[t.ScratchID]
	if !ok {
		return ""
	}
	id := TabID(sc.ID)
	if _, open := a.s.Tab(id); open {
		return id
	}
	tab := shell.Tab{ID: id, Kind: TabKind, Title: t.Title, Content: newPad(a, sc)}
	a.s.AddTab(tab)
	return id
}
