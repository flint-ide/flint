package remotecode

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRelAndURIPath(t *testing.T) {
	root := t.TempDir()
	folder, _ := filepath.EvalSymlinks(root)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	for _, f := range []string{"a/b.go", ".git/config", "inner/x"} {
		p := filepath.Join(folder, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"out": outside, "outfile": filepath.Join(outside, "secret"), "in": filepath.Join(folder, "inner")} {
		if err := os.Symlink(target, filepath.Join(folder, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(folder, ".git"), filepath.Join(folder, "gitlink")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, abs, want string
	}{
		{"inside", filepath.Join(folder, "a/b.go"), "a/b.go"},
		{"inside, unclean", filepath.Join(folder, "a", "..", "a", "b.go"), "a/b.go"},
		{"the folder itself", folder, ""},
		{"parent", filepath.Dir(folder), ""},
		{"dotdot out", filepath.Join(folder, "../x"), ""},
		{"other absolute", "/etc/passwd", ""},
		{"a link to a file outside", filepath.Join(folder, "outfile"), ""},
		{"a link to a folder outside", filepath.Join(folder, "out", "secret"), ""},
		{"a link inside", filepath.Join(folder, "in", "x"), "in/x"},
		{".git", filepath.Join(folder, ".git/config"), ""},
		{"a link into .git", filepath.Join(folder, "gitlink", "config"), ""},
		{"relative", "a/b.go", ""},
		{"empty", "", ""},
		{"NUL", filepath.Join(folder, "a\x00/b.go"), ""},
		{"does not exist", filepath.Join(folder, "nope"), ""},
		{"windows", `C:\x\y`, ""},
	} {
		got, ok := Rel(folder, tc.abs)
		if tc.want == "" {
			if ok {
				t.Errorf("%s: Rel = %q, want a refusal", tc.name, got)
			}
			continue
		}
		if !ok || got != tc.want {
			t.Errorf("%s: Rel = %q, %v; want %q", tc.name, got, ok, tc.want)
		}
	}

	for _, tc := range []struct {
		name, uri string
		ok        bool
	}{
		{"file", "file:///a/b", true},
		{"localhost", "file://localhost/a/b", true},
		{"another host", "file://evil.example/a/b", false},
		{"jdt", "jdt://contents/x", false},
		{"untitled", "untitled:Untitled-1", false},
		{"http", "http://x/y", false},
		{"relative file", "file:a/b", false},
		{"NUL", "file:///a%00b", false},
		{"not a uri", "::", false},
	} {
		if _, ok := URIPath(tc.uri); ok != tc.ok {
			t.Errorf("%s: URIPath(%q) ok = %v", tc.name, tc.uri, ok)
		}
	}
	// A percent-encoded .. is decoded, then cleaned and refused as outside.
	if _, ok := RelURI(folder, "file://"+folder+"/%2e%2e/%2e%2e/etc/passwd"); ok {
		t.Error("an encoded .. got through")
	}
	if rel, ok := RelURI(folder, "file://"+filepath.ToSlash(folder)+"/a/b.go"); !ok || rel != "a/b.go" {
		t.Errorf("RelURI = %q, %v", rel, ok)
	}
}

func TestAbs(t *testing.T) {
	folder := t.TempDir()
	outside := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(folder, "a"), 0o755))
	must(os.MkdirAll(filepath.Join(folder, ".git"), 0o755))
	must(os.MkdirAll(filepath.Join(folder, "inner"), 0o755))
	must(os.Symlink(outside, filepath.Join(folder, "out")))
	must(os.Symlink(filepath.Join(outside, "secret"), filepath.Join(folder, "outfile")))
	must(os.Symlink(filepath.Join(outside, "not-yet"), filepath.Join(folder, "dangling")))
	must(os.Symlink(filepath.Join(folder, ".git"), filepath.Join(folder, "gitlink")))
	must(os.Symlink(filepath.Join(folder, "inner"), filepath.Join(folder, "in")))
	for _, tc := range []struct {
		rel string
		ok  bool
	}{
		{"a/b.go", true},
		{"a/new/dir/b.go", true},
		{"in/x.go", true},
		{"", false},
		{"../x", false},
		{"/etc/passwd", false},
		{".git/config", false},
		{`a\b`, false},
		{"C:/x", false},
		{"out/x.go", false},
		{"out/new/x.go", false},
		{"outfile", false},
		{"dangling", false},
		{"gitlink/config", false},
	} {
		got, err := Abs(folder, tc.rel)
		if (err == nil) != tc.ok {
			t.Errorf("Abs(%q) = %q, %v", tc.rel, got, err)
		}
		if tc.ok && got != filepath.Join(folder, filepath.FromSlash(tc.rel)) {
			t.Errorf("Abs(%q) = %q", tc.rel, got)
		}
	}
	if _, err := Abs("srv/p", "a"); err == nil {
		t.Error("a relative folder is refused")
	}
}
