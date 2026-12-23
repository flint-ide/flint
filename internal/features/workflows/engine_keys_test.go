package workflows

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"flint/internal/feature"
)

const groupWorkflow = `## Plan

Plan it.

## Test
type: script
run: test
parallel: checks
on-fail: Plan

## Lint
type: script
run: lint
parallel: checks
on-fail: Plan

## Review
type: review
parallel: checks
on-fail: Plan

## Approve
type: gate
`

// memberChat waits for the chat of step i, a member of the current group.
func (f *fixture) memberChat(id string, i int) string {
	f.t.Helper()
	r := f.waitFor(id, "a chat for a member", func(r Run) bool {
		return r.Records[i].State == StepRunning && r.Records[i].Chat != ""
	})
	return r.Records[i].Chat
}

// worktree makes the folder of run id's task and returns it.
func (f *fixture) worktree(id string) string {
	f.t.Helper()
	r, _ := f.e.get(id)
	dir := f.h.AllAgentTasks()[r.Task].Worktree
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	return dir
}

func TestEngineGroupRunsTogether(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "checks.md"), groupWorkflow)
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Output: "ok"}, nil)
	f.h.SetRunResult("lint", feature.RunResult{ID: "run-l", Output: "clean"}, nil)
	v := f.start("checks")
	f.finishFirst(v.ID, "RESULT: DONE")
	chat := f.memberChat(v.ID, 3)
	// The scripts ended while the review still runs: the group waits for it.
	r := f.waitFor(v.ID, "the scripts' ends", func(r Run) bool {
		return r.Records[1].State == StepDone && r.Records[2].State == StepDone
	})
	if r.Current != 1 || r.State != StateRunning || r.Records[1].RunTab != "run-t" || r.Records[2].RunTab != "run-l" {
		t.Fatalf("while the review runs: %s at %d %+v", r.State, r.Current, r.Records[1:3])
	}
	calls := f.h.StepChats()
	if len(calls) != 1 || !calls[0].Reviewer || !strings.Contains(calls[0].Prompt, "at the same time as this one (Test, Lint)") {
		t.Errorf("review chat %+v", calls)
	}
	f.h.SetChatOutput(chat, "RESULT: PASS")
	f.h.FinishChat(chat, feature.ChatResult{State: "finished"})
	r = f.waitFor(v.ID, "the gate", func(r Run) bool { return r.State == StateWaiting })
	if r.Current != 4 {
		t.Errorf("at %d", r.Current)
	}
	if tr, _ := f.e.taskRun(v.Task); !tr.AtLastStep {
		t.Error("at the gate, the last step")
	}
}

func TestEngineGroupFailureSendsBackOnce(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "checks.md"), groupWorkflow)
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Code: 1, Output: "FAIL TestFlag"}, nil)
	f.h.SetRunResult("lint", feature.RunResult{ID: "run-l"}, nil)
	v := f.start("checks")
	f.finishFirst(v.ID, "RESULT: DONE")
	chat := f.memberChat(v.ID, 3)
	f.h.SetChatOutput(chat, "Missing a test.\nRESULT: FAIL")
	f.h.FinishChat(chat, feature.ChatResult{State: "finished"})
	plan := f.chatOf(v.ID, 0)
	r, _ := f.e.get(v.ID)
	if r.Records[0].Attempts != 2 || r.Records[1].State != StepPending {
		t.Errorf("records %+v", r.Records)
	}
	var prompt string
	for _, c := range f.h.StepChats() {
		if c.Reviewer {
			continue
		}
		prompt = c.Prompt
	}
	for _, want := range []string{"FAIL TestFlag", "Missing a test.", `The step "Test" failed`, `The step "Review" failed`} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the plan's prompt lacks %q", want)
		}
	}
	_ = plan
}

