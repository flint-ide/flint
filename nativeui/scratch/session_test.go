package scratch

import (
	"testing"

	"flint/internal/scratch"
	"flint/nativeui/files"
	"flint/nativeui/session"
	"flint/nativeui/session/sessiontest"
	"flint/nativeui/shell/shelltest"
)

func TestSessionScratchTabs(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := newFake()
	b.items = []scratch.Scratch{{ID: "s1", Name: "Notes", Kind: "markdown"}}
	rec := sessiontest.Record(s)
	h.Do(func() {
		files.Install(s, fileAPI{b})
		Install(s, b)
	})
	rec.Wait(t, h, 2, 0) // the files area's and this one's
	var ids []string
	h.Do(func() {
		ids = rec.Restore(s, []string{
			`{"kind":"scratch","scratchId":"s1","scratchKind":"markdown","title":"Saved title"}`,
			`{"kind":"scratch","scratchId":"gone","scratchKind":"text","title":"Gone"}`,
		}, session.Folders{}, 0)
	})
	if ids[0] != TabID("s1") || ids[1] != "" {
		t.Fatalf("ids %q", ids)
	}
	h.Do(func() {
		if tab, ok := s.Tab(TabID("s1")); !ok || tab.Title != "Saved title" || s.ActiveTab() != TabID("s1") {
			t.Errorf("tab %+v", tab)
		}
		got := rec.Save(s, session.Folders{})
		if len(got) != 1 || got[0] != `{"kind":"scratch","scratchId":"s1","scratchKind":"markdown","title":"Saved title"}` {
			t.Errorf("saved %q", got)
		}
	})
}
