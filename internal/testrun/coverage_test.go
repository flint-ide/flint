package testrun

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
	run, err := PlanCoverage(Request{Lang: LangGo, Dirs: dirs, Tests: []string{"TestX"}}, out, Tools{})
	if err != nil {
		t.Fatal(err)
	}
	plan := run.Plan
	want := []string{"test", "-json", "-coverprofile", filepath.Join(out, "cover.out"), "-run", "^TestX$", "./a", "./b"}
	if got := plan.Steps[0].Args; !slices.Equal(got, want) {
		t.Errorf("args = %q, want %q", got, want)
	}
	if plan.Title != "Coverage: TestX" || !run.Partial {
		t.Errorf("title = %q, partial %v", plan.Title, run.Partial)
	}
	if run, err := PlanCoverage(Request{Lang: LangGo, Dirs: dirs}, out, Tools{}); err != nil || run.Partial {
		t.Errorf("whole packages: partial %v, %v", run.Partial, err)
	}
	for importPath, want := range map[string]string{
		"example.com/m": root, "example.com/m/a": dirs[0], "example.com/mm/a": "", "fmt": "",
	} {
		if got := plan.PackageDir(importPath); got != want {
			t.Errorf("PackageDir(%s) = %q, want %q", importPath, got, want)
		}
	}

	if _, err := PlanCoverage(Request{Lang: LangExt, Dirs: dirs}, out, Tools{}); err == nil {
		t.Error("coverage of an extension's runner planned")
	}
	if _, err := PlanCoverage(Request{Lang: LangGo, Dirs: dirs}, "out", Tools{}); err == nil {
		t.Error("relative directory accepted")
	}
}

func TestCoverChanged(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".git/HEAD": "", "go.mod": "module example.com/m\n", "main.go": "package main\n",
		"a/a.go": "package a\n", "a/a_test.go": "package a\n", "b/b.go": "package b\n", "docs/x.md": "",
		"a/testdata/t.go": "package t\n", "vendor/v/v.go": "package v\n", "_old/o.go": "package o\n",
		"tools/go.mod": "module example.com/tools\n", "tools/t.go": "package main\n",
		"web/package.json": `{"scripts":{"test":"vitest"}}`, "web/src/_cart.ts": "", "web/src/cart.test.ts": "", "web/types.d.ts": "",
		"web/node_modules/vitest/package.json": `{"version":"3.0.0","bin":"v.mjs"}`, "web/node_modules/x/x.js": "",
		"plain/package.json": `{"scripts":{"test":"node --test"}}`, "plain/a.js": "",
		"api/pyproject.toml": "[tool.pytest.ini_options]\n", "api/src/_app.py": "", "scripts/lone.py": "",
		"lib/setup.py": "", "lib/tests/test_x.py": "", "lib/x.py": "",
	})
	in := func(names ...string) []string {
		out := make([]string, len(names))
		for i, n := range names {
			out[i] = filepath.Join(root, filepath.FromSlash(n))
		}
		return out
	}
	golang := func(dirs ...string) Request { return Request{Lang: LangGo, Dirs: in(dirs...)} }
	js := func(files ...string) Request { return Request{Lang: LangJS, Dirs: in("web"), Related: in(files...)} }
	py := func(project string, files ...string) Request {
		return Request{Lang: LangPy, Dirs: in(project), Related: in(files...)}
	}
	for name, c := range map[string]struct {
		files []string
		front string
		want  Request
	}{
		"each package once":        {[]string{"b/b.go", "a/a.go", "a/a_test.go", "docs/x.md"}, "", golang("a", "b")},
		"the root package":         {[]string{"main.go"}, "", golang(".")},
		"another module":           {[]string{"tools/t.go"}, "", golang("tools")},
		"a deleted package":        {[]string{"gone/g.go", "a/deleted.go"}, "", golang("a")},
		"ignored by go":            {[]string{"a/testdata/t.go", "vendor/v/v.go", "_old/o.go", "a/a.go"}, "", golang("a")},
		"outside the folder":       {[]string{"../x/y.go", "a/a.go"}, "", golang("a")},
		"vitest":                   {[]string{"web/src/_cart.ts", "web/src/cart.test.ts", "web/types.d.ts", "web/gone.ts", "web/node_modules/x/x.js"}, "", js("web/src/_cart.ts", "web/src/cart.test.ts")},
		"not a runner for it":      {[]string{"plain/a.js", "scripts/lone.py", "a/a.go"}, "", golang("a")},
		"configured pytest":        {[]string{"api/src/_app.py"}, "", py("api", "api/src/_app.py")},
		"a folder of Python tests": {[]string{"lib/x.py", "lib/gone.py"}, "", py("lib", "lib/x.py")},
		"the file in front":        {[]string{"a/a.go", "web/src/_cart.ts", "lib/x.py"}, "web/src/_cart.ts", js("web/src/_cart.ts")},
		"its module":               {[]string{"a/a.go", "tools/t.go"}, "tools/t.go", golang("tools")},
		"a text file in front":     {[]string{"a/a.go", "docs/x.md"}, "docs/x.md", golang("a")},
		// Planning it says what is missing.
		"in front without a runner": {[]string{"a/a.go", "plain/a.js"}, "plain/a.js", Request{Lang: LangJS, Dirs: in("plain"), Related: in("plain/a.js")}},
	} {
		got, err := CoverChanged(root, c.files, c.front)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, %v, want %+v", name, got, err, c.want)
		}
	}
	if _, err := CoverChanged(root, []string{"docs/x.md"}, ""); !errors.Is(err, ErrNothingToCover) {
		t.Errorf("nothing to cover: %v", err)
	}
	base := filepath.Base(root)
	for want, files := range map[string][]string{
		"(Go in " + base + ", Go in " + filepath.Join(base, "tools") + ")":       {"a/a.go", "tools/t.go"},
		"(Go in " + base + ", JavaScript in " + filepath.Join(base, "web") + ")": {"a/a.go", "web/src/_cart.ts"},
	} {
		if _, err := CoverChanged(root, files, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("two projects: %v, want %s", err, want)
		}
	}
}