func TestEngineGroupStopAndChanged(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "checks.md"), groupWorkflow)
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t"}, nil)
	f.h.SetRunResult("lint", feature.RunResult{ID: "run-l", Changed: []string{".claude/settings.json"}}, nil)
	v := f.start("checks")
	f.finishFirst(v.ID, "RESULT: DONE")
	// The review's chat may open before or after the lint stops the run;
	// either way nothing is left running.
	r := f.waitFor(v.ID, "the stop", func(r Run) bool { return r.State == StateStopped })
	if !strings.Contains(r.Log[len(r.Log)-1].Text, ".claude/settings.json") {
		t.Errorf("log %+v", r.Log[len(r.Log)-1])
	}
	f.e.wg.Wait()
	for _, c := range f.h.StepChats() {
		if c.Chat != "" && !slices.Contains(f.h.Stopped(), c.Chat) { // "": refused, the run was stopped
			t.Errorf("the chat %s still runs", c.Chat)
		}
	}
	if r, _ := f.e.get(v.ID); r.Records[3].State == StepRunning {
		t.Error("the review is still running")
	}
}

func TestEngineArtifacts(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "planned.md"), "## Plan\nartifacts: PLAN.md, notes/a.txt\n\nPlan it.\n\n## Do\n\nDo it.\n")
	v := f.start("planned")
	wt := f.worktree(v.ID)
	writeFile(t, filepath.Join(wt, "notes", "a.txt"), "notes")
	r := f.finishFirst(v.ID, "RESULT: DONE")
	if r.State != StateFailed || r.Error != "the step did not leave PLAN.md" || !strings.Contains(r.Feedback, "the step did not leave PLAN.md") {
		t.Fatalf("missing file: %s %q %q", r.State, r.Error, r.Feedback)
	}
	// A link is refused, also one that stays in the worktree.
	if err := os.Symlink(filepath.Join(wt, "notes", "a.txt"), filepath.Join(wt, "PLAN.md")); err != nil {
		t.Fatal(err)
	}
	if err := f.api.Retry(v.ID); err != nil {
		t.Fatal(err)
	}
	r = f.finishChat(v.ID, 0, "RESULT: DONE")
	if r.Error != "PLAN.md is a link: an artifact must be a file in the worktree" {
		t.Fatalf("link: %q", r.Error)
	}
	if !strings.Contains(f.h.StepChats()[0].Prompt, "the step did not leave PLAN.md") {
		t.Error("Retry's chat was not told what is missing")
	}
	_ = os.Remove(filepath.Join(wt, "PLAN.md"))
	writeFile(t, filepath.Join(wt, "PLAN.md"), "1. do it")
	// Check again reads the chat and the files again.
	if err := f.api.Recheck(v.ID); err != nil {
		t.Fatal(err)
	}
	r = f.waitFor(v.ID, "the plan passed", func(r Run) bool { return r.Records[0].State == StepDone })
	kept := r.Records[0].Artifacts
	if len(kept) != 2 || !kept[0].Kept || kept[0].Size != 8 || kept[1].Path != "notes/a.txt" {
		t.Fatalf("kept %+v", kept)
	}
	content, err := f.api.Artifact(v.ID, "plan", "PLAN.md")
	if err != nil || content.Text != "1. do it" || content.Binary {
		t.Errorf("artifact %+v %v", content, err)
	}
	for _, bad := range [][2]string{{"plan", "other.md"}, {"do", "PLAN.md"}, {"nope", "PLAN.md"}, {"plan", "../PLAN.md"}} {
		if _, err := f.api.Artifact(v.ID, bad[0], bad[1]); err == nil {
			t.Errorf("Artifact(%q, %q) served a file", bad[0], bad[1])
		}
	}
	f.chatOf(v.ID, 1)
	calls := f.h.StepChats()
	if p := calls[len(calls)-1].Prompt; !strings.Contains(p, "- PLAN.md (from Plan)\n- notes/a.txt (from Plan)") {
		t.Errorf("the next prompt does not name the files: %q", p)
	}
	view := runView(r, "")
	if got := view.Steps[0].Kept; len(got) != 2 || got[0].Path != "PLAN.md" || !got[0].Kept {
		t.Errorf("view %+v", got)
	}
	copyDir := filepath.Join(f.h.Dir, artifactsDirName, v.ID)
	if info, err := os.Stat(filepath.Join(copyDir, "plan", "0")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("copy %v %v", info, err)
	}
	// Removed with the run.
	if err := f.api.Stop(v.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.api.Remove(v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(copyDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the copies outlived the run: %v", err)
	}
}

func TestEngineArtifactOfScriptSendsBack(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "report.md"), "## Code\n\nCode it.\n\n## Test\ntype: script\nrun: test\nartifacts: report.xml\non-fail: Code\n")
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Output: "ok"}, nil)
	v := f.start("report")
	f.worktree(v.ID)
	f.finishFirst(v.ID, "RESULT: DONE")
	f.chatOf(v.ID, 0)
	r, _ := f.e.get(v.ID)
	if !strings.Contains(r.Feedback, "the step did not leave report.xml") {
		t.Errorf("feedback %q", r.Feedback)
	}
}

