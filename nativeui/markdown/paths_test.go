package markdown

import "testing"

func TestIsImageIsMarkdown(t *testing.T) {
	for _, p := range []string{"/p/logo.PNG", "/p/a.svg", "/p/a.jpeg", "/p/a.webp", "/p/a.ico", "/p/a.bmp", "/p/a.gif"} {
		if !IsImage(p) {
			t.Errorf("IsImage(%q) = false", p)
		}
	}
	if IsImage("/p/a.ts") || IsImage("/p/png") {
		t.Error("a.ts is not an image")
	}
	if !IsMarkdown("/p/README.md") || !IsMarkdown("/p/a.MDX") || !IsMarkdown("/p/a.markdown") || IsMarkdown("/p/md.go") {
		t.Error("IsMarkdown")
	}
}

// previewFiles.test.ts, "resolves relative references against the file".
func TestResolveRelative(t *testing.T) {
	for _, c := range []struct{ from, ref, want string }{
		{"/p/docs/a.md", "img/x.png", "/p/docs/img/x.png"},
		{"/p/docs/a.md", "../README.md#top", "/p/README.md"},
		{"/p/docs/a.md", "./my%20file.md", "/p/docs/my file.md"},
		{"/p/docs/a.md", "/abs/x.png", "/abs/x.png"},
		{"/p/a.md", "../../../etc/passwd", "/etc/passwd"},
		{"/p/a.md", "x.png?raw=1", "/p/x.png"},
		{"a.md", "x.png", "/x.png"},
	} {
		if got := ResolveRelative(c.from, c.ref); got != c.want {
			t.Errorf("ResolveRelative(%q, %q) = %q, want %q", c.from, c.ref, got, c.want)
		}
	}
	for _, ref := range []string{"https://x.dev", "#anchor", "mailto:a@b", "//cdn.x/y.png", "", "?q", "%zz"} {
		if got := ResolveRelative("/p/a.md", ref); got != "" {
			t.Errorf("ResolveRelative(%q) = %q, want none", ref, got)
		}
	}
}

func TestInside(t *testing.T) {
	for _, c := range []struct {
		p, root string
		want    bool
	}{
		{"/p/a", "/p", true}, {"/p", "/p", true}, {"/p/a", "/p/", true}, {"/pp/a", "/p", false}, {"/q", "/p", false},
	} {
		if got := Inside(c.p, c.root); got != c.want {
			t.Errorf("Inside(%q, %q) = %v", c.p, c.root, got)
		}
	}
}

func TestStore(t *testing.T) {
	s := NewStore()
	n := 0
	un := s.Subscribe(func() { n++ })
	if s.Mode("/a.md") != ModeEditor {
		t.Error("default mode must be editor")
	}
	s.SetMode("/a.md", ModeSplit)
	if s.Mode("/a.md") != ModeSplit || n != 1 {
		t.Errorf("mode = %v, notified %d", s.Mode("/a.md"), n)
	}
	s.SetMode("/a.md", ModeEditor)
	if len(s.markdown) != 0 {
		t.Error("editor mode must forget the entry")
	}
	if s.SVGSource("/a.svg") {
		t.Error("svg source off by default")
	}
	s.ToggleSVGSource("/a.svg")
	if !s.SVGSource("/a.svg") {
		t.Error("toggle on")
	}
	s.ToggleSVGSource("/a.svg")
	if s.SVGSource("/a.svg") || len(s.svgSource) != 0 {
		t.Error("toggle off")
	}
	un()
	s.SetMode("/b.md", ModePreview)
	if n != 4 {
		t.Errorf("notified %d times, want 4 (nothing after unsubscribe)", n)
	}
}
