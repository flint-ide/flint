package git

import (
	"testing"

	"flint/nativeui/session"
	"flint/nativeui/session/sessiontest"
	"flint/nativeui/shell/shelltest"
)

func TestSessionDiffAndHistoryTabs(t *testing.T) {
	s, h := shelltest.New(t, false)
	rec := sessiontest.Record(s)
	var a *Area
	h.Do(func() { a = Install(s, newFake()) })
	rec.Wait(t, h, 2, 0)
	f := session.Folders{Roots: []string{"/r"}}
	diff := `{"kind":"diff","path":"/r/a.go","basePath":"/r/a.go","repoRoot":"/r","title":"Δ a.go"}`
	rev := `{"kind":"diff","path":"/r/b.go","basePath":"/r/old.go","repoRoot":"/r","title":"Δ b.go @ abc","baseRev":"abc^","rev":"abc","baseLabel":"abc^","label":"abc"}`
	hist := `{"kind":"history","path":"/r/a.go"}`
	var ids []string
	h.Do(func() { ids = rec.Restore(s, []string{diff, rev, hist}, f, 1) })
	if ids[0] != diffTabID("/r/a.go") || ids[1] != revisionDiffTabID("abc^", "abc", "/r/b.go") || ids[2] != historyTabID("/r/a.go") {
		t.Fatalf("ids %q", ids)
	}
	h.Do(func() {
		if s.ActiveTab() != ids[1] || len(s.Tabs()) != 3 || s.Tabs()[2] != ids[2] {
			t.Errorf("tabs %q active %q", s.Tabs(), s.ActiveTab())
		}
		if tab, _ := s.Tab(ids[1]); tab.Title != "Δ b.go @ abc" {
			t.Errorf("title %q", tab.Title)
		}
		got := rec.Save(s, f)
		if len(got) != 3 || got[0] != diff || got[1] != rev || got[2] != hist {
			t.Errorf("saved %q", got)
		}
		// Outside the workspace: not saved.
		a.OpenDiff("/x", "/x/c.go", "")
		a.ShowHistory("/x/c.go")
		if got := rec.Save(s, f); len(got) != 3 {
			t.Errorf("saved %q", got)
		}
	})
}