func TestEngineArtifactBounds(t *testing.T) {
	f := newFixture(t)
	f.settings(base(func(s *Settings) { s.ArtifactMaxKiB = 1 }))
	writeFile(t, filepath.Join(ProjectDir(f.root), "planned.md"), "## Plan\nartifacts: PLAN.md\n\nPlan it.\n\n## Do\n\nDo it.\n")
	v := f.start("planned")
	wt := f.worktree(v.ID)
	writeFile(t, filepath.Join(wt, "PLAN.md"), strings.Repeat("x", 1025))
	if r := f.finishFirst(v.ID, "RESULT: DONE"); r.Error != "PLAN.md is larger than 1 KiB (workflows.artifactMaxKiB)" {
		t.Errorf("large: %q", r.Error)
	}
	writeFile(t, filepath.Join(wt, "PLAN.md"), "")
	if err := f.api.Recheck(v.ID); err == nil {
		r, _ := f.e.get(v.ID)
		if r.Error != "PLAN.md is empty" {
			t.Errorf("empty: %q", r.Error)
		}
	}
	// A link in a folder on the way out of the worktree.
	outside := tempDir(t)
	writeFile(t, filepath.Join(outside, "PLAN.md"), "secret")
	_ = os.Remove(filepath.Join(wt, "PLAN.md"))
	if err := os.Symlink(outside, filepath.Join(wt, "out")); err != nil {
		t.Fatal(err)
	}
	r, _ := f.e.get(v.ID)
	r.Steps = slices.Clone(r.Steps)
	r.Steps[0].Artifacts = []string{"out/PLAN.md"}
	if _, _, err := f.e.checkArtifacts(t.Context(), r, 0); err == nil || !strings.Contains(err.Error(), "out/PLAN.md") {
		t.Errorf("a path out of the worktree: %v", err)
	}
}

