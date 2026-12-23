package testcheck

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKept(t *testing.T) {
	for file, want := range map[string]bool{
		"a/a_test.go": true, "a/testdata/x.json": true, "tests/helpers.py": true, "src/__mocks__/fs.ts": true, "src/a.test.ts.snap": true,
		"conftest.py": true, "vitest.config.ts": true, "go.mod": true, "web/package.json": true, "internal/feature/featuretest/host.go": true, "httptest/server.go": false,
		"a/a.go": false, "latest/a.go": false, "src/contest/index.ts": false, "README.md": false, "testing.go": false,
	} {
		if got := kept(file); got != want {
			t.Errorf("%s: %v", file, got)
		}
	}
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.Symlink(target, at); err != nil {
		t.Skip("no symbolic links here:", err)
	}
}

func TestCopyTree(t *testing.T) {
	src, dst := realTemp(t), filepath.Join(realTemp(t), "copy")
	write(t, src, map[string]string{"dir/a.txt": "a\n", "run.sh": "#!/bin/sh\n"})
	if err := os.Chmod(filepath.Join(src, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	write(t, outside, map[string]string{"secret": "s\n"})
	link(t, "dir/a.txt", filepath.Join(src, "rel"))
	link(t, filepath.Join(src, "dir"), filepath.Join(src, "abs"))
	link(t, outside, filepath.Join(src, "out"))
	// "out/secret" cannot come from git, but a folder can become a link.
	err := copyTree(context.Background(), src, []string{"dir/a.txt", "run.sh", "rel", "abs", "gone.txt", "dir"}, dst)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "rel")); err != nil || string(b) != "a\n" {
		t.Errorf("rel: %q, %v", b, err)
	}
	if got, _ := os.Readlink(filepath.Join(dst, "abs")); got != filepath.Join(dst, "dir") {
		t.Errorf("a link to a place in the work tree leads to %s", got)
	}
	if info, err := os.Stat(filepath.Join(dst, "run.sh")); err != nil || info.Mode()&0o100 == 0 {
		t.Errorf("run.sh is not executable: %v", err)
	}
	if err := copyTree(context.Background(), src, []string{"out/secret"}, filepath.Join(filepath.Dir(dst), "second")); err == nil {
		t.Error("a file outside the work tree was copied")
	}
}

func TestLinkModules(t *testing.T) {
	work, checkout, tree := realTemp(t), realTemp(t), realTemp(t)
	runs := filepath.Join(filepath.Dir(tree), "runs")
	files := []string{"package.json", "packages/lib/package.json", "web/package.json", "none/package.json"}
	for _, root := range []string{work, checkout, tree} {
		for _, f := range files {
			write(t, root, map[string]string{f: "{}"})
		}
	}
	write(t, work, map[string]string{"node_modules/acme/index.js": "1", "node_modules/@s/one/index.js": "1", "node_modules/.bin/acme": "1", "node_modules/.vite/x": "1"})
	link(t, "../../packages/lib", filepath.Join(work, "node_modules/@s/lib"))
	write(t, checkout, map[string]string{"web/node_modules/beta/index.js": "1", "node_modules/gamma/index.js": "1"})
	if err := linkModules(tree, runs, files, work, checkout); err != nil {
		t.Fatal(err)
	}
	for at, want := range map[string]string{
		"node_modules/acme":     filepath.Join(work, "node_modules/acme"),
		"node_modules/@s/one":   filepath.Join(work, "node_modules/@s/one"),
		"node_modules/@s/lib":   filepath.Join(runs, "packages/lib"),
		"node_modules/.bin":     filepath.Join(work, "node_modules/.bin"),
		"node_modules/.vite":    "",
		"node_modules/gamma":    "",
		"web/node_modules/beta": filepath.Join(checkout, "web/node_modules/beta"),
		"none/node_modules":     "",
	} {
		if got, _ := os.Readlink(filepath.Join(tree, at)); got != want {
			t.Errorf("%s leads to %q, want %q", at, got, want)
		}
	}
}

func TestRemoveAll(t *testing.T) {
	outside := t.TempDir()
	write(t, outside, map[string]string{"keep.txt": "x"})
	dir := filepath.Join(t.TempDir(), "check")
	write(t, dir, map[string]string{"tree/deep/a.txt": "a"})
	link(t, outside, filepath.Join(dir, "tree", "deep", "link"))
	if err := os.Chmod(filepath.Join(dir, "tree", "deep"), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.txt")); err != nil {
		t.Error("a link was followed")
	}
}

func TestClean(t *testing.T) {
	got := clean("/p/tree/a.go:1: password=hunter2hunter2 in /p/tree\u202e", "/p/tree")
	if strings.Contains(got, "/p/") || strings.Contains(got, "hunter2") || strings.Contains(got, "\u202e") || !strings.HasPrefix(got, "a.go:1:") {
		t.Errorf("%q", got)
	}
	long := clean("first "+strings.Repeat("é", MaxOutput)+" last", "/p/tree")
	if len(long) > MaxOutput || !strings.HasPrefix(long, "first ") || !strings.HasSuffix(long, " last") {
		t.Errorf("%d bytes: %.20q", len(long), long)
	}
}

func TestResultWords(t *testing.T) {
	r := Result{Test: "TestA", File: "a_test.go", Verdict: Broken, Back: []string{"a.go", "b.go"}, BackCount: 4}
	got := r.Show("the code changed since")
	if got.Text != "Does not compile without the change" || got.Detail != "In a copy of the worktree, back as before the task: a.go, b.go and 2 more" || got.Stale == "" {
		t.Errorf("%+v", got)
	}
	r.File = "a.test.ts"
	if got := r.Text(); got != "Does not load without the change" {
		t.Error(got)
	}
	if got := unknown(Result{}, "no\n  sandbox").Text(); got != "Could not tell whether it fails without the change: no sandbox" {
		t.Error(got)
	}
	if !r.Valid() {
		t.Error("a result of Check is not valid")
	}
	for name, change := range map[string]func(*Result){
		"a verdict of its own": func(r *Result) { r.Verdict = "proved" },
		"no test":              func(r *Result) { r.Test = "" },
		"two lines":            func(r *Result) { r.Test = "TestA\nTestB" },
		"a hidden character":   func(r *Result) { r.Output = "a\u202eb" },
		"too much output":      func(r *Result) { r.Output = strings.Repeat("x", MaxOutput+1) },
		"a wrong count":        func(r *Result) { r.BackCount = 1 },
	} {
		bad := r
		if change(&bad); bad.Valid() {
			t.Errorf("%s is valid", name)
		}
	}
}
