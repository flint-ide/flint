package agents

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/input"

	"flint/internal/agenttask"
	isettings "flint/internal/settings"
	"flint/nativeui/github"
	"flint/nativeui/settings/settingstest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// compareFake is the fake backend with TaskAPI's comparison.
type compareFake struct {
	*fakeBackend
	files      []agenttask.FileRow
	compareErr error
}

func (f *compareFake) Compare(group string) (TaskComparison, error) {
	f.record("Compare %s", group)
	f.mu.Lock()
	defer f.mu.Unlock()
	var ts []ComparedTask
	for _, t := range f.tasks {
		if t.Group == group {
			ts = append(ts, ComparedTask{Task: t, Count: 1, Added: 2, Deleted: 1, MergeBase: "base-" + t.ID})
		}
	}
	return TaskComparison{Group: group, Tasks: ts, Files: slices.Clone(f.files)}, f.compareErr
}

func (f *compareFake) CompareFile(group, path string) (FileComparison, error) {
	f.record("CompareFile %s %s", group, path)
	return FileComparison{Path: path, Tasks: []TaskFileDiff{
		{TaskID: "a", Lines: []agenttask.DiffLine{{Kind: "hunk", Text: "@@ -1 +1 @@"}, {Kind: "del", Text: "x", A: 1}, {Kind: "add", Text: "y", B: 1}}},
		{TaskID: "b", Note: "binary file", Truncated: true},
		{TaskID: "c"},
	}}, nil
}

func (f *compareFake) DiffBetween(a, b, path string) (TaskFileDiff, error) {
	f.record("DiffBetween %s %s %s", a, b, path)
	return TaskFileDiff{TaskID: b, Added: 1, Deleted: 1, Lines: []agenttask.DiffLine{{Kind: "ctx", Text: "z", A: 1, B: 1}}}, nil
}

var _ CompareBackend = (*compareFake)(nil)

// setupCompare is setupWith on the fake with TaskAPI's comparison.
func setupCompare(t *testing.T, b *compareFake) (*shell.Shell, *shelltest.Host, *Area) {
	s, h := shelltest.New(t, false)
	var a *Area
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}, Trusted: map[string]bool{"/p": true}})
		a = Install(s, b)
		a.Start()
	})
	h.Eventually(t, func() bool { return a.policy != nil })
	return s, h, a
}

func groupTasks() []TaskView {
	return []TaskView{
		{ID: "a", Group: "g", Title: "Fix", Agent: "claude", Worktree: "/w/a", State: "finished", Ahead: 1, Branch: "agent/a", Base: "main"},
		{ID: "b", Group: "g", Title: "Fix", Agent: "claude", Worktree: "/w/b", State: "finished", Ahead: 1, Branch: "agent/b", Base: "main"},
		{ID: "c", Group: "g", Title: "Fix", Agent: "codex", Worktree: "/w/c", State: "finished", Stale: true, Branch: "agent/c", Base: "main"},
	}
}

func TestChangeCell(t *testing.T) {
	if ChangeCell(nil) != "—" || ChangeCell(&agenttask.FileChange{Binary: true}) != "bin" || ChangeCell(&agenttask.FileChange{Added: 2, Deleted: 3}) != "+2 −3" {
		t.Error("ChangeCell")
	}
}

// Compare: the group's files and each task's diff of the selected one, the
// direct diff between the first two live tasks, a pair chosen, a file
// selected, a refresh that keeps both, an error, Close.
func TestCompareTasks(t *testing.T) {
	b := &compareFake{fakeBackend: &fakeBackend{tasks: groupTasks()}, files: []agenttask.FileRow{
		{Path: "a.go", Changes: []*agenttask.FileChange{{Added: 2, Deleted: 1}, nil, {Untracked: true}}},
		{Path: "b.go", Changes: []*agenttask.FileChange{nil, {Binary: true}, nil}},
	}}
	s, h, a := setupCompare(t, b)
	settingstest.Install(t, s, h, isettings.Default())
	var r input.Router
	h.Do(func() { a.tasksPanel.SetActive(true) })
	h.Eventually(t, func() bool { return len(a.Tasks()) == 3 })
	h.Do(func() {
		settingstest.Frame(s, &r) // the panel's Compare button
		a.OpenCompare("g")
		if a.Comparing() != "g" || !s.ModalOpen() {
			t.Fatal("not open")
		}
	})
	h.Eventually(t, func() bool { return a.compare != nil && a.compare.file != nil && a.compare.between != nil })
	h.Do(func() {
		c := a.compare
		if c.path != "a.go" || !slices.Equal(c.pair, []string{"a", "b"}) || !b.has("CompareFile g a.go") || !b.has("DiffBetween a b a.go") {
			t.Errorf("path %q pair %v calls %v", c.path, c.pair, b.calls)
		}
		settingstest.Frame(s, &r)
		a.SelectCompareFile("b.go")
		if c.path != "b.go" || c.file != nil {
			t.Error("the file's diffs are not cleared while reading")
		}
	})
	h.Eventually(t, func() bool { return b.has("CompareFile g b.go") && a.compare.file != nil })
	h.Do(func() {
		a.SetComparePair("b", "a")
		a.SetComparePair("a", "a") // the same task twice: ignored
	})
	h.Eventually(t, func() bool { return b.has("DiffBetween b a b.go") && a.compare.between != nil })
	h.Do(func() { a.RefreshCompare() })
	h.Eventually(t, func() bool { return b.count("Compare g") == 2 && b.count("CompareFile g b.go") == 3 })
	h.Do(func() {
		if c := a.compare; c.path != "b.go" || !slices.Equal(c.pair, []string{"b", "a"}) {
			t.Errorf("refresh lost the file or the pair: %q %v", c.path, c.pair)
		}
		settingstest.Frame(s, &r)
	})
	b.mu.Lock()
	b.compareErr = errors.New("no such group of tasks (they were removed)")
	b.mu.Unlock()
	h.Do(func() { a.RefreshCompare() })
	h.Eventually(t, func() bool { return a.compare.err == "no such group of tasks (they were removed)" })
	h.Do(func() {
		settingstest.Frame(s, &r)
		a.CloseCompare()
		if a.Comparing() != "" || s.ModalOpen() {
			t.Error("not closed")
		}
	})
}