// Two members of a group that keep their files at the same time keep no
// more than the run's bound together: what one reserved counts for the
// other before either recorded its files.
func TestEngineGroupKeepsWithinTheBound(t *testing.T) {
	f := newFixture(t)
	f.settings(base(func(s *Settings) { s.ArtifactMaxKiB = maxArtifactKiB }))
	writeFile(t, filepath.Join(ProjectDir(f.root), "checks.md"), groupWorkflow)
	v := f.start("checks")
	wt := f.worktree(v.ID)
	big := strings.Repeat("x", maxRunArtifacts/2) // 16 MiB each
	writeFile(t, filepath.Join(wt, "a.bin"), big)
	writeFile(t, filepath.Join(wt, "b.bin"), big)
	r, _ := f.e.get(v.ID)
	r.Steps = slices.Clone(r.Steps)
	r.Steps[1].Artifacts = []string{"a.bin", "b.bin"}
	r.Steps[2].Artifacts = []string{"a.bin", "b.bin"}
	var kept [2][]Artifact
	var release [2]func()
	errs := make(chan error, 2)
	for k := range 2 {
		go func() {
			var err error
			kept[k], release[k], err = f.e.checkArtifacts(t.Context(), r, k+1)
			errs <- err
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if got := keptBytes(kept[0]) + keptBytes(kept[1]); got != maxRunArtifacts {
		t.Errorf("kept %d bytes together, want %d", got, maxRunArtifacts)
	}
	// Recorded in either order, the run stays within its bound and valid.
	r.Records = slices.Clone(r.Records)
	r.Records[1].Artifacts, r.Records[2].Artifacts = nil, nil
	both := r.withKept(2, kept[1]).withKept(1, kept[0])
	if got := keptBytes(both.Records[1].Artifacts) + keptBytes(both.Records[2].Artifacts); got > maxRunArtifacts {
		t.Errorf("recorded %d bytes", got)
	}
	release[0]()
	release[1]()
	f.e.mu.Lock()
	left := len(f.e.reserved)
	f.e.mu.Unlock()
	if left != 0 {
		t.Errorf("reservations left: %d", left)
	}
}

// An image is served for an <img>, from the copy as the step left it.
func TestArtifactImage(t *testing.T) {
	f := newCLIFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "shots.md"), "## Shoot\nartifacts: a.png, b.svg, c.png\n\nx\n\n## Look\ntype: gate\n")
	v := f.start("shots")
	wt := f.worktree(v.ID)
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(wt, "a.png"), picture.String())
	writeFile(t, filepath.Join(wt, "b.svg"), "<svg onload='x()'/>")
	writeFile(t, filepath.Join(wt, "c.png"), "no picture")
	f.finishFirst(v.ID, "RESULT: DONE")
	f.waitFor(v.ID, "the gate", atGate)
	for path, mime := range map[string]string{"a.png": "image/png", "b.svg": "image/svg+xml"} {
		if img, err := f.api.ArtifactImage(v.ID, "shoot", path); err != nil || !strings.HasPrefix(img.DataURL, "data:"+mime+";base64,") {
			t.Errorf("%s: %+v, %v", path, img, err)
		}
	}
	for _, path := range []string{"c.png", "d.png", "../a.png"} {
		if img, err := f.api.ArtifactImage(v.ID, "shoot", path); err == nil {
			t.Errorf("%s: %+v", path, img)
		}
	}
	copied := keptPath(f.e.artifactsRoot(), v.ID, "shoot", 0)
	if _, errs, code := f.flint("", "run", "artifact", v.ID, "--step", "shoot", "--path", "a.png"); code == 0 || !strings.Contains(errs, "Flint's copy: "+copied) {
		t.Errorf("run artifact: %d, %q", code, errs)
	}
	writeFile(t, copied, "another picture")
	if _, err := f.api.ArtifactImage(v.ID, "shoot", "a.png"); err == nil || !strings.Contains(err.Error(), "it is not what the step left") {
		t.Errorf("a changed copy: %v", err)
	}
}

func TestStartSweepsArtifactsOfUnknownRuns(t *testing.T) {
	f := newFixture(t)
	stale := filepath.Join(f.h.Dir, artifactsDirName, "0123456789abcdef", "plan", "0")
	writeFile(t, stale, "old")
	f.restart()
	if _, err := os.Stat(filepath.Dir(filepath.Dir(stale))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale copies kept: %v", err)
	}
}

const conditionWorkflow = `## Code

Code it.

## Docs review
type: review
if: changed docs/**, *.md

## Second look
type: review
if: Docs review skipped

## Approve
type: gate
`

