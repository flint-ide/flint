package preview

import (
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"

	"flint/internal/workspace"
	"flint/nativeui/files"
	"flint/nativeui/markdown"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// filesBackend is the files area's backend over a map.
type filesBackend struct {
	mu    sync.Mutex
	files map[string]string
	reads []string
}

func (f *filesBackend) InitialFolder() string                     { return "" }
func (f *filesBackend) InitialFiles() []string                    { return nil }
func (f *filesBackend) RecentFolders() []string                   { return nil }
func (f *filesBackend) PickFolder() (string, error)               { return "", nil }
func (f *filesBackend) OpenFolder(p string) (string, error)       { return p, nil }
func (f *filesBackend) AddRoot(p string) (string, error)          { return p, nil }
func (f *filesBackend) IsTrusted(string) bool                     { return true }
func (f *filesBackend) ListDir(string) ([]workspace.Entry, error) { return nil, nil }
func (f *filesBackend) WriteFile(p, c string) error               { return nil }
func (f *filesBackend) IndexFiles(string) (int, error)            { return 0, nil }
func (f *filesBackend) RemoveRoot(string) error                   { return nil }
func (f *filesBackend) CreateFile(d, n string) (string, error)    { return d + "/" + n, nil }
func (f *filesBackend) CreateFolder(d, n string) (string, error)  { return d + "/" + n, nil }
func (f *filesBackend) RenamePath(p, n string) (string, error)    { return p, nil }
func (f *filesBackend) TrashPaths(ps []string) ([]string, error)  { return ps, nil }
func (f *filesBackend) RevealInFinder(string) error               { return nil }
func (f *filesBackend) TrustFolder(string) error                  { return nil }
func (f *filesBackend) ReadFile(p string) (workspace.FileContent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, p)
	c, ok := f.files[p]
	if !ok {
		return workspace.FileContent{}, errors.New("no such file")
	}
	return workspace.FileContent{Content: c}, nil
}

func (f *filesBackend) read() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reads...)
}

type fakeBackend struct {
	mu   sync.Mutex
	urls []string
}

func (b *fakeBackend) OpenURL(u string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.urls = append(b.urls, u)
	return nil
}

func (b *fakeBackend) opened() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.urls...)
}

func setup(t *testing.T, fs map[string]string) (*shell.Shell, *shelltest.Host, *Area, *filesBackend, *fakeBackend) {
	s, h := shelltest.New(t, false)
	fb := &filesBackend{files: fs}
	b := &fakeBackend{}
	var a *Area
	h.Do(func() {
		files.Install(s, fb)
		a = Install(s, b)
	})
	return s, h, a, fb, b
}

func frame(c shell.TabContent) {
	gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(800, 600))}
	c.Layout(gtx)
}

func writePNG(t *testing.T, path string) {
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
}

func TestImagesOpenInTheImageView(t *testing.T) {
	dir := t.TempDir()
	pic := filepath.Join(dir, "pic.png")
	writePNG(t, pic)
	s, h, _, fb, _ := setup(t, map[string]string{})

	s.Bus.Publish(files.OpenFileRequest{Path: pic})
	h.Eventually(t, func() bool { _, ok := s.Tab(files.TabID(pic)); return ok })
	var it *imageTab
	h.Do(func() {
		tab, _ := s.Tab(files.TabID(pic))
		it, _ = tab.Content.(*imageTab)
		if it == nil || tab.Kind != files.TabKind || tab.Title != "pic.png" || s.ActiveTab() != tab.ID {
			t.Fatalf("tab %+v", tab)
		}
	})
	it.iv.Wait()
	h.Do(func() {
		frame(it)
		if got := it.iv.Size(); got != image.Pt(3, 2) {
			t.Errorf("image size %v", got)
		}
		if it.iv.OnToggleSource != nil {
			t.Error("a PNG has no Source button")
		}
	})
	if r := fb.read(); len(r) != 0 {
		t.Errorf("the files area read %q", r)
	}
	// A change on disk reads it again.
	s.Bus.Publish(files.Changed{Paths: []string{pic}})
	h.Do(func() {})
	it.iv.Wait()
}

