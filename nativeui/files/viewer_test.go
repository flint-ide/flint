package files

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"

	"flint/nativeui/editor"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

type stubContent struct{}

func (stubContent) Layout(gtx shell.C) shell.D { return shell.D{} }

// A Viewer takes the files it claims before they are read, and wraps the
// editor of the ones it wants around.
func TestViewers(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{written: map[string]string{}, files: map[string]string{"/p/a.md": "# A\n", "/p/b.go": "package b\n"}}
	h.Do(func() { Install(s, b) })
	var asked []string
	wrapped := 0
	s.Bus.Publish(Viewer{
		Open: func(r OpenFileRequest, background bool) bool {
			asked = append(asked, r.Path)
			if r.Path != "/p/pic.png" {
				return false
			}
			s.OpenTab(shell.Tab{ID: TabID(r.Path), Kind: TabKind, Title: "pic.png", Path: r.Path, Content: stubContent{}})
			return true
		},
		Wrap: func(path string, ed *editor.Editor, editor layout.Widget) layout.Widget {
			if path != "/p/a.md" {
				return nil
			}
			return func(gtx shell.C) shell.D { wrapped++; return editor(gtx) }
		},
	})
	s.Bus.Publish(OpenFileRequest{Path: "/p/pic.png"})
	h.Eventually(t, func() bool { _, ok := s.Tab(TabID("/p/pic.png")); return ok })
	s.Bus.Publish(OpenFileRequest{Path: "/p/a.md"})
	s.Bus.Publish(OpenFileRequest{Path: "/p/b.go"})
	h.Eventually(t, func() bool { _, ok := s.Tab(TabID("/p/b.go")); return ok })
	s.Bus.Publish(OpenFileRequest{Path: "/p/pic.png"}) // open: not asked again
	h.Do(func() {
		if len(asked) != 3 {
			t.Errorf("asked %q", asked)
		}
		for _, p := range []string{"/p/a.md", "/p/b.go"} {
			tab, _ := s.Tab(TabID(p))
			gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(300, 200))}
			tab.Content.Layout(gtx)
		}
		if wrapped != 1 {
			t.Errorf("wrapped %d times, want 1 (a.md only)", wrapped)
		}
	})
}
