package scratch

import (
	"errors"
	"image"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"flint/internal/scratch"
	"flint/internal/workspace"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// fake is ScratchAPI and WorkspaceAPI (for the files area) over maps.
type fake struct {
	mu      sync.Mutex
	items   []scratch.Scratch
	content map[string]string
	files   map[string]string // scratch files: path → text
	calls   []string
	nextID  int
}

func newFake() *fake {
	return &fake{content: map[string]string{}, files: map[string]string{}}
}

func (f *fake) call(c string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
}

func (f *fake) has(c string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.calls, c)
}

func (f *fake) List() []scratch.Scratch {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.items)
}
func (f *fake) Create(name, kind, connID, database string) (scratch.Scratch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	sc := scratch.Scratch{ID: "id" + string(rune('0'+f.nextID)), Name: "Scratch " + kind, Kind: scratch.Kind(kind)}
	f.items = append([]scratch.Scratch{sc}, f.items...)
	f.calls = append(f.calls, "create "+kind)
	return sc, nil
}
func (f *fake) Content(id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.content[id], nil
}
func (f *fake) Save(id, content string) error {
	f.mu.Lock()
	f.content[id] = content
	f.calls = append(f.calls, "save "+id+" "+content)
	f.mu.Unlock()
	return nil
}
func (f *fake) Rename(id, name string) error { f.call("rename " + id + " " + name); return nil }
func (f *fake) Delete(id string) error       { f.call("delete " + id); return nil }
func (f *fake) Files() ([]scratch.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []scratch.File
	for p := range f.files {
		out = append(out, scratch.File{Name: path.Base(p), Path: p})
	}
	slices.SortFunc(out, func(a, b scratch.File) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}
func (f *fake) CreateFile(name, content string) (scratch.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := "/s/files/" + name
	f.files[p] = content
	f.calls = append(f.calls, "createFile "+name)
	return scratch.File{Name: name, Path: p}, nil
}
func (f *fake) RenameFile(p, name string) (scratch.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	np := path.Join(path.Dir(p), name)
	f.files[np] = f.files[p]
	delete(f.files, p)
	f.calls = append(f.calls, "renameFile "+p+" "+name)
	return scratch.File{Name: name, Path: np}, nil
}
func (f *fake) DeleteFile(p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, p)
	f.calls = append(f.calls, "deleteFile "+p)
	return nil
}

// The files area's backend.
func (f *fake) InitialFolder() string                     { return "" }
func (f *fake) InitialFiles() []string                    { return nil }
func (f *fake) RecentFolders() []string                   { return nil }
func (f *fake) PickFolder() (string, error)               { return "", nil }
func (f *fake) OpenFolder(p string) (string, error)       { return p, nil }
func (f *fake) AddRoot(p string) (string, error)          { return p, nil }
func (f *fake) IsTrusted(string) bool                     { return true }
func (f *fake) ListDir(string) ([]workspace.Entry, error) { return nil, nil }
func (f *fake) IndexFiles(string) (int, error)            { return 0, nil }
func (f *fake) RemoveRoot(string) error                   { return nil }
func (f *fake) CreateFolder(d, n string) (string, error)  { return d + "/" + n, nil }
func (f *fake) RenamePath(p, n string) (string, error)    { return p, nil }
func (f *fake) TrashPaths(ps []string) ([]string, error)  { return ps, nil }
func (f *fake) RevealInFinder(string) error               { return nil }
func (f *fake) TrustFolder(string) error                  { return nil }
func (f *fake) ReadFile(p string) (workspace.FileContent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.files[p]
	if !ok {
		return workspace.FileContent{}, errors.New("no such file")
	}
	return workspace.FileContent{Content: c}, nil
}
func (f *fake) WriteFile(p, c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[p] = c
	f.calls = append(f.calls, "write "+p+" "+c)
	return nil
}

// fileAPI is the files area's backend: CreateFile is WorkspaceAPI's there.
type fileAPI struct{ *fake }

func (f fileAPI) CreateFile(d, n string) (string, error) { return d + "/" + n, nil }

func setup(t *testing.T) (*shell.Shell, *shelltest.Host, *Area, *fake) {
	s, h := shelltest.New(t, false)
	b := newFake()
	var a *Area
	h.Do(func() {
		files.Install(s, fileAPI{b})
		a = Install(s, b)
	})
	return s, h, a, b
}

func frame(c shell.TabContent) {
	gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(600, 400)), Now: time.Now()}
	c.Layout(gtx)
}