// Keeping one task of the comparison and removing the others closes it.
func TestKeepClosesCompare(t *testing.T) {
	b := &compareFake{fakeBackend: &fakeBackend{tasks: groupTasks()[:2]}}
	s, h, a := setupCompare(t, b)
	h.Do(func() { a.tasksPanel.SetActive(true) })
	h.Eventually(t, func() bool { return len(a.Tasks()) == 2 })
	h.Do(func() {
		a.OpenCompare("g")
		a.KeepTask(taskByID(a, "a"), true)
	})
	for _, want := range []string{"Merge agent/a", "Kept \"agent/a\""} {
		d := waitDialog(t, s)
		if !strings.HasPrefix(d.Title, want) {
			t.Fatalf("question %q, want %q", d.Title, want)
		}
		s.Dialogs.Answer(d, 0)
		h.Eventually(t, func() bool { return s.Dialogs.Current() != d })
	}
	h.Eventually(t, func() bool { return b.has("Remove b") && a.Comparing() == "" })
}

// A task's pull request: the GitHub area is told to follow it, its CI shows
// once published, and Fix CI / Review comments go to the GitHub area.
func TestTaskCIGlue(t *testing.T) {
	s, h, a, b := setup(t)
	var follow []github.FollowTaskCI
	var fixes []github.FixTaskCIRequest
	var reviews []github.TaskReviewRequest
	h.Do(func() {
		shell.Subscribe(s.Bus, func(e github.FollowTaskCI) { follow = append(follow, e) })
		shell.Subscribe(s.Bus, func(e github.FixTaskCIRequest) { fixes = append(fixes, e) })
		shell.Subscribe(s.Bus, func(e github.TaskReviewRequest) { reviews = append(reviews, e) })
	})
	b.mu.Lock()
	b.tasks = []TaskView{
		{ID: "t1", Worktree: "/w/t1", Branch: "agent/t1", State: "finished", PullRequest: "https://x/pr/9"},
		{ID: "t2", Worktree: "/w/t2", Branch: "agent/t2", State: "finished", PullRequest: "https://x/pr/8", Merged: true},
		{ID: "t3", Worktree: "/w/t3", Branch: "agent/t3", State: "finished"},
	}
	b.mu.Unlock()
	h.Do(func() { a.tasksPanel.SetActive(true) })
	h.Eventually(t, func() bool { return len(follow) > 0 && len(follow[len(follow)-1].Tasks) == 1 })
	if got := follow[len(follow)-1].Tasks[0]; got != (github.TaskBranch{ID: "t1", Worktree: "/w/t1", Branch: "agent/t1"}) {
		t.Errorf("%+v", got)
	}
	h.Do(func() {
		s.Bus.Publish(github.TaskCIChanged{Tasks: map[string]github.TaskCI{"t1": {State: github.RollupFailure}, "t2": {State: github.RollupSuccess}}})
	})
	h.Eventually(t, func() bool { _, ok := a.TaskCI(taskByID(a, "t1")); return ok })
	h.Do(func() {
		if _, ok := a.TaskCI(taskByID(a, "t2")); ok {
			t.Error("a merged task's CI is shown")
		}
		a.FixTaskCI(taskByID(a, "t1"))
		a.AddressTaskReview(taskByID(a, "t1"))
	})
	h.Eventually(t, func() bool {
		return len(fixes) == 1 && len(reviews) == 1 && fixes[0].ID == "t1" && reviews[0].ID == "t1"
	})
	if ciBadgeColor(github.RollupPending) == ciBadgeColor(github.RollupFailure) {
		t.Error("badge colours")
	}
}
