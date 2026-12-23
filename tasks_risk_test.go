package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flint/internal/cli"
	"flint/internal/risk"
	"flint/internal/runner"
	"flint/internal/testrun"
)

// riskTask is a task whose agent changed code, a test, CI and a name.
func riskTask(t *testing.T) (*taskFixture, TaskView) {
	f := newTaskFixture(t)
	f.app.profiles = newProfiles()
	t.Cleanup(f.app.profiles.closeAll)
	for name, text := range map[string]string{
		"go.mod":                   "module example.com/m\n\ngo 1.22\n",
		"calc.go":                  "package m\n\nfunc Half(n int) int {\n\treturn n / 2\n}\n",
		"calc_test.go":             "package m\n\nimport \"testing\"\n\nfunc TestHalf(t *testing.T) { Half(2) }\n",
		".github/workflows/ci.yml": "on: push\n",
		"old.txt":                  "one\ntwo\nthree\n",
	} {
		commitT(t, f.repo, name, text, "add "+name)
	}
	v := f.create("Work")
	writeT(t, filepath.Join(v.Worktree, "calc.go"), "package m\n\nfunc Half(n int) int {\n\tif n < 0 {\n\t\treturn 0\n\t}\n\treturn n / 2\n}\n")
	writeT(t, filepath.Join(v.Worktree, ".github/workflows/ci.yml"), "on: [push]\n")
	writeT(t, filepath.Join(v.Worktree, "notes.txt"), "new\n")
	gitT(t, v.Worktree, "mv", "old.txt", "new.txt")
	return f, v
}

func find(t *testing.T, files []risk.File, path string) risk.File {
	t.Helper()
	i := slices.IndexFunc(files, func(f risk.File) bool { return f.Path == path })
	if i < 0 {
		t.Fatalf("%s is not in the order", path)
	}
	return files[i]
}

func TestReviewOrder(t *testing.T) {
	f, v := riskTask(t)
	order := func() []risk.File {
		files, err := f.api.ReviewOrder(context.Background(), v.ID)
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	files := order()
	var got []string
	for _, x := range files {
		got = append(got, x.Section+": "+x.Path)
	}
	want := []string{"Sensitive: .github/workflows/ci.yml", "Other changes: calc.go", "Other changes: notes.txt", "Mechanical: new.txt"}
	if !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
	if calc := find(t, files, "calc.go"); calc.Tests.State != risk.TestsUnknown || !strings.Contains(calc.Why, "not measured") {
		t.Errorf("without coverage: %+v", calc)
	}

	f.app.settings.AgentTasks.SensitivePaths = []string{"*.txt", "!.github"}
	files = order()
	if got := find(t, files, "notes.txt"); got.Section != "Sensitive" {
		t.Errorf("a path of the setting: %+v", got)
	}
	if got := find(t, files, ".github/workflows/ci.yml"); got.Group != risk.Other {
		t.Errorf("a path the setting takes out: %+v", got)
	}
	if _, err := f.api.ReviewOrder(context.Background(), "gone"); err == nil {
		t.Error("an unknown task has an order")
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.api.ReviewOrder(ended, v.ID); err == nil {
		t.Error("a request nobody waits for any more went on")
	}
}

// Coverage counts only on exactly the text the tests ran.
func TestReviewOrderUsesCoverageOfThisCodeOnly(t *testing.T) {
	f, v := riskTask(t)
	c := &CoverageAPI{app: f.app, git: f.api.git}
	state := func() string {
		files, err := f.api.ReviewOrder(context.Background(), v.ID)
		if err != nil {
			t.Fatal(err)
		}
		return find(t, files, "a.py").Tests.State
	}
	file := loadLCOV(t, c, testrun.LangPy, v.Worktree, "a.py", false)
	if got := state(); got != risk.TestsMeasured {
		t.Errorf("measured on this text: %q", got)
	}
	loadLCOV(t, c, testrun.LangPy, v.Worktree, "a.py", true)
	if got := state(); got != risk.TestsPartial {
		t.Errorf("measured by some tests: %q", got)
	}
	writeT(t, file, "a = 1\n# edited since\n")
	if got := state(); got != risk.TestsUnknown {
		t.Errorf("edited since the run: %q", got)
	}
}

func TestCLITaskCoverageAndDiff(t *testing.T) {
	f, v := riskTask(t)
	f.app.runEvents = newRunEvents(f.app)
	f.app.runs = runner.NewManager(f.app.runEvents)
	f.app.mcp, f.app.mcpSources = newMCP(f.app)
	t.Cleanup(func() {
		f.app.runs.CloseAll()
		_ = f.app.mcp.Close()
	})
	call := cli.NewCall(f.repo, []string{v.ID}, nil)
	if _, err := f.api.cliCoverage(context.Background(), call); err == nil || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Fatalf("coverage of a folder nobody trusts: %v", err)
	}
	f.app.state.TrustedFolders = []string{cleanFolder(v.Worktree)}
	res, err := f.api.cliCoverage(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	if want := "1 of 2 changed lines tested"; res.Text != want {
		t.Errorf("task coverage printed %q, want %q", res.Text, want)
	}
	if st := gitT(t, v.Worktree, "status", "--porcelain", "--ignored"); strings.Contains(st, "cover") {
		t.Errorf("the run wrote into the worktree:\n%s", st)
	}

	if res, err = f.api.cliDiff(context.Background(), call); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Text, "Not run by tests (1)\n") {
		t.Errorf("task diff:\n%s", res.Text)
	}
	for _, want := range []string{"no test ran", "Sensitive (1)\n", "touches CI and builds", "Mechanical (1)\n", "renamed, content unchanged", "4 file(s) changed"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("task diff lacks %q:\n%s", want, res.Text)
		}
	}
	raw, err := json.Marshal(res.JSON)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Files []struct{ Path string }
		Risk  []risk.File
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Files) != 4 || len(out.Risk) != 4 || out.Risk[0].Path != "calc.go" {
		t.Errorf("--json: %v\n%s", err, raw)
	}

	if res, err = f.api.cliDiff(context.Background(), cli.NewCall(f.repo, []string{v.ID}, map[string]string{"plain": ""})); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Text, "Sensitive") || !strings.HasPrefix(res.Text, "+1") {
		t.Errorf("task diff --plain:\n%s", res.Text)
	}
}
