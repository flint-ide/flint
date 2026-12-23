package testrun

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPlanCoverage(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	writeFiles(t, root, map[string]string{"go.mod": "module example.com/m\n", "a/a.go": "package a\n", "b/b.go": "package b\n"})
	dirs := []string{filepath.Join(root, "a"), filepath.Join(root, "b")}
	plan, profile, err := PlanCoverage(Request{Lang: LangGo, Dirs: dirs, Tests: []string{"TestX"}}, out)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(out, "cover.out"); profile != want {
		t.Errorf("profile = %s, want %s", profile, want)
	}
	want := []string{"test", "-json", "-coverprofile", profile, "-run", "^TestX$", "./a", "./b"}
	if got := plan.Steps[0].Args; !slices.Equal(got, want) {
		t.Errorf("args = %q, want %q", got, want)
	}
	if plan.Title != "Coverage: TestX" {
		t.Errorf("title = %q", plan.Title)
	}
	for importPath, want := range map[string]string{
		"example.com/m": root, "example.com/m/a": dirs[0], "example.com/mm/a": "", "fmt": "",
	} {
		if got := plan.PackageDir(importPath); got != want {
			t.Errorf("PackageDir(%s) = %q, want %q", importPath, got, want)
		}
	}

	if _, _, err := PlanCoverage(Request{Lang: LangJS, Dirs: dirs}, out); err == nil {
		t.Error("JavaScript coverage planned")
	}
	if _, _, err := PlanCoverage(Request{Lang: LangGo, Dirs: dirs}, "out"); err == nil {
		t.Error("relative directory accepted")
	}
}

func TestChangedPackages(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/m\n", "main.go": "package main\n",
		"a/a.go": "package a\n", "a/a_test.go": "package a\n", "b/b.go": "package b\n", "docs/x.md": "",
		"a/testdata/t.go": "package t\n", "vendor/v/v.go": "package v\n", "_old/o.go": "package o\n",
		"tools/go.mod": "module example.com/tools\n", "tools/t.go": "package main\n",
	})
	in := func(names ...string) []string {
		for i, n := range names {
			names[i] = filepath.Join(root, n)
		}
		return names
	}
	for name, c := range map[string]struct {
		files, want []string
	}{
		"each package once":  {[]string{"b/b.go", "a/a.go", "a/a_test.go", "docs/x.md"}, in("a", "b")},
		"the root package":   {[]string{"main.go"}, in(".")},
		"another module":     {[]string{"tools/t.go"}, in("tools")},
		"a deleted package":  {[]string{"gone/g.go", "a/deleted.go"}, in("a")},
		"ignored by go":      {[]string{"a/testdata/t.go", "vendor/v/v.go", "_old/o.go", "a/a.go"}, in("a")},
		"outside the folder": {[]string{"../x/y.go", "a/a.go"}, in("a")},
	} {
		got, err := ChangedPackages(root, c.files)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, %v, want %v", name, got, err, c.want)
		}
	}
	if _, err := ChangedPackages(root, []string{"docs/x.md"}); !errors.Is(err, ErrNoChangedPackages) {
		t.Errorf("no Go files: %v", err)
	}
	if _, err := ChangedPackages(root, []string{"a/a.go", "tools/t.go"}); err == nil || errors.Is(err, ErrNoChangedPackages) {
		t.Errorf("two modules: %v", err)
	}
}
