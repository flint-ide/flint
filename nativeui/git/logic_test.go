package git

import (
	"reflect"
	"strings"
	"testing"
	"time"

	igit "flint/internal/git"
	"flint/internal/textdiff"
	"flint/nativeui/editor"
	"flint/nativeui/shell"
)

func fc(path, kind string) igit.FileChange { return igit.FileChange{Path: path, Kind: kind} }

func TestGroupsOf(t *testing.T) {
	st := &igit.Status{Files: []igit.FileChange{fc("a", igit.Modified), fc("b", igit.Untracked), fc("c", igit.Conflicted), fc("d", igit.Added)}}
	gs := groupsOf(st)
	var got []string
	for _, g := range gs {
		got = append(got, g.title+":"+itoa(len(g.files)))
	}
	if want := []string{"Merge Conflicts:1", "Changes:2", "Unversioned Files:1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("groups %q, want %q", got, want)
	}
	if gs := groupsOf(&igit.Status{Files: []igit.FileChange{fc("a", igit.Modified)}}); len(gs) != 1 || gs[0].key != "changes" {
		t.Fatalf("empty groups kept: %+v", gs)
	}
	if groupsOf(nil) != nil {
		t.Fatal("nil status has groups")
	}
}

func TestSelectionDefaultsAndTargets(t *testing.T) {
	sel := newSelection()
	mod, unt, conf := fc("a.go", igit.Modified), fc("new.go", igit.Untracked), fc("c.go", igit.Conflicted)
	if !sel.included("/r", mod) || sel.included("/r", unt) {
		t.Fatal("changes are included and untracked files excluded by default")
	}
	repos := []repoStatus{
		{"/r", igit.Status{Files: []igit.FileChange{mod, unt, conf}}},
		{"/s", igit.Status{Files: []igit.FileChange{fc("x", igit.Deleted)}}},
	}
	got := commitTargets(repos, "/r", sel, false)
	if len(got) != 2 || len(got[0].files) != 1 || got[0].files[0] != mod || got[1].root != "/s" {
		t.Fatalf("targets %+v", got)
	}
	sel.toggle("/r", unt)
	sel.toggle("/r", mod)
	got = commitTargets(repos, "/r", sel, false)
	if len(got[0].files) != 1 || got[0].files[0] != unt {
		t.Fatalf("after toggling: %+v", got)
	}
	// Amend: the shown repository only, even with nothing ticked.
	sel.setGroup("/r", []igit.FileChange{mod, unt}, false)
	got = commitTargets(repos, "/r", sel, true)
	if len(got) != 1 || got[0].root != "/r" || len(got[0].files) != 0 {
		t.Fatalf("amend targets %+v", got)
	}
	if commitTargets(repos, "", sel, true) != nil {
		t.Fatal("amend without a shown repository")
	}
	sel.forget([]string{"/r"})
	if !sel.included("/r", mod) || sel.included("/r", unt) {
		t.Fatal("forget kept the ticks")
	}
}

func TestCommitPathsAddRenameSources(t *testing.T) {
	files := []igit.FileChange{{Path: "b", OrigPath: "a", Kind: igit.Renamed}, fc("c", igit.Modified), fc("b", igit.Modified)}
	if got := commitPaths(files); !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Fatalf("paths %q", got)
	}
}

func TestRollbackPrompt(t *testing.T) {
	for _, tt := range []struct {
		files      []igit.FileChange
		msg, label string
	}{
		{[]igit.FileChange{fc("n.go", igit.Untracked)}, "Delete n.go? It is removed from disk and cannot be restored.", "Delete"},
		{[]igit.FileChange{fc("n", igit.Untracked), fc("m", igit.Untracked)}, "Delete 2 unversioned files? They are removed from disk and cannot be restored.", "Delete"},
		{[]igit.FileChange{fc("a.go", igit.Modified)}, "Rollback changes in a.go?", "Rollback"},
		{[]igit.FileChange{fc("a", igit.Modified), fc("b", igit.Added), fc("c", igit.Untracked)}, "Rollback changes in 3 files? 2 new file(s) will be deleted.", "Rollback"},
	} {
		msg, label := rollbackPrompt(tt.files)
		if msg != tt.msg || label != tt.label {
			t.Errorf("rollbackPrompt = %q %q, want %q %q", msg, label, tt.msg, tt.label)
		}
	}
}

