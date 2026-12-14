package git

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	igit "flint/internal/git"
	"flint/nativeui/editor"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// frame lays a tab's content out once, as the window would.
func frame(w interface{ Layout(shell.C) shell.D }) {
	gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(800, 600)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Now: time.Now()}
	w.Layout(gtx)
}

func afterMs(n int) <-chan time.Time { return time.After(time.Duration(n) * time.Millisecond) }

// openEditor stands in for the files area: an editor holding text, opened
// in a "file" tab and announced on the bus.
func openEditor(t *testing.T, a *Area, s *shell.Shell, h *shelltest.Host, path, text string) *editor.Editor {
	t.Helper()
	var ed *editor.Editor
	h.Do(func() {
		_, _ = s.RegisterTabKind(shell.TabKind{ID: files.TabKind})
		ed = editor.New(editor.Config{Theme: s.Theme, Face: s.MonoFace, Shaper: s.MonoShaper, Glyphs: s.Glyphs})
		ed.SetText(text)
		s.OpenTab(shell.Tab{ID: files.TabID(path), Kind: files.TabKind, Title: baseName(path), Path: path, Content: stubTab{}})
		s.Bus.Publish(files.EditorOpened{Path: path, Editor: ed})
	})
	h.Eventually(t, func() bool { return a.editors[path] != nil })
	return ed
}

type stubTab struct{}

func (stubTab) Layout(gtx shell.C) shell.D { return shell.D{} }

func TestBlameColumnClickAndMenu(t *testing.T) {
	f := newFake()
	c := igit.BlameCommit{Hash: "c0ffee1234567", Author: "Ann", Time: 1714564800, Summary: "Add a", Path: "a.go"}
	f.blame = igit.Blame{Root: "/r", Commits: []igit.BlameCommit{c}, Ranges: []igit.BlameRange{{Line: 1, Count: 1, Commit: 0}}}
	a, s, h := start(t, f)
	ed := openEditor(t, a, s, h, "/r/a.go", "one\nTWO\n")

	h.Do(func() {
		if cmd, _ := s.Commands.Get("git.closeBlame"); cmd.When() {
			t.Error("Close Annotations offered before annotating")
		}
		s.Commands.Run("git.blame")
	})
	h.Eventually(t, func() bool { return ed.BlameShown() })
	h.Do(func() {
		if e, ok := ed.BlameAt(0); !ok || !strings.HasPrefix(e.Tooltip, c.Hash) {
			t.Errorf("line 1 %+v", e)
		}
		if e, ok := ed.BlameAt(1); !ok || !e.Uncommitted {
			t.Errorf("line 2 %+v", e)
		}
		if cmd, _ := s.Commands.Get("git.blame"); cmd.When() {
			t.Error("Annotate offered while annotated")
		}
		// A click on a committed line opens its change from the parent.
		ed.Hooks.BlameClick(0)
		if _, ok := s.Tab("diff:c0ffee1234567^..c0ffee1234567:/r/a.go"); !ok {
			t.Errorf("tabs %q", s.Tabs())
		}
		// An uncommitted line opens the working-tree diff.
		ed.Hooks.BlameClick(1)
		if _, ok := s.Tab("diff:/r/a.go"); !ok {
			t.Errorf("tabs %q", s.Tabs())
		}
		ed.Hooks.GutterMenu(0, f32.Point{})
		if !s.MenuOpen() {
			t.Error("no gutter menu")
		}
		s.CloseMenu()
	})
	// The file changed on disk: annotated again.
	before := len(f.Calls())
	s.Bus.Publish(files.Changed{Paths: []string{"/r/a.go"}})
	h.Eventually(t, func() bool {
		for _, c := range f.Calls()[before:] {
			if c == "Blame /r/a.go" {
				return true
			}
		}
		return false
	})
	h.Do(func() { a.ToggleBlame("/r/a.go") })
	h.Do(func() {
		if ed.BlameShown() || a.BlameShown("/r/a.go") {
			t.Error("still annotated")
		}
	})
	// Closing the editor forgets the annotations.
	h.Do(func() { a.SetBlameShown("/r/a.go", true) })
	s.Bus.Publish(files.EditorClosed{Path: "/r/a.go"})
	h.Do(func() {
		if a.editors["/r/a.go"] != nil || a.BlameShown("/r/a.go") {
			t.Error("closed editor kept")
		}
	})
}

func TestMarksFollowEdits(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	ed := openEditor(t, a, s, h, "/r/a.go", "one\ntwo\n")
	h.Eventually(t, func() bool { fe := a.editors["/r/a.go"]; return fe.marks != nil && len(fe.marks) == 0 })
	h.Do(func() {
		ed.SetText("one\ntwo\nthree\n")
		s.Bus.Publish(files.Edited{Path: "/r/a.go", Editor: ed})
	})
	h.Eventually(t, func() bool {
		m := a.editors["/r/a.go"].marks
		return len(m) == 1 && m[0] == editor.GitMark{Line: 2, Kind: editor.LineAdded}
	})
	// A file not in HEAD gets no marks.
	openEditor(t, a, s, h, "/r/new.go", "x\n")
	h.Do(func() {
		if fe := a.editors["/r/new.go"]; fe.marks != nil {
			t.Errorf("marks for an untracked file: %+v", fe.marks)
		}
	})
}

func TestBlameCommandsWithoutAFile(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	h.Do(func() {
		a.ToggleBlame("")
		a.ShowHistory("")
	})
	h.Eventually(t, toasted(s, "Open a file to annotate it"))
	h.Eventually(t, toasted(s, "Open a file to see its history"))
}
