package files

import (
	"testing"

	"flint/nativeui/session"
	"flint/nativeui/session/sessiontest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func TestSessionFileTabs(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{written: map[string]string{}, trusted: true, files: map[string]string{
		"/p/a.go": "package a\n\nfunc é() {}\n", "/p/b.go": "b\n", "/q/c.go": "c\n"}}
	rec := sessiontest.Record(s)
	h.Do(func() { Install(s, b) })
	rec.Wait(t, h, 1, 0)
	f := session.Folders{Roots: []string{"/p"}, Exists: func(p string) bool { return p != "/p/gone.go" }}

	// Restored in the background at the saved cursor; the active one in
	// front; a file that is gone is left out.
	var ids []string
	h.Do(func() {
		ids = rec.Restore(s, []string{
			`{"kind":"file","path":"/p/a.go","line":3,"col":7}`,
			`{"kind":"file","path":"/p/gone.go"}`,
			`{"kind":"file","path":"/p/b.go"}`,
			`{"kind":"file","path":"rel.go"}`,
		}, f, 2)
	})
	if ids[0] != TabID("/p/a.go") || ids[1] != "" || ids[2] != TabID("/p/b.go") || ids[3] != "" {
		t.Fatalf("ids %q", ids)
	}
	h.Eventually(t, func() bool { return len(s.Tabs()) == 2 && s.ActiveTab() == TabID("/p/b.go") })
	h.Do(func() {
		tab, _ := s.Tab(TabID("/p/a.go"))
		head := tab.Content.(*fileTab).ed.Doc().PrimaryCursor().Head
		if head.Line != 2 || head.Col != 8 { // UTF-16 column 7 is after "é(" in bytes 8
			t.Errorf("cursor %+v", head)
		}
		s.OpenTab(shell.Tab{ID: "x", Kind: TabKind, Title: "x", Path: "/q/c.go", Content: tab.Content})
	})
	// Saved: files in the workspace with the cursor (1-based line, UTF-16
	// column); /q is outside.
	h.Do(func() {
		got := rec.Save(s, f)
		if len(got) != 2 || got[0] != `{"kind":"file","path":"/p/a.go","line":3,"col":7}` || got[1] != `{"kind":"file","path":"/p/b.go","line":1}` {
			t.Errorf("saved %q", got)
		}
	})
}