func TestSameStatus(t *testing.T) {
	a := igit.Status{Branch: "main", Head: "h", Files: []igit.FileChange{fc("a", igit.Modified)}}
	b := a
	b.Files = []igit.FileChange{fc("a", igit.Modified)}
	if !sameStatus(&a, b) || sameStatus(nil, b) {
		t.Fatal("same")
	}
	b.Files[0].Worktree = "M"
	if sameStatus(&a, b) {
		t.Fatal("a file's column changed")
	}
	c := a
	c.Ahead = 1
	if sameStatus(&a, c) {
		t.Fatal("ahead changed")
	}
}

func TestBranchTexts(t *testing.T) {
	st := igit.Status{Branch: "main", Head: "0123456789", Upstream: "origin/main", Ahead: 1, Behind: 2}
	if got := branchLine(st); got != "main → origin/main ↑1 ↓2" {
		t.Errorf("branchLine %q", got)
	}
	st.Branch, st.Operation = "", "rebase"
	if got := branchWidget(st, "push"); got != "detached 0123456 ↑1 ↓2 rebase push…" {
		t.Errorf("branchWidget %q", got)
	}
}

func TestStashLabel(t *testing.T) {
	if got := stashLabel("On main: wip"); got != "wip (main)" {
		t.Errorf("%q", got)
	}
	if got := stashLabel("WIP on main: abc subject"); got != "WIP on main: abc subject" {
		t.Errorf("%q", got)
	}
	if got := stashTip(igit.Stash{Hash: "abcdef0123", Index: 2, Untracked: true}); got != "stash@{2} · abcdef0 · \nincludes untracked files" {
		t.Errorf("tip %q", got)
	}
}

func TestPullTargetsHintsAndSummary(t *testing.T) {
	repos := []repoView{
		{"/w/api", "/w/api", igit.Status{Branch: "main", Upstream: "origin/main", Behind: 3}},
		{"/w/web", "/w/web", igit.Status{Head: "abcdef123"}},
	}
	ts := pullTargets(repos, []string{"/w/api", "/w/web"}, "/w/web")
	if len(ts) != 2 || ts[0].label != "api" || !ts[1].current || ts[0].current {
		t.Fatalf("targets %+v", ts)
	}
	if h := pullHint(ts[0]); h != "main · ↓3" {
		t.Errorf("hint %q", h)
	}
	if h := pullHint(ts[1]); h != "detached abcdef1 · no upstream" {
		t.Errorf("hint %q", h)
	}
	if pullTargets(repos[:1], nil, "") != nil {
		t.Error("one repository: nothing to pick")
	}
	for _, tt := range []struct {
		up   []string
		fail []pullFailure
		msg  string
		kind shell.ToastKind
	}{
		{nil, nil, "Nothing to update", shell.ToastInfo},
		{[]string{"api"}, nil, "Updated api", shell.ToastInfo},
		{[]string{"api", "web"}, nil, "Updated 2 repositories", shell.ToastInfo},
		{[]string{"api"}, []pullFailure{{"web", "\n  fatal: no upstream\nhint: x"}}, "Updated api. Failed:\nweb: fatal: no upstream", shell.ToastError},
		{nil, []pullFailure{{"web", "boom"}}, "Update failed.\nweb: boom", shell.ToastError},
	} {
		msg, kind := pullSummary(tt.up, tt.fail)
		if msg != tt.msg || kind != tt.kind {
			t.Errorf("pullSummary = %q %v, want %q", msg, kind, tt.msg)
		}
	}
	if got := firstLine(strings.Repeat("x", 300)); len([]rune(got)) != 200 || !strings.HasSuffix(got, "…") {
		t.Errorf("firstLine cut %d", len([]rune(got)))
	}
}

