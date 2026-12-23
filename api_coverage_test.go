package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"flint/internal/coverage"
	"flint/internal/extensions/sandbox"
	"flint/internal/settings"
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
	cov, err := testrun.PlanCoverage(testrun.Request{Lang: testrun.LangGo, Dirs: []string{root}}, dir, testrun.Tools{})
	if err != nil {
		t.Fatal(err)
	}
	plan := cov.Plan
	step := plan.Steps[0]
	cmd := exec.Command(step.Program, step.Args...)
	cmd.Dir = plan.Cwd
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")
	started := time.Now().Add(time.Second) // the files were written just now
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c.runs = map[string]coverageRun{"run": {CoverageRun: cov, dir: dir, started: started}}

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
	root := t.TempDir()
	req := testrun.Request{Lang: testrun.LangJS, Dirs: []string{root}}
	if _, err := c.StartTests("x", req); err == nil || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Errorf("coverage in a folder nobody trusts: %v", err)
	}
	c.app.state.TrustedFolders = []string{cleanFolder(root)}
	if _, err := c.StartTests("x", req); err == nil || strings.Contains(err.Error(), "Restricted Mode") {
		t.Errorf("coverage without a package.json: %v", err)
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

func TestCoverageChanged(t *testing.T) {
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
	if _, err := c.Changed(root, "", ""); err == nil {
		t.Error("no error without changes")
	}
	git("checkout", "-qb", "work")
	write("b/b.go", "package b\n\nvar B = 1\n")
	git("commit", "-qam", "two")
	write("c/c.go", "package c\n") // untracked
	for _, tc := range []struct {
		base, file string
		want       []string
	}{
		{"", "", []string{"c"}},
		{"main", "", []string{"b", "c"}},
		{"main", filepath.Join(root, "b", "b.go"), []string{"b", "c"}},
		{"main", filepath.Join(root, "..", "x.go"), []string{"b", "c"}},
	} {
		want := testrun.Request{Lang: testrun.LangGo}
		for _, dir := range tc.want {
			want.Dirs = append(want.Dirs, filepath.Join(root, dir))
		}
		got, err := c.Changed(root, tc.base, tc.file)
		if err != nil || !reflect.DeepEqual(got, []testrun.Request{want}) {
			t.Errorf("base %q, file %q: %+v, %v, want %+v", tc.base, tc.file, got, err, want)
		}
	}
	if _, err := c.Changed(root, "--output=x", ""); err == nil {
		t.Error("a base that reads as a flag was accepted")
	}
}

// loadLCOV puts the report of one file, whose first line ran, into c.
func loadLCOV(t *testing.T, c *CoverageAPI, lang, root, name string, partial bool) string {
	t.Helper()
	return loadLCOVOf(t, c, lang, root, name, "a = 1\n", partial)
}

// loadLCOVOf is loadLCOV for a file with this text.
func loadLCOVOf(t *testing.T, c *CoverageAPI, lang, root, name, text string, partial bool) string {
	t.Helper()
	file := filepath.Join(root, name)
	writeT(t, file, text)
	tracefile := filepath.Join(t.TempDir(), "lcov.info")
	writeT(t, tracefile, "SF:"+file+"\nDA:1,1\nend_of_record\n")
	started := time.Now().Add(time.Second)
	c.mu.Lock()
	c.runs = map[string]coverageRun{"r": {lang: lang, started: started, CoverageRun: testrun.CoverageRun{
		Plan: testrun.Plan{Root: root}, Partial: partial,
		Load: func(string, time.Time) (*coverage.Report, error) {
			return coverage.LoadLCOV(tracefile, started, coverage.LCOV{Dir: root, Root: root})
		},
	}}}
	c.mu.Unlock()
	if _, err := c.Load("r"); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestCoverageKeepsAReportPerProject(t *testing.T) {
	c := coverageTestAPI(t)
	one, two := t.TempDir(), t.TempDir()
	py := loadLCOV(t, c, testrun.LangPy, one, "a.py", false)
	js := loadLCOV(t, c, testrun.LangJS, one, "a.js", false)
	other := loadLCOV(t, c, testrun.LangJS, two, "a.js", false)
	for _, f := range []string{py, js, other} {
		if got := c.Marks(f, "a = 1\n"); len(got) != 1 {
			t.Errorf("%s has %v", f, got)
		}
	}
	loadLCOV(t, c, testrun.LangJS, one, "b.js", false)
	if got := c.Marks(js, "a = 1\n"); len(got) != 0 {
		t.Errorf("an older run of the same project still counts: %v", got)
	}
	for range maxCoverageReports {
		loadLCOV(t, c, testrun.LangJS, t.TempDir(), "x.js", false)
	}
	if len(c.app.coverage.list) != maxCoverageReports || len(c.Marks(py, "a = 1\n")) != 0 {
		t.Errorf("%d reports kept", len(c.app.coverage.list))
	}
}

// The tests of a worktree a confined agent wrote never run with the user's
// rights, and neither does an interpreter it could have put there.
func TestCoverageOfASandboxedWorktree(t *testing.T) {
	f := newSandboxFixture(t)
	probeSandbox = sandbox.Probe
	needSandbox(t)
	f.app.profiles = newProfiles()
	t.Cleanup(f.app.profiles.closeAll)
	wt := f.task.Worktree
	for _, venv := range []string{filepath.Join(f.repo, ".venv"), filepath.Join(wt, ".venv")} {
		writeT(t, filepath.Join(venv, "bin", "python"), "#!/bin/sh\n")
		if err := os.Chmod(filepath.Join(venv, "bin", "python"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if python, err := f.app.pythonForTests(wt); err != nil || !strings.HasPrefix(python, f.repo+string(filepath.Separator)) {
		t.Errorf("interpreter %s, %v, want the checkout's", python, err)
	}
	f.app.settings.AgentTasks.Sandbox = settings.SandboxOff
	if python, err := f.app.pythonForTests(f.create("Unconfined").Worktree); err != nil || !strings.HasPrefix(python, f.repo+string(filepath.Separator)) {
		t.Errorf("interpreter of an unconfined task %s, %v, want the checkout's", python, err)
	}
	f.app.settings.AgentTasks.Sandbox = settings.SandboxOn
	if _, err := f.app.planPytest(testrun.Request{Lang: testrun.LangPy, Dirs: []string{wt}}); err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Errorf("pytest without the sandbox: %v", err)
	}

	outside := filepath.Join(f.home, "outside.txt")
	writeT(t, filepath.Join(wt, "go.mod"), "module x\n\ngo 1.22\n")
	writeT(t, filepath.Join(wt, "a.go"), "package x\n\nfunc A() int {\n\treturn 1\n}\n")
	writeT(t, filepath.Join(wt, "a_test.go"), "package x\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestA(t *testing.T) {\n\tA()\n\tos.WriteFile("+strconv.Quote(outside)+", nil, 0o644)\n}\n")
	dir, err := f.app.profiles.dirs.New()
	if err != nil {
		t.Fatal(err)
	}
	cov, err := testrun.PlanCoverage(testrun.Request{Lang: testrun.LangGo, Dirs: []string{wt}}, dir, testrun.Tools{})
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := f.app.confineTests(&cov.Plan, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	step := cov.Plan.Steps[0]
	cmd := exec.Command(step.Program, step.Args...)
	cmd.Dir = cov.Plan.Cwd
	cmd.Env = append(append(append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off"), cov.Plan.Env...), step.Env...)
	started := time.Now().Add(time.Second)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("the tests wrote outside the worktree")
	}
	report, err := cov.Load(dir, started)
	if err != nil {
		t.Fatal(err)
	}
	if files := report.Files(); len(files) != 1 || files[0].Covered != 1 {
		t.Errorf("files = %+v", files)
	}
}
