package projects

import (
	"testing"

	"flint/nativeui/session"
	"flint/nativeui/session/sessiontest"
	"flint/nativeui/shell/shelltest"
)

func TestSessionBoardTabs(t *testing.T) {
	s, h := shelltest.New(t, false)
	rec := sessiontest.Record(s)
	h.Do(func() { Install(s, &fake{project: sampleProject()}) })
	rec.Wait(t, h, 1, 0)
	saved := `{"kind":"contrib","view":"projects.board","key":"/p/proj","title":"Project: Proj","data":{"folder":"/p/proj"}}`
	var ids []string
	h.Do(func() {
		ids = rec.Restore(s, []string{saved,
			`{"kind":"contrib","view":"projects.board","key":"k","title":"T","data":{"folder":"rel"}}`}, session.Folders{}, 0)
	})
	if ids[0] != BoardTabID("/p/proj") || ids[1] != "" {
		t.Fatalf("ids %q", ids)
	}
	h.Do(func() {
		tab, _ := s.Tab(ids[0])
		if got := rec.Save(s, session.Folders{}); len(got) != 1 || got[0] != `{"kind":"contrib","view":"projects.board","key":"/p/proj","title":"`+tab.Title+`","data":{"folder":"/p/proj"}}` {
			t.Errorf("saved %q", got)
		}
	})
}