func TestBlameHelpers(t *testing.T) {
	c := igit.BlameCommit{Hash: "abc1234567", Author: "Ann Example", Email: "ann@x", Time: time.Date(2024, 5, 1, 12, 0, 0, 0, time.Local).Unix(), Summary: "Fix it"}
	if got := blameLabel(c); got != "2024-05-01 Ann" {
		t.Errorf("label %q", got)
	}
	if got := blameTooltip(c); got != "abc1234567\nAnn Example <ann@x>\n2024-05-01 12:00\n\nFix it" {
		t.Errorf("tooltip %q", got)
	}
	if got := shortAuthor("Bartholomew-Alexander X", 12); got != "Bartholomew…" {
		t.Errorf("shortAuthor %q", got)
	}
	if blameLabel(notCommitted) != "Not committed" || blameTooltip(notCommitted) != "Not committed yet" {
		t.Error("uncommitted texts")
	}
	b := igit.Blame{Commits: []igit.BlameCommit{c}, Ranges: []igit.BlameRange{{Line: 2, Count: 2, Commit: 0}, {Line: 9, Count: 1, Commit: 5}}}
	per := lineCommits(b.Commits, b.Ranges, 4, false)
	if per[1] != notCommitted || per[2] != c || per[3] != c || per[4] != notCommitted {
		t.Fatalf("lineCommits %+v", per)
	}
	if all := lineCommits(b.Commits, b.Ranges, 2, true); all[1] != notCommitted || all[2] != notCommitted {
		t.Fatal("untracked file: every line uncommitted")
	}
	es := blameEntries(b, 3)
	if len(es) != 3 || !es[0].Uncommitted || es[1].Label != "2024-05-01 Ann" || es[2].Uncommitted {
		t.Fatalf("entries %+v", es)
	}
}

func TestGitMarksAreZeroBasedAndInRange(t *testing.T) {
	got := gitMarks([]textdiff.LineMark{{Line: 1, Kind: textdiff.Added}, {Line: 3, Kind: textdiff.Modified}, {Line: 4, Kind: textdiff.Deleted}, {Line: 0, Kind: textdiff.Added}, {Line: 2, Kind: "other"}}, 3)
	want := []editor.GitMark{{Line: 0, Kind: editor.LineAdded}, {Line: 2, Kind: editor.LineModified}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("marks %+v", got)
	}
}

func TestTabIDsAndPaths(t *testing.T) {
	if diffTabID("/r/a") != "diff:/r/a" || mergeTabID("/r/a") != "merge:/r/a" || historyTabID("/r/a") != "history:/r/a" {
		t.Fatal("ids")
	}
	if got := revisionDiffTabID("", "abc", "/r/a"); got != "diff:HEAD..abc:/r/a" {
		t.Fatalf("revision id %q", got)
	}
	if dirOf("a/b/c.go") != "a/b" || dirOf("c.go") != "" || baseName("/r/a.go") != "a.go" || dirname("/a") != "/" || dirname("/r/a.go") != "/r" {
		t.Fatal("path helpers")
	}
	if joinRoot("/r/", "a") != "/r/a" || !within("/r/a", "/r") || within("/rr", "/r") {
		t.Fatal("joinRoot / within")
	}
}

func TestFollowedRoot(t *testing.T) {
	roots := []string{"/w/api", "/w/web"}
	for _, tt := range []struct{ context, current, want string }{
		{"/w/web/x.go", "/w/api", "/w/web"},
		{"", "/w/web", "/w/web"},
		{"", "/gone", "/w/api"},
		{"/elsewhere/x", "/w/web", "/w/api"},
	} {
		if got := followedRoot(roots, tt.context, tt.current); got != tt.want {
			t.Errorf("followedRoot(%q, %q) = %q, want %q", tt.context, tt.current, got, tt.want)
		}
	}
	if followedRoot(nil, "", "") != "" {
		t.Error("no folders")
	}
}

func TestKindLettersAndColors(t *testing.T) {
	if kindLetter(igit.Untracked) != "?" || stashKindLetter(igit.Untracked) != "U" || kindLetter(igit.Conflicted) != "!" {
		t.Fatal("letters")
	}
	if kindColor(igit.Added) != "--ok" || kindColor(igit.Renamed) != "--info" || kindColor(igit.Copied) != "--fg" || kindColor(igit.Untracked) != "--untracked" {
		t.Fatal("colors")
	}
}
