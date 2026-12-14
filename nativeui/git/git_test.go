package git

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	igit "flint/internal/git"
	"flint/internal/textdiff"
	"flint/internal/workspace"
	"flint/nativeui/editor"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// fake is a Backend over one repository at /r (and others in repos), with
// a log of the calls that change something.
type fake struct {
	mu        sync.Mutex
	status    map[string]igit.Status // by work tree
	statusN   int
	calls     []string
	failPush  error
	failPull  map[string]error
	stashes   []igit.Stash
	branches  []igit.Branch
	worktrees []igit.Worktree
	head      map[string]string // HEAD content by absolute path
	files     map[string]string
	blame     igit.Blame
	lastMsg   string
}

func newFake() *fake {
	return &fake{
		status: map[string]igit.Status{"/r": {Branch: "main", Head: "h1", Upstream: "origin/main", Files: []igit.FileChange{
			{Path: "a.go", Kind: igit.Modified},
			{Path: "src/new.go", Kind: igit.Untracked},
			{Path: "b.go", OrigPath: "old.go", Kind: igit.Renamed},
		}}},
		failPull: map[string]error{},
		head:     map[string]string{"/r/a.go": "one\ntwo\n"},
		files:    map[string]string{"/r/a.go": "one\nTWO\n"},
		lastMsg:  "previous message",
	}
}

