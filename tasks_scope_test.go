package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flint/internal/git"
)

func TestOutsideScope(t *testing.T) {
	files := []git.FileStat{
		{Path: "src/a.go"},
		{Path: "src/sub/b.go"},
		{Path: "README.md"},
		{Path: "src/moved.go", OrigPath: "docs/old.go"},
		{Path: "docs/new.md", OrigPath: "src/old.md"},
		{Path: "x_test.go"},
	}
	for name, tc := range map[string]struct {
		scope []string
		want  []string
	}{
		"no scope":          {nil, []string{}},
		"empty scope":       {[]string{}, []string{}},
		"folder":            {[]string{"src"}, []string{"README.md", "src/moved.go", "docs/new.md", "x_test.go"}},
		"folder glob":       {[]string{"src/**"}, []string{"README.md", "src/moved.go", "docs/new.md", "x_test.go"}},
		"name at any depth": {[]string{"*.go"}, []string{"README.md", "docs/new.md"}},
		"two globs":         {[]string{"src", "docs"}, []string{"README.md", "x_test.go"}},
		"everything inside": {[]string{"**"}, []string{}},
	} {
		got := outsideScope(tc.scope, files)
		if got == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: outsideScope = %#v, want %#v", name, got, tc.want)
		}
	}
}

// A task of a defined agent with a scope marks what landed outside it; one
// without (the fixture's custom agent) marks nothing and keeps [] in JSON.
func TestTaskChangesScope(t *testing.T) {
	f := newTaskFixture(t)
	v := f.create("change things")
	commitT(t, v.Worktree, "src/b.txt", "1\n", "add b")
	writeT(t, filepath.Join(v.Worktree, "c.txt"), "new\n")

	st, err := f.api.Changes(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Scope == nil || st.Outside == nil || len(st.Scope)+len(st.Outside) != 0 || st.Count != 2 {
		t.Errorf("no scope: %+v", st)
	}

	dir := filepath.Join(f.app.configDir, "agents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scoped.md"), []byte("---\nscope: src/**\n---\nWork in src.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st = f.app.scopeChanges("scoped", st.DiffStat)
	if !slices.Equal(st.Scope, []string{"src/**"}) || !slices.Equal(st.Outside, []string{"c.txt"}) {
		t.Errorf("scoped: scope %q, outside %q", st.Scope, st.Outside)
	}
}

func TestTaskDiffTextMarksOutside(t *testing.T) {
	st := TaskChanges{
		DiffStat: git.DiffStat{Files: []git.FileStat{{Path: "src/a.go", Added: 1}, {Path: "go.mod", Added: 2, Untracked: true}}, Count: 2, Added: 3},
		Scope:    []string{"src/**"},
		Outside:  []string{"go.mod"},
	}
	text := taskDiffText(st)
	for _, want := range []string{"go.mod (outside scope) (new)", "1 file(s) outside the agent's scope (src/**)"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "src/a.go (outside") {
		t.Errorf("in-scope file marked:\n%s", text)
	}
	st.Scope, st.Outside = []string{}, []string{}
	if text := taskDiffText(st); strings.Contains(text, "scope") {
		t.Errorf("no scope, yet marked:\n%s", text)
	}
}