func TestEngineConditions(t *testing.T) {
	cases := []struct {
		name    string
		paths   []string
		err     error
		docs    bool // the docs review runs
		logNote string
	}{
		{"no doc changed", []string{"main.go"}, nil, false, ""},
		{"a doc changed", []string{"main.go", "x/README.md"}, nil, true, ""},
		{"git fails: the step runs", nil, errors.New("more than 20000 files changed"), true, "could not tell which files changed (more than 20000 files changed): the step runs"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			var asked []string
			f.e.changedPaths = func(_ context.Context, worktree, base string) ([]string, error) {
				asked = append(asked, worktree+"@"+base)
				return c.paths, c.err
			}
			writeFile(t, filepath.Join(ProjectDir(f.root), "cond.md"), conditionWorkflow)
			v := f.start("cond")
			f.finishFirst(v.ID, "RESULT: DONE")
			if c.docs {
				chat := f.memberChat(v.ID, 1)
				f.h.SetChatOutput(chat, "RESULT: PASS")
				f.h.FinishChat(chat, feature.ChatResult{State: "finished"})
			}
			// Second look runs only when the docs review was skipped.
			if !c.docs {
				chat := f.memberChat(v.ID, 2)
				f.h.SetChatOutput(chat, "RESULT: PASS")
				f.h.FinishChat(chat, feature.ChatResult{State: "finished"})
			}
			r := f.waitFor(v.ID, "the gate", func(r Run) bool { return r.State == StateWaiting })
			if r.Records[1].NotRun == c.docs || r.Records[2].NotRun != c.docs {
				t.Errorf("not run: docs %v, second %v", r.Records[1].NotRun, r.Records[2].NotRun)
			}
			if !c.docs && r.Records[1].Output != "no changed file matches docs/**, *.md" {
				t.Errorf("why %q", r.Records[1].Output)
			}
			if c.docs && r.Records[2].Output != "if Docs review skipped: Docs review passed" {
				t.Errorf("why %q", r.Records[2].Output)
			}
			if len(asked) != 1 || !strings.HasSuffix(asked[0], "@main") {
				t.Errorf("asked %q", asked)
			}
			if c.logNote != "" && !slices.ContainsFunc(r.Log, func(e LogEntry) bool { return e.Text == c.logNote }) {
				t.Errorf("log lacks %q", c.logNote)
			}
			if v := runView(r, ""); v.Steps[1].If != "changed docs/**, *.md" || v.Steps[2].If != "Docs review skipped" {
				t.Errorf("view if %q %q", v.Steps[1].If, v.Steps[2].If)
			}
		})
	}
}

const groupConditionWorkflow = `## Code

Code it.

## Test
type: script
run: test
parallel: checks
if: changed src/**

## Lint
type: script
run: lint
parallel: checks

## Docs review
type: review
parallel: checks
if: changed docs/**

## Approve
type: gate
`

// The conditions of a group's members are read once, before any member
// starts: a sibling's script never changes what a condition sees.
func TestEngineGroupConditionsReadBeforeTheMembers(t *testing.T) {
	f := newFixture(t)
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Output: "ok"}, nil)
	f.h.SetRunResult("lint", feature.RunResult{ID: "run-l", Output: "ok"}, nil)
	var mu sync.Mutex
	var asked, runsThen []int
	f.e.changedPaths = func(_ context.Context, _, _ string) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, 1)
		runsThen = append(runsThen, len(f.h.Runs())+len(f.h.StepChats()))
		return []string{"docs/a.md"}, nil
	}
	writeFile(t, filepath.Join(ProjectDir(f.root), "gc.md"), groupConditionWorkflow)
	v := f.start("gc")
	f.finishFirst(v.ID, "RESULT: DONE")
	chat := f.memberChat(v.ID, 3)
	f.h.SetChatOutput(chat, "RESULT: PASS")
	f.h.FinishChat(chat, feature.ChatResult{State: "finished"})
	r := f.waitFor(v.ID, "the gate", func(r Run) bool { return r.State == StateWaiting })
	if !r.Records[1].NotRun || r.Records[2].NotRun || r.Records[3].NotRun {
		t.Errorf("not run: %v %v %v", r.Records[1].NotRun, r.Records[2].NotRun, r.Records[3].NotRun)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || runsThen[0] != 0 {
		t.Errorf("changed files read %d times, after %v starts", len(asked), runsThen)
	}
	for _, call := range f.h.Runs() {
		if call.Name == "test" {
			t.Error("the script left out by its condition ran")
		}
	}
}