func (f *fake) log(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fake) called(prefix string) bool {
	return slices.ContainsFunc(f.Calls(), func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func (f *fake) setStatus(root string, st igit.Status) {
	f.mu.Lock()
	f.status[root] = st
	f.mu.Unlock()
}

func (f *fake) Info(dir string) (RepoInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for root := range f.status {
		if within(dir, root) {
			return RepoInfo{IsRepo: true, Root: root}, nil
		}
	}
	return RepoInfo{}, nil
}

func (f *fake) Status(dir string) (igit.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statusN++
	st, ok := f.status[dir]
	if !ok {
		return igit.Status{}, errors.New("not a repository")
	}
	st.Files = slices.Clone(st.Files)
	return st, nil
}

func (f *fake) FileAt(dir, rev, path string) (igit.Revision, error) {
	f.log("FileAt " + rev + " " + path)
	return igit.Revision{Exists: true, Content: "x\n"}, nil
}

func (f *fake) HeadFile(path string) (igit.Revision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.head[path]
	return igit.Revision{Exists: ok, Content: c}, nil
}

func (f *fake) Commit(dir, message string, paths []string, amend bool) (string, error) {
	f.log(fmt.Sprintf("Commit %s %q %v %v", dir, message, paths, amend))
	return "abc1234", nil
}

func (f *fake) LastCommitMessage(string) (string, error) { return f.lastMsg, nil }

func (f *fake) Rollback(dir string, paths []string) error {
	f.log(fmt.Sprintf("Rollback %s %v", dir, paths))
	return nil
}

func (f *fake) Branches(string) ([]igit.Branch, error)    { return f.branches, nil }
func (f *fake) Worktrees(string) ([]igit.Worktree, error) { return f.worktrees, nil }

func (f *fake) Checkout(dir, name string, remote bool) error {
	f.log(fmt.Sprintf("Checkout %s %v", name, remote))
	return nil
}

func (f *fake) CreateBranch(dir, name, start string, checkout bool) error {
	f.log(fmt.Sprintf("CreateBranch %s %v", name, checkout))
	return nil
}

func (f *fake) DeleteBranch(dir, name string, force bool) error {
	f.log(fmt.Sprintf("DeleteBranch %s %v", name, force))
	if !force && name == "unmerged" {
		return fmt.Errorf("error: the branch 'unmerged' is not fully merged")
	}
	return nil
}

func (f *fake) RemoveWorktree(dir, path string, force bool) error {
	f.log(fmt.Sprintf("RemoveWorktree %s %v", path, force))
	return nil
}

func (f *fake) Fetch(dir string) error { f.log("Fetch " + dir); return nil }

func (f *fake) Pull(dir string) error {
	f.log("Pull " + dir)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failPull[dir]
}

func (f *fake) Push(dir string) error { f.log("Push " + dir); return f.failPush }

func (f *fake) DefaultWorktreePath(dir, branch string) (string, error) {
	return "/r.worktrees/" + branch, nil
}

func (f *fake) AddWorktree(dir, path, branch string, newBranch bool, base string) error {
	f.log(fmt.Sprintf("AddWorktree %s %s %v %s", path, branch, newBranch, base))
	return nil
}

func (f *fake) OpenWindow(path string) error { f.log("OpenWindow " + path); return nil }

func (f *fake) Blame(path, contents string) (igit.Blame, error) {
	f.log("Blame " + path)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.blame, nil
}

func (f *fake) FileHistory(path string, limit int) (string, []igit.FileCommit, error) {
	f.log("FileHistory " + path)
	return "/r", nil, nil
}

func (f *fake) Stashes(string) ([]igit.Stash, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.stashes), nil
}

func (f *fake) StashPush(dir, message string, untracked bool) error {
	f.log(fmt.Sprintf("StashPush %q %v", message, untracked))
	return nil
}
func (f *fake) StashApply(dir, hash string) error { f.log("StashApply " + hash); return nil }
func (f *fake) StashPop(dir, hash string) error   { f.log("StashPop " + hash); return nil }
func (f *fake) StashDrop(dir, hash string) error  { f.log("StashDrop " + hash); return nil }
func (f *fake) StashFiles(dir, hash string) ([]igit.FileChange, error) {
	return []igit.FileChange{{Path: "s.go", Kind: igit.Modified}, {Path: "u.go", Kind: igit.Untracked}}, nil
}

func (f *fake) Conflict(path string) (igit.ConflictFile, error) {
	return igit.ConflictFile{Working: igit.Revision{Exists: true, Content: "<<<<<<< ours\na\n=======\nb\n>>>>>>> theirs\n"}}, nil
}
func (f *fake) SaveMergeResult(path, content, expected string, overwrite bool) error {
	f.log("SaveMergeResult " + path)
	return nil
}
func (f *fake) MarkResolved(path, content, expected string, allowMarkers, overwrite bool) error {
	f.log("MarkResolved " + path)
	return nil
}

func (f *fake) ReadFile(path string) (workspace.FileContent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.files[path]
	if !ok {
		return workspace.FileContent{}, errors.New("no such file")
	}
	return workspace.FileContent{Content: c}, nil
}

func (f *fake) Marks(base, current string) []textdiff.LineMark {
	f.log("Marks")
	return textdiff.Marks(base, current)
}

// start installs the area on a shell with the workspace /r.
func start(t *testing.T, f *fake) (*Area, *shell.Shell, *shelltest.Host) {
	t.Helper()
	s, h := shelltest.New(t, false)
	var a *Area
	h.Do(func() {
		a = Install(s, f)
		s.SetWorkspace(shell.Workspace{Roots: []string{"/r"}})
	})
	h.Eventually(t, func() bool { return a.status != nil })
	return a, s, h
}

// answer answers the dialog shown (0: confirm).
func answer(t *testing.T, s *shell.Shell, want string, i int) {
	t.Helper()
	for range 1000 {
		if d := s.Dialogs.Current(); d != nil {
			if !strings.Contains(d.Title+" "+d.Message, want) {
				t.Fatalf("dialog %q %q, want %q", d.Title, d.Message, want)
			}
			s.Dialogs.Answer(d, i)
			return
		}
		shellSleep()
	}
	t.Fatal("no dialog")
}

func toasted(s *shell.Shell, text string) func() bool {
	return func() bool {
		return slices.ContainsFunc(s.Toasts(), func(m string) bool { return strings.Contains(m, text) })
	}
}

func TestInstallLoadsTheRepositoryOfTheWorkspace(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	h.Do(func() {
		if a.Root() != "/r" || !a.isRepo || a.Status().Branch != "main" {
			t.Errorf("root %q %v %+v", a.root, a.isRepo, a.status)
		}
		if _, ok := s.Commands.Get("git.commit"); !ok {
			t.Error("no git.commit")
		}
		if !slices.Contains(s.Panels(), PanelID) {
			t.Error("no Commit panel")
		}
	})
	for _, id := range []string{"git.commit", "git.push", "git.pull", "git.fetch", "git.refresh", "git.branches", "git.newBranch",
		"git.newWorktree", "git.blame", "git.closeBlame", "git.fileHistory", "git.stash", "git.resolveConflicts",
		"merge.nextConflict", "merge.previousConflict", "merge.acceptCurrent", "merge.acceptIncoming", "merge.acceptBoth",
		"merge.acceptBothIncomingFirst", "merge.save", "merge.markResolved"} {
		if _, ok := s.Commands.Get(id); !ok {
			t.Errorf("no command %s", id)
		}
	}
	if cmd, _ := s.Commands.Get("git.commit"); s.Commands.EffectiveKeys(cmd) != "Mod+K" {
		t.Errorf("git.commit keys %q", s.Commands.EffectiveKeys(cmd))
	}
}

func TestNotARepository(t *testing.T) {
	f := newFake()
	s, h := shelltest.New(t, false)
	var a *Area
	h.Do(func() {
		a = Install(s, f)
		s.SetWorkspace(shell.Workspace{Roots: []string{"/plain"}})
	})
	h.Eventually(t, func() bool { return a.folder == "/plain" && !a.isRepo })
	h.Do(func() {
		cmd, _ := s.Commands.Get("git.fetch")
		if cmd.When() {
			t.Error("git.fetch available outside a repository")
		}
	})
}

func TestCommitTheTickedFiles(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	h.Do(func() {
		if a.canCommit() {
			t.Error("can commit without a message")
		}
		a.SetMessage("Fix it")
		if !a.canCommit() || len(a.selected()) != 2 {
			t.Errorf("selected %+v", a.selected())
		}
		a.Commit(false)
		if a.busy != "commit" {
			t.Errorf("busy %q", a.busy)
		}
	})
	h.Eventually(t, toasted(s, "Committed abc1234 (2 files)"))
	if !slices.Contains(f.Calls(), `Commit /r "Fix it" [a.go b.go old.go] false`) {
		t.Fatalf("calls %q", f.Calls())
	}
	h.Eventually(t, func() bool { return a.busy == "" })
	h.Do(func() {
		if a.message != "" || !a.messageSet {
			t.Errorf("message %q not cleared", a.message)
		}
	})
	if f.called("Push") {
		t.Fatal("pushed without asking")
	}
}

func TestCommitAndPushAndItsFailure(t *testing.T) {
	f := newFake()
	f.failPush = errors.New("rejected")
	a, s, h := start(t, f)
	h.Do(func() {
		a.SetMessage("m")
		a.Commit(true)
	})
	h.Eventually(t, toasted(s, "Push failed — rejected"))
	h.Eventually(t, func() bool { return a.busy == "" })
	if !f.called("Push /r") {
		t.Fatal("no push")
	}
}

func TestAmendLoadsTheLastMessage(t *testing.T) {
	f := newFake()
	a, _, h := start(t, f)
	h.Do(func() { a.SetAmend(true) })
	h.Eventually(t, func() bool { return a.message == "previous message" })
	h.Do(func() {
		a.sel.setGroup("/r", a.status.Files, false)
		if !a.canCommit() {
			t.Error("amend commits with nothing ticked")
		}
	})
}

func TestRollbackAsksFirst(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	h.Do(func() { a.ConfirmRollback("/r", []igit.FileChange{{Path: "a.go", Kind: igit.Modified}}) })
	answer(t, s, "Rollback changes in a.go?", shell.DialogCancel)
	h.Do(func() {})
	if f.called("Rollback") {
		t.Fatal("rolled back after Cancel")
	}
	h.Do(func() {
		a.ConfirmRollback("/r", []igit.FileChange{{Path: "b.go", OrigPath: "old.go", Kind: igit.Renamed}})
	})
	answer(t, s, "Rollback", 0)
	h.Eventually(t, func() bool { return f.called("Rollback /r [b.go old.go]") })
}

func TestRemoteCommands(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	h.Do(func() { s.Commands.Run("git.fetch") })
	h.Eventually(t, toasted(s, "Fetched"))
	h.Eventually(t, func() bool { return a.busy == "" })
	h.Do(func() { s.Commands.Run("git.push") })
	h.Eventually(t, toasted(s, "Pushed"))
	h.Eventually(t, func() bool { return a.busy == "" })
	h.Do(func() { s.Commands.Run("git.pull") }) // one repository: pulls at once
	h.Eventually(t, toasted(s, "Updated"))
	for _, c := range []string{"Fetch /r", "Push /r", "Pull /r"} {
		if !f.called(c) {
			t.Errorf("no %s in %q", c, f.Calls())
		}
	}
}

func TestSeveralRepositoriesAndThePullPicker(t *testing.T) {
	f := newFake()
	f.setStatus("/w2", igit.Status{Branch: "dev", Head: "h2", Files: []igit.FileChange{{Path: "x", Kind: igit.Modified}}})
	f.failPull["/w2"] = errors.New("fatal: no upstream\nmore")
	a, s, h := start(t, f)
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/r", "/w2"}}) })
	h.Eventually(t, func() bool { return len(a.repos) == 2 && a.counts["/w2"] == 1 })
	h.Do(func() {
		if got := len(a.panel.sections()); got != 2 {
			t.Errorf("sections %d", got)
		}
		a.SetMessage("both")
		if n := a.panel.reposTicked(); n != 2 {
			t.Errorf("repos ticked %d", n)
		}
		s.Commands.Run("git.pull")
		if !s.PickerOpen() {
			t.Fatal("no picker for several repositories")
		}
		s.ClosePicker()
		a.Pull([]string{"/r", "/w2"})
	})
	h.Eventually(t, toasted(s, "Updated r. Failed:\nw2: fatal: no upstream"))
	h.Eventually(t, func() bool { return a.busy == "" })
	h.Do(func() { a.Commit(false) })
	h.Eventually(t, toasted(s, "Committed abc1234 in r (2 files), abc1234 in w2 (1 files)"))
}

func TestGitChangedRefreshesAndHeadMovesReloadEditors(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	ed := openEditor(t, a, s, h, "/r/a.go", "one\nTWO\n")
	h.Eventually(t, func() bool { fe := a.editors["/r/a.go"]; return fe != nil && len(fe.marks) == 1 })
	h.Do(func() {
		if fe := a.editors["/r/a.go"]; fe.marks[0] != (editor.GitMark{Line: 1, Kind: editor.LineModified}) {
			t.Errorf("marks %+v", fe.marks)
		}
	})
	// A commit elsewhere: HEAD moves and the baseline is read again.
	f.mu.Lock()
	f.head["/r/a.go"] = "one\nTWO\n"
	f.stashes = []igit.Stash{{Hash: "s1", Message: "On main: wip"}}
	f.mu.Unlock()
	st := f.status["/r"]
	st.Head = "h2"
	f.setStatus("/r", st)
	s.Bus.Publish(Changed{Root: "/r"})
	h.Eventually(t, func() bool { return a.status.Head == "h2" && len(a.stashes) == 1 })
	h.Eventually(t, func() bool { fe := a.editors["/r/a.go"]; return fe != nil && fe.marks != nil && len(fe.marks) == 0 })
	_ = ed
}

func shellSleep() { <-afterMs(2) }

func TestWindowFocusRefreshesTheStatus(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	f.mu.Lock()
	n := f.statusN
	f.mu.Unlock()
	st := f.status["/r"]
	st.Head = "h9"
	f.setStatus("/r", st)
	h.Do(func() { s.Bus.Publish(shell.WindowFocus{Focused: false}) })
	shellSleep()
	f.mu.Lock()
	same := f.statusN == n
	f.mu.Unlock()
	if !same {
		t.Fatal("losing the focus read the status")
	}
	h.Do(func() { s.Bus.Publish(shell.WindowFocus{Focused: true}) })
	h.Eventually(t, func() bool { return a.status.Head == "h9" })
}