func TestSVGSourceToggle(t *testing.T) {
	dir := t.TempDir()
	svg := filepath.Join(dir, "logo.svg")
	src := `<svg xmlns="http://www.w3.org/2000/svg"/>`
	if err := os.WriteFile(svg, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	s, h, a, _, _ := setup(t, map[string]string{svg: src})
	s.Bus.Publish(files.OpenFileRequest{Path: svg})
	h.Eventually(t, func() bool { _, ok := s.Tab(files.TabID(svg)); return ok })
	h.Do(func() {
		tab, _ := s.Tab(files.TabID(svg))
		it := tab.Content.(*imageTab)
		if it.iv.OnToggleSource == nil {
			t.Fatal("no Source button for an SVG")
		}
		it.iv.OnToggleSource()
		if !a.SVGSource(svg) {
			t.Error("source not on")
		}
	})
	h.Eventually(t, func() bool {
		tab, ok := s.Tab(files.TabID(svg))
		if !ok {
			return false
		}
		_, img := tab.Content.(*imageTab)
		return !img
	})
	// Back to the image (the store's toggle).
	h.Do(func() { a.ToggleSVGSource(svg) })
	h.Eventually(t, func() bool {
		tab, ok := s.Tab(files.TabID(svg))
		if !ok {
			return false
		}
		_, img := tab.Content.(*imageTab)
		return img
	})
}

func TestMarkdownModesAndCommands(t *testing.T) {
	s, h, a, _, b := setup(t, map[string]string{"/p/README.md": "# One\n\ntext\n\n## Two\n", "/p/a.go": "package a\n"})
	toggle, _ := s.Commands.Get("preview.toggleMarkdown")
	side, _ := s.Commands.Get("preview.markdownSide")
	if toggle.Keys != "" && toggle.Keys != "Mod+Shift+V" {
		t.Errorf("keys %q", toggle.Keys)
	}
	s.Bus.Publish(files.OpenFileRequest{Path: "/p/a.go"})
	h.Eventually(t, func() bool { _, ok := s.Tab(files.TabID("/p/a.go")); return ok })
	h.Do(func() {
		if toggle.When() || side.When() {
			t.Error("preview commands on a Go file")
		}
	})
	s.Bus.Publish(files.OpenFileRequest{Path: "/p/README.md"})
	h.Eventually(t, func() bool { _, ok := s.Tab(files.TabID("/p/README.md")); return ok })
	var md *mdTab
	h.Do(func() {
		md = a.md["/p/README.md"]
		if md == nil || !toggle.When() {
			t.Fatal("no Markdown tab, or the command is off")
		}
		tab, _ := s.Tab(files.TabID("/p/README.md"))
		frame(tab.Content)
		if md.pulled {
			t.Error("the preview read the text in editor mode")
		}
		toggle.Run()
		if a.Mode("/p/README.md") != markdown.ModePreview {
			t.Errorf("mode %q", a.Mode("/p/README.md"))
		}
		frame(tab.Content)
		if len(md.view.Doc().Headings) != 2 {
			t.Errorf("headings %d", len(md.view.Doc().Headings))
		}
		toggle.Run()
		if a.Mode("/p/README.md") != markdown.ModeEditor {
			t.Errorf("mode %q", a.Mode("/p/README.md"))
		}
		side.Run()
		if a.Mode("/p/README.md") != markdown.ModeSplit {
			t.Errorf("mode %q", a.Mode("/p/README.md"))
		}
		frame(tab.Content)
		if md.top != 1 {
			t.Errorf("top line %d", md.top)
		}
		// Typing reaches the preview after the pause.
		md.ed.SetText("# One\n\n## Two\n\n## Three\n")
		s.Bus.Publish(files.Edited{Path: "/p/README.md", Editor: md.ed})
	})
	h.Eventually(t, func() bool { return len(md.view.Doc().Headings) == 3 })

	// Links: the web in the browser, workspace files in a tab.
	h.Do(func() {
		a.onLink(markdown.Link{Kind: markdown.LinkExternal, Href: "https://example.com"})
		a.onLink(markdown.Link{Kind: markdown.LinkFile, Path: "/p/a.go"})
	})
	h.Eventually(t, func() bool { return len(b.opened()) == 1 && s.ActiveTab() == files.TabID("/p/a.go") })

	s.Bus.Publish(files.EditorClosed{Path: "/p/README.md"})
	h.Eventually(t, func() bool { return a.md["/p/README.md"] == nil })
}

func TestLineOfRow(t *testing.T) {
	folds := [][2]int{{2, 5}, {10, 12}}
	for row, want := range map[int]int{0: 0, 2: 2, 3: 6, 7: 10, 8: 13} {
		if got := lineOfRow(row, folds); got != want {
			t.Errorf("lineOfRow(%d) = %d, want %d", row, got, want)
		}
	}
}
