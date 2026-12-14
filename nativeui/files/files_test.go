package files

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	"flint/internal/workspace"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

type fakeBackend struct {
	mu      sync.Mutex
	written map[string]string
	trusted bool
	files   map[string]string
}

func (f *fakeBackend) InitialFolder() string                     { return "" }
func (f *fakeBackend) InitialFiles() []string                    { return nil }
func (f *fakeBackend) RecentFolders() []string                   { return []string{"/old"} }
func (f *fakeBackend) PickFolder() (string, error)               { return "", nil }
func (f *fakeBackend) OpenFolder(p string) (string, error)       { return p, nil }
func (f *fakeBackend) AddRoot(p string) (string, error)          { return p, nil }
func (f *fakeBackend) IsTrusted(string) bool                     { return f.trusted }
func (f *fakeBackend) ListDir(string) ([]workspace.Entry, error) { return nil, nil }
func (f *fakeBackend) ReadFile(p string) (workspace.FileContent, error) {
	c, ok := f.files[p]
	if !ok {
		return workspace.FileContent{}, errors.New("no such file")
	}
	return workspace.FileContent{Content: c}, nil
}
func (f *fakeBackend) WriteFile(p, c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.written[p] = c
	return nil
}

func TestChangedDirs(t *testing.T) {
	listed := map[string][]workspace.Entry{"/p": nil, "/p/src": nil}
	got := changedDirs([]string{"/p/src/a.go", "/p/src", "/p/b.go", "/p/gone/c.go", "/q/d.go"}, listed)
	if !reflect.DeepEqual(got, []string{"/p/src", "/p"}) {
		t.Fatalf("changedDirs = %q", got)
	}
}

func TestOpenFolderOpenAndSave(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{written: map[string]string{}, trusted: true, files: map[string]string{"/p/a.go": "package a\n"}}
	var a *Area
	h.Do(func() { a = Install(s, b) })
	var seen []shell.Workspace
	shell.Subscribe(s.Bus, func(e shell.WorkspaceChanged) { seen = append(seen, e.Workspace) })

	s.Bus.Publish(OpenFolderRequest{Path: "/p"})
	h.Eventually(t, func() bool { return len(seen) == 1 })
	h.Do(func() {
		if !reflect.DeepEqual(seen[0].Roots, []string{"/p"}) || !seen[0].Trusted["/p"] || !reflect.DeepEqual(a.Roots(), []string{"/p"}) {
			t.Errorf("workspace %+v", seen[0])
		}
	})
	if _, ok := s.Commands.Get("project.addToWorkspace"); !ok {
		t.Fatal("no Add Folder command")
	}

	s.Bus.Publish(OpenFileRequest{Path: "/p/a.go", Line: 1})
	h.Eventually(t, func() bool { _, ok := s.Tab(TabID("/p/a.go")); return ok })
	done := make(chan error, 1)
	h.Do(func() {
		tab, _ := s.Tab(TabID("/p/a.go"))
		if tab.Title != "a.go" || tab.Status != "a.go" || s.ActiveTab() != tab.ID {
			t.Errorf("tab %+v", tab)
		}
		tab.Content.(shell.Saver).Save(func(err error) { done <- err })
	})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	if b.written["/p/a.go"] != "package a\n" {
		t.Fatalf("written %q", b.written)
	}
	b.mu.Unlock()

	s.Bus.Publish(OpenFileRequest{Path: "/p/missing.go"})
	h.Eventually(t, func() bool { return len(s.Toasts()) == 1 })
	if got := s.Toasts()[0]; got != "no such file" {
		t.Fatalf("toast %q", got)
	}
}