func waitDialog(t *testing.T, s *shell.Shell) *shell.Dialog {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if d := s.Dialogs.Current(); d != nil {
			return d
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no dialog")
	return nil
}

func TestInstallAndLoad(t *testing.T) {
	s, h, a, b := setup(t)
	b.items = []scratch.Scratch{{ID: "x", Name: "Notes", Kind: scratch.Text}}
	b.files["/s/files/a.json"] = "{}"
	h.Do(func() {
		if !slices.Contains(s.Panels(), PanelID) {
			t.Error("no Scratchpads panel")
		}
		if _, ok := s.Commands.Get("view.scratchpads"); !ok {
			t.Error("no view.scratchpads")
		}
		labels := []string{}
		for _, it := range a.newTabItems() {
			labels = append(labels, it.Label)
		}
		if strings.Join(labels, ",") != "Scratch,HTTP Request,Text scratch,Markdown note,Scratch File…" {
			t.Errorf("+ items %q", labels)
		}
		a.Start()
	})
	h.Eventually(t, func() bool { return len(a.Items()) == 1 && len(a.Files()) == 1 })
	h.Do(func() {
		if got := a.Template(FileTypes[0]); !strings.Contains(got, "press Ctrl+Enter (or click") || strings.Contains(got, "\x00") {
			t.Errorf("template %q", got[:80])
		}
		entries := a.p.menuEntries()
		if len(entries) != len(FileTypes)+5 {
			t.Errorf("%d menu entries", len(entries))
		}
		a.OpenFilePicker()
		if id, _ := s.ActivePanel(); id != PanelID || !a.p.menu.IsOpen() {
			t.Errorf("picker: panel %q open %v", id, a.p.menu.IsOpen())
		}
	})
}

func TestScratchpadEditSaveRenameDelete(t *testing.T) {
	s, h, a, b := setup(t)
	b.content["id1"] = ""
	h.Do(func() { a.Create("markdown") })
	h.Eventually(t, func() bool { _, ok := s.Tab(TabID("id1")); return ok })
	var p *pad
	h.Eventually(t, func() bool {
		tab, _ := s.Tab(TabID("id1"))
		p = tab.Content.(*pad)
		return p.loaded
	})
	h.Do(func() {
		tab, _ := s.Tab(TabID("id1"))
		if tab.Title != "Scratch markdown" || tab.Kind != TabKind || s.ActiveTab() != tab.ID {
			t.Errorf("tab %+v", tab)
		}
		p.ed.SetText("# hi")
		frame(p)
		if t2, _ := s.Tab(TabID("id1")); !t2.Dirty {
			t.Error("not dirty after an edit")
		}
	})
	// The autosave.
	h.Eventually(t, func() bool { return b.has("save id1 # hi") })
	h.Eventually(t, func() bool { t2, _ := s.Tab(TabID("id1")); return !t2.Dirty })

	// Mod+S (the shell's Saver) and the quit flush.
	h.Do(func() {
		p.ed.SetText("two")
		frame(p)
		a.Flush() // at once, no autosave wait
		if !b.has("save id1 two") || p.dirty {
			t.Error("Flush did not save")
		}
		p.ed.SetText("three")
		frame(p)
	})
	done := make(chan error, 1)
	h.Do(func() { p.Save(func(err error) { done <- err }) })
	if err := <-done; err != nil || !b.has("save id1 three") {
		t.Fatalf("save: %v", err)
	}

	h.Do(func() { a.Rename("id1", "Ideas") })
	h.Eventually(t, func() bool { t2, _ := s.Tab(TabID("id1")); return b.has("rename id1 Ideas") && t2.Title == "Ideas" })

	h.Do(func() { a.Remove(a.Items()[0]) })
	d := waitDialog(t, s)
	if d.Title != `Delete scratchpad "Ideas"?` {
		t.Errorf("confirm %q", d.Title)
	}
	s.Dialogs.Answer(d, 0)
	h.Eventually(t, func() bool {
		_, open := s.Tab(TabID("id1"))
		return b.has("delete id1") && !open && len(a.Items()) == 0
	})
}

func TestScratchFiles(t *testing.T) {
	s, h, a, b := setup(t)
	var opened []files.OpenFileRequest
	shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
	h.Do(func() { a.CreateFile("go") })
	p := "/s/files/scratch.go"
	h.Eventually(t, func() bool { _, ok := s.Tab(files.TabID(p)); return ok })
	h.Do(func() {
		if len(opened) != 1 || opened[0].Line != 4 || !b.has("createFile scratch.go") {
			t.Errorf("opened %+v", opened)
		}
		if len(a.Files()) != 1 {
			t.Errorf("files %+v", a.Files())
		}
	})
	// Typing in its file tab saves it after the pause.
	h.Do(func() {
		tab, _ := s.Tab(files.TabID(p))
		s.SetTabDirty(tab.ID, true) // what an edit does
		s.Bus.Publish(files.Edited{Path: p})
	})
	h.Eventually(t, func() bool { return b.has("write " + p + " package main\n\nfunc main() {\n\t\n}\n") })

	// Rename: the tab follows.
	h.Do(func() { a.RenameFile(p, "play.go") })
	np := "/s/files/play.go"
	h.Eventually(t, func() bool {
		_, oldOpen := s.Tab(files.TabID(p))
		_, newOpen := s.Tab(files.TabID(np))
		return !oldOpen && newOpen && b.has("renameFile "+p+" play.go")
	})
	h.Eventually(t, func() bool { return len(a.Files()) == 1 && a.Files()[0].Path == np })

	// Delete asks, then closes the tab.
	h.Do(func() { a.DeleteFile(a.Files()[0]) })
	d := waitDialog(t, s)
	if d.Title != `Delete scratch file "play.go"?` {
		t.Errorf("confirm %q", d.Title)
	}
	s.Dialogs.Answer(d, 0)
	h.Eventually(t, func() bool { _, open := s.Tab(files.TabID(np)); return !open && len(a.Files()) == 0 })
}

func TestPanelDraws(t *testing.T) {
	s, h, a, b := setup(t)
	b.items = []scratch.Scratch{{ID: "q", Name: "Query", Kind: scratch.SQL}}
	b.files["/s/files/a.json"] = "{}"
	h.Do(a.Load)
	h.Eventually(t, func() bool { return len(a.Items()) == 1 })
	h.Do(func() {
		gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(260, 400)), Now: time.Now()}
		a.p.Layout(gtx)
		a.p.startRename("s:q", "Query")
		a.p.Layout(gtx)
		a.p.commitRename(listRow{pad: &a.items[0]}, "Big query")
	})
	h.Eventually(t, func() bool { return b.has("rename q Big query") })
	if len(s.Toasts()) != 0 {
		t.Errorf("toasts %q", s.Toasts())
	}
}
