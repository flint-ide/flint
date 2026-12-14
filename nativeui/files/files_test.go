package files

import (
	"errors"
	"path"
	"reflect"
	"strings"
	"sync"
	"testing"

	"flint/internal/workspace"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

type fakeBackend struct {
	mu      sync.Mutex
	written map[string]string
	trusted bool
	files   map[string]string
	calls   []string
	count   int
}

func (f *fakeBackend) call(c string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
}

func (f *fakeBackend) callsNow() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeBackend) setFile(p, c string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[p] = c
}

func (f *fakeBackend) IndexFiles(r string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count, nil
}
func (f *fakeBackend) RemoveRoot(p string) error { f.call("remove " + p); return nil }
func (f *fakeBackend) CreateFile(d, n string) (string, error) {
	f.call("file " + d + "/" + n)
	f.setFile(d+"/"+n, "")
	return d + "/" + n, nil
}
func (f *fakeBackend) CreateFolder(d, n string) (string, error) {
	f.call("folder " + d + "/" + n)
	return d + "/" + n, nil
}
func (f *fakeBackend) RenamePath(p, n string) (string, error) {
	f.call("rename " + p + " " + n)
	return path.Join(path.Dir(p), n), nil
}
func (f *fakeBackend) TrashPaths(ps []string) ([]string, error) {
	f.call("trash " + strings.Join(ps, ","))
	return ps, nil
}
func (f *fakeBackend) RevealInFinder(p string) error { f.call("reveal " + p); return nil }
func (f *fakeBackend) TrustFolder(p string) error    { f.call("trust " + p); return nil }

