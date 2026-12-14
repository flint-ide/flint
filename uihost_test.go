package main

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// No package under internal/ imports the UI (docs/design/ui-host.md): Gio
// or Flint's native UI kit. The backend is the same for any UI host, and the
// headless build links none of it. Every file counts, whatever its build tags.
func TestInternalImportsNoUI(t *testing.T) {
	files := 0
	err := filepath.WalkDir("internal", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		files++
		for _, imp := range f.Imports {
			if p := strings.Trim(imp.Path.Value, "`\""); strings.HasPrefix(p, "gioui.org") || strings.HasPrefix(p, "flint/nativeui") {
				t.Errorf("%s imports %s", path, imp.Path.Value)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 100 {
		t.Fatalf("only %d Go files under internal/", files)
	}
}

// fakeHost is a UI host that records what the backend asked of it: what a
// host gets from the App.
type fakeHost struct {
	mu    sync.Mutex
	calls []string
}

var _ uiHost = (*fakeHost)(nil)

func (f *fakeHost) record(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
}

func (f *fakeHost) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeHost) Emit(name string, _ ...any) { f.record("emit " + name) }
func (f *fakeHost) Ask(_ context.Context, title, _, _ string) bool {
	f.record("ask " + title)
	return true
}
func (f *fakeHost) Choose(_ context.Context, title, _ string, buttons []string) string {
	f.record("choose " + title)
	return buttons[0]
}
func (f *fakeHost) PickFolder(title string) (string, error) {
	f.record("folder " + title)
	return "/x", nil
}
func (f *fakeHost) PickFile(title string, filters ...fileFilter) (string, error) {
	f.record("file " + title)
	return "", nil
}
func (f *fakeHost) PickSaveFile(title, _ string) (string, error) {
	f.record("save " + title)
	return "", nil
}
func (f *fakeHost) SetTitle(title string)     { f.record("title " + title) }
func (f *fakeHost) SetBackground(rgba)        { f.record("background") }
func (f *fakeHost) Raise()                    { f.record("raise") }
func (f *fakeHost) CopyText(text string)      { f.record("copy " + text) }
func (f *fakeHost) OpenURL(link string) error { f.record("open " + link); return nil }
func (f *fakeHost) SetMenu(items []menuItem)  { f.record("menu") }
func (f *fakeHost) ShowAbout()                { f.record("about") }
func (f *fakeHost) Quit()                     { f.record("quit") }

// The App reaches the window only through its UI host.
func TestAppTalksToItsUIHost(t *testing.T) {
	host := &fakeHost{}
	a := &App{ui: host}
	a.emit("early") // before the application runs: dropped
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.ctx = ctx
	a.emit("first")
	a.emit("second")
	a.setWindowTitle("t")
	a.setWindowBackground(darkBackground)
	a.copyText("c")
	if err := a.openURL("https://example.com"); err != nil {
		t.Fatal(err)
	}
	if p, err := a.pickFolder("Open folder"); p != "/x" || err != nil {
		t.Fatalf("pickFolder = %q, %v", p, err)
	}
	a.refreshMenu()
	a.showAbout()
	a.quitApp()
	a.quit()
	want := []string{"emit first", "emit second", "title t", "background", "copy c", "open https://example.com",
		"folder Open folder", "menu", "about", "quit", "quit"}
	if got := host.got(); !slices.Equal(got, want) {
		t.Fatalf("calls\n%v\nwant\n%v", got, want)
	}
}

// secondLaunch opens the folder and raises the window.
func TestSecondLaunchRaisesTheWindow(t *testing.T) {
	host := &fakeHost{}
	a := &App{ui: host, ctx: context.Background()}
	dir := t.TempDir()
	a.secondLaunch([]string{"flint", dir}, dir)
	got := strings.Join(host.got(), ",")
	if got != "emit "+eventMenuOpenFolder+",raise" {
		t.Fatalf("calls %s", got)
	}
}

// Without a window nothing reaches a host, and pickers say why.
func TestAppWithoutUIHost(t *testing.T) {
	a := &App{ctx: context.Background()}
	a.emit("x")
	a.setWindowTitle("t")
	a.setWindowBackground(lightBackground)
	a.raiseWindow()
	a.copyText("c")
	a.refreshMenu()
	a.quitApp()
	for name, pick := range map[string]func() (string, error){
		"folder": func() (string, error) { return a.pickFolder("t") },
		"file":   func() (string, error) { return a.pickFile("t") },
		"save":   func() (string, error) { return a.pickSaveFile("t", "f") },
	} {
		if _, err := pick(); !errors.Is(err, errNoWindow) {
			t.Errorf("%s picker without a window: %v", name, err)
		}
	}
}
