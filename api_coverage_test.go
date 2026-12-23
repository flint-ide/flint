package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"flint/internal/coverage"
	"flint/internal/testrun"
)

func coverageTestAPI(t *testing.T) *CoverageAPI {
	t.Helper()
	app := &App{ctx: context.Background(), profiles: newProfiles()}
	t.Cleanup(app.profiles.closeAll)
	return &CoverageAPI{app: app, git: &GitAPI{app: app}}
}

func TestCoverageLoad(t *testing.T) {
	c := coverageTestAPI(t)
	root := t.TempDir()
	source := "package a\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n"
	file := filepath.Join(root, "a.go")
	for name, text := range map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "a.go": source, "a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { A() }\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := c.app.profiles.dirs.New()
	if err != nil {
		t.Fatal(err)
	}
	plan, profile, err := testrun.PlanCoverage(testrun.Request{Lang: testrun.LangGo, Dirs: []string{root}}, dir)
	if err != nil {
		t.Fatal(err)
	}
	step := plan.Steps[0]
	cmd := exec.Command(step.Program, step.Args...)
	cmd.Dir = plan.Cwd
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")
	started := time.Now().Add(time.Second) // the files were written just now
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c.runs = map[string]coverageRun{"run": {dir: dir, profile: profile, plan: plan, started: started}}

	sum, err := c.Load("run")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Statements != 2 || sum.Covered != 1 || len(sum.Files) != 1 || sum.Files[0].Path != file {
		t.Errorf("summary = %+v", sum)
	}
	want := []coverage.Mark{{Line: 4, Status: coverage.Covered}, {Line: 8, Status: coverage.Uncovered}}
	if got := c.Marks(file, source); !slices.Equal(got, want) {
		t.Errorf("marks = %v, want %v", got, want)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the temporary directory is still there: %v", err)
	}
	if _, err := c.Load("run"); err == nil {
		t.Error("a run loaded twice")
	}
	c.Clear()
	if got := c.Marks(file, source); len(got) != 0 {
		t.Errorf("marks after Clear = %v", got)
	}
}

func TestCoverageStartFailureLeavesNothing(t *testing.T) {
	c := coverageTestAPI(t)
	if _, err := c.StartTests("x", testrun.Request{Lang: testrun.LangJS, Dirs: []string{t.TempDir()}}); err == nil {
		t.Fatal("JavaScript tests started with coverage")
	}
	if len(c.runs) != 0 {
		t.Error("the run is still registered")
	}
	dir, err := c.app.profiles.dirs.New()
	if err != nil {
		t.Fatal(err)
	}
	c.runs = map[string]coverageRun{"y": {dir: dir}}
	c.Discard("y")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("Discard left the directory: %v", err)
	}
}

func TestCoverageChangedPackages(t *testing.T) {
	c := coverageTestAPI(t)
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("go.mod", "module example.com/m\n")
	write("a/a.go", "package a\n")
	write("b/b.go", "package b\n")
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-qm", "one")
	if _, err := c.ChangedPackages(root, ""); err == nil {
		t.Error("no error without changes")
	}
	git("checkout", "-qb", "work")
	write("b/b.go", "package b\n\nvar B = 1\n")
	git("commit", "-qam", "two")
	write("c/c.go", "package c\n") // untracked
	for base, want := range map[string][]string{
		"":     {filepath.Join(root, "c")},
		"main": {filepath.Join(root, "b"), filepath.Join(root, "c")},
	} {
		got, err := c.ChangedPackages(root, base)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("base %q: %v, %v, want %v", base, got, err, want)
		}
	}
	if _, err := c.ChangedPackages(root, "--output=x"); err == nil {
		t.Error("a base that reads as a flag was accepted")
	}
}