func (f *fakeBackend) InitialFolder() string                     { return "" }
func (f *fakeBackend) InitialFiles() []string                    { return nil }
func (f *fakeBackend) RecentFolders() []string                   { return []string{"/old"} }
func (f *fakeBackend) PickFolder() (string, error)               { return "", nil }
func (f *fakeBackend) OpenFolder(p string) (string, error)       { return p, nil }
func (f *fakeBackend) AddRoot(p string) (string, error)          { return p, nil }
func (f *fakeBackend) IsTrusted(string) bool                     { return f.trusted }
func (f *fakeBackend) ListDir(string) ([]workspace.Entry, error) { return nil, nil }
func (f *fakeBackend) ReadFile(p string) (workspace.FileContent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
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

func TestNamesAndPaths(t *testing.T) {
	if from, to := StemRange("main.go", false); from != 0 || to != 4 {
		t.Errorf("StemRange file = %d,%d", from, to)
	}
	if _, to := StemRange(".env", false); to != 4 {
		t.Errorf("StemRange dotfile = %d", to)
	}
	if _, to := StemRange("a.b", true); to != 3 {
		t.Errorf("StemRange dir = %d", to)
	}
	for _, c := range []struct{ name, current, want string }{
		{" ", "", "A name is required"},
		{"..", "", `".." is not a valid name`},
		{"a/b", "", `Names cannot contain "/"`},
		{"README.md", "", `"README.md" already exists here`},
		{"readme.MD", "README.md", ""}, // case-only rename of itself
		{"new.go", "", ""},
	} {
		if got := NameError(c.name, []string{"README.md", "src"}, c.current); got != c.want {
			t.Errorf("NameError(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	roots := []string{"/p", "/q"}
	if AddRootError(roots, "/p") == "" || AddRootError(roots, "/p/sub") == "" || AddRootError(roots, "/") == "" || AddRootError(roots, "/r") != "" {
		t.Error("AddRootError")
	}
	if got := topLevel([]string{"/p/a", "/p/a/b", "/p/c", "/p/a"}); !reflect.DeepEqual(got, []string{"/p/a", "/p/c"}) {
		t.Errorf("topLevel = %q", got)
	}
	if formatCount(1234567) != "1,234,567" || formatCount(12) != "12" {
		t.Error("formatCount")
	}
	if filesText(1) != "1 file" || filesText(0) != "0 files" || filesText(1234) != "1,234 files" {
		t.Error("filesText")
	}
}

func TestMinimalEdit(t *testing.T) {
	e, ok := MinimalEdit("a\nbcd\ne", "a\nbXd\ne")
	if !ok || e.From.Line != 1 || e.From.Col != 1 || e.To.Line != 1 || e.To.Col != 2 || e.Text != "X" {
		t.Fatalf("edit %+v", e)
	}
	if _, ok := MinimalEdit("x\r\ny", "x\ny"); ok {
		t.Fatal("line endings alone made an edit")
	}
	e, _ = MinimalEdit("é", "è") // two-byte runes sharing their first byte
	if e.From.Col != 0 || e.To.Col != 2 || e.Text != "è" {
		t.Fatalf("rune edit %+v", e)
	}
}

func openArea(t *testing.T, files map[string]string) (*shell.Shell, *shelltest.Host, *Area, *fakeBackend) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{written: map[string]string{}, trusted: true, files: files, count: 1234}
	var a *Area
	h.Do(func() { a = Install(s, b) })
	s.Bus.Publish(OpenFolderRequest{Path: "/p"})
	h.Eventually(t, func() bool { return len(a.Roots()) == 1 })
	return s, h, a, b
}

func fileTabOf(s *shell.Shell, p string) *fileTab {
	t, ok := s.Tab(TabID(p))
	if !ok {
		return nil
	}
	return t.Content.(*fileTab)
}

func TestOpenAtSelectsTheRange(t *testing.T) {
	s, h, _, _ := openArea(t, map[string]string{"/p/a.go": "package a\nfunc Foo() {}\n"})
	s.Bus.Publish(OpenFileRequest{Path: "/p/a.go", Line: 2, From: 5, To: 8})
	h.Eventually(t, func() bool { return fileTabOf(s, "/p/a.go") != nil })
	h.Do(func() {
		ed := fileTabOf(s, "/p/a.go").ed
		if got := ed.SelectedText(); got != "Foo" {
			t.Errorf("selected %q", got)
		}
	})
	s.Bus.Publish(OpenFileRequest{Path: "/p/a.go", Line: 1, From: 0, To: 7}) // already open
	h.Eventually(t, func() bool { return fileTabOf(s, "/p/a.go").ed.SelectedText() == "package" })
}

func TestAddRootRequestAndFileCount(t *testing.T) {
	s, h, a, _ := openArea(t, map[string]string{})
	h.Eventually(t, func() bool { return a.FileCount() == 1234 })
	s.Bus.Publish(AddRootRequest{Path: "/p/inner"})
	h.Eventually(t, func() bool { return len(s.Toasts()) == 1 })
	s.Bus.Publish(AddRootRequest{Path: "/w"})
	h.Eventually(t, func() bool { return reflect.DeepEqual(a.Roots(), []string{"/p", "/w"}) })
	h.Do(func() {
		if !s.Workspace().Trusted["/w"] {
			t.Error("the added folder's trust is not in the workspace")
		}
	})
}

func TestSavingHoldsTheWriteAndConfirmsOverwrites(t *testing.T) {
	s, h, _, b := openArea(t, map[string]string{"/p/a.go": "old\n"})
	shell.Subscribe(s.Bus, func(e Saving) {
		release := e.Hold()
		s.Post(func() { // a formatter answering later
			e.Editor.SetText("tidied\n")
			release()
		})
	})
	s.Bus.Publish(OpenFileRequest{Path: "/p/a.go"})
	h.Eventually(t, func() bool { return fileTabOf(s, "/p/a.go") != nil })
	done := make(chan error, 1)
	h.Do(func() { fileTabOf(s, "/p/a.go").Save(func(err error) { done <- err }) })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	got := b.written["/p/a.go"]
	b.mu.Unlock()
	if got != "tidied\n" {
		t.Fatalf("written %q, want the tidied text", got)
	}

	// Changed on disk meanwhile: asked first; Cancel keeps the disk's.
	b.setFile("/p/a.go", "agent\n")
	h.Do(func() { fileTabOf(s, "/p/a.go").saved = "tidied\n" })
	h.Do(func() { fileTabOf(s, "/p/a.go").Save(func(err error) { done <- err }) })
	h.Eventually(t, func() bool { return s.Dialogs.Current() != nil })
	s.Dialogs.Answer(s.Dialogs.Current(), shell.DialogCancel)
	<-done
	b.mu.Lock()
	got = b.written["/p/a.go"]
	b.mu.Unlock()
	if got != "tidied\n" {
		t.Fatalf("overwritten without asking: %q", got)
	}
}

func TestReloadOnDiskChange(t *testing.T) {
	s, h, _, b := openArea(t, map[string]string{"/p/a.go": "one\ntwo\n", "/p/b.go": "b\n"})
	for _, p := range []string{"/p/a.go", "/p/b.go"} {
		s.Bus.Publish(OpenFileRequest{Path: p})
		h.Eventually(t, func() bool { return fileTabOf(s, p) != nil })
	}
	h.Do(func() { fileTabOf(s, "/p/b.go").ed.SetText("edited\n") })
	b.setFile("/p/a.go", "one\nTWO\n")
	b.setFile("/p/b.go", "agent\n")
	s.Bus.Publish(Changed{Paths: []string{"/p/a.go", "/p/b.go"}})
	h.Eventually(t, func() bool { return fileTabOf(s, "/p/a.go").ed.Text() == "one\nTWO\n" })
	h.Eventually(t, func() bool { return len(s.Toasts()) == 1 })
	h.Do(func() {
		if fileTabOf(s, "/p/b.go").ed.Text() != "edited\n" || s.Toasts()[0] != "b.go changed on disk — you have unsaved edits" {
			t.Errorf("dirty buffer: %q, toasts %q", fileTabOf(s, "/p/b.go").ed.Text(), s.Toasts())
		}
	})
}

func TestFileOperations(t *testing.T) {
	s, h, a, b := openArea(t, map[string]string{"/p/a.go": "a\n"})
	h.Do(func() { a.StartCreate("/p", NewFile) })
	h.Do(func() {
		s.SetPromptValue("n.go")
		s.AnswerPrompt(true)
	})
	h.Eventually(t, func() bool { return fileTabOf(s, "/p/n.go") != nil })

	b.setFile("/p/m.go", "")
	h.Do(func() { a.StartRename("/p/n.go", false) })
	h.Do(func() {
		if s.PromptValue() != "n.go" {
			t.Errorf("rename prompt holds %q", s.PromptValue())
		}
		s.SetPromptValue("m.go")
		s.AnswerPrompt(true)
	})
	h.Eventually(t, func() bool { return fileTabOf(s, "/p/m.go") != nil && fileTabOf(s, "/p/n.go") == nil })

	h.Do(func() { a.TrashEntries([]string{"/p/m.go", "/p"}) }) // the folder itself is never trashed
	h.Eventually(t, func() bool { return s.Dialogs.Current() != nil })
	if d := s.Dialogs.Current(); d.Title != `Move "m.go" to the Trash?` {
		t.Errorf("confirm %q", d.Title)
	}
	s.Dialogs.Answer(s.Dialogs.Current(), 0)
	h.Eventually(t, func() bool { return fileTabOf(s, "/p/m.go") == nil })

	h.Do(func() { a.CopyPaths([]string{"/p/src/x.go"}, true) })
	h.Do(func() { a.Reveal("/p/a.go") })
	h.Eventually(t, func() bool { c := b.callsNow(); return len(c) > 0 && c[len(c)-1] == "reveal /p/a.go" })
	want := []string{"file /p/n.go", "rename /p/n.go m.go", "trash /p/m.go", "reveal /p/a.go"}
	if got := b.callsNow(); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls %q", got)
	}
	if ts := s.Toasts(); ts[len(ts)-1] != "Copied src/x.go" {
		t.Fatalf("toasts %q", ts)
	}
}

func TestTreeMenu(t *testing.T) {
	s, h, a, _ := openArea(t, map[string]string{})
	var labels func([]shell.MenuItem) []string = func(items []shell.MenuItem) []string {
		var out []string
		for _, it := range items {
			if !it.Separator {
				out = append(out, it.Label)
			}
		}
		return out
	}
	h.Do(func() {
		got := labels(a.treeMenu([]menuTarget{{"/p/src/a.go", false}}))
		want := []string{"New File…", "New Folder…", "Rename…", "Move to Trash", "Copy Path", "Copy Relative Path",
			"Reveal in File Manager", "Open in Terminal", "Find in Folder…", "Add to Agent Chat"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("file menu %q", got)
		}
		got = labels(a.treeMenu([]menuTarget{{"/p", true}}))
		want = []string{"New File…", "New Folder…", "Copy Path", "Copy Relative Path", "Reveal in File Manager",
			"Open in Terminal", "Find in Folder…", "Add to Agent Chat", "Add Folder to Workspace…"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("root menu %q", got)
		}
	})
	// Other areas' groups, by order, each after one separator.
	var seen [][]TreeTarget
	h.Do(func() {
		s.Bus.Publish(TreeMenu{Order: 20, Items: func(ts []TreeTarget) []shell.MenuItem {
			seen = append(seen, ts)
			return []shell.MenuItem{{Label: "Second"}, {Separator: true}, {Label: "Third"}}
		}})
		s.Bus.Publish(TreeMenu{Order: 10, Items: func(ts []TreeTarget) []shell.MenuItem {
			if ts[0].IsDir {
				return nil
			}
			return []shell.MenuItem{{Label: "First"}}
		}})
	})
	h.Do(func() {
		items := a.treeMenu([]menuTarget{{"/p/src/a.go", false}})
		var got []string
		for _, it := range items[len(items)-7:] {
			if it.Separator {
				got = append(got, "-")
			} else {
				got = append(got, it.Label)
			}
		}
		if want := []string{"-", "Add to Agent Chat", "-", "First", "-", "Second", "-", "Third"}[1:]; !reflect.DeepEqual(got, want) {
			t.Errorf("groups %q", got)
		}
		if len(seen) != 1 || !reflect.DeepEqual(seen[0], []TreeTarget{{Path: "/p/src/a.go"}}) {
			t.Errorf("targets %v", seen)
		}
		got = labels(a.treeMenu([]menuTarget{{"/p", true}}))
		if want := []string{"Add to Agent Chat", "Second", "Third", "Add Folder to Workspace…"}; !reflect.DeepEqual(got[len(got)-4:], want) {
			t.Errorf("root groups %q", got)
		}
	})
	var asked []agentreq.AskRequest
	shell.Subscribe(s.Bus, func(r agentreq.AskRequest) { asked = append(asked, r) })
	h.Do(func() {
		for _, it := range a.treeMenu([]menuTarget{{"/p/src/a.go", false}}) {
			if it.Label == "Add to Agent Chat" {
				it.Run()
			}
		}
	})
	h.Eventually(t, func() bool {
		return len(asked) == 1 && asked[0].Prompt == "" && len(asked[0].Attachments) == 1 && asked[0].Attachments[0].Path == "/p/src/a.go"
	})
	var term []string
	shell.Subscribe(s.Bus, func(e FindInFolder) { term = append(term, "find "+e.Folder) })
	h.Do(func() {
		for _, it := range a.treeMenu([]menuTarget{{"/p/src/a.go", false}}) {
			if it.Label == "Find in Folder…" {
				it.Run()
			}
		}
	})
	h.Eventually(t, func() bool { return len(term) == 1 && term[0] == "find /p/src" })
}

func TestTrustBanner(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{written: map[string]string{}, trusted: false, files: map[string]string{}}
	var a *Area
	h.Do(func() { a = Install(s, b) })
	s.Bus.Publish(OpenFolderRequest{Path: "/p"})
	h.Eventually(t, func() bool { return a.restricted() == "/p" })
	h.Do(func() { a.TrustFolder("/p") })
	h.Eventually(t, func() bool { return s.Workspace().Trusted["/p"] && a.restricted() == "" })
}
