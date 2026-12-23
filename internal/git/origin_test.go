package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func logSize(t *testing.T, log string) int64 {
	t.Helper()
	info, err := os.Stat(log)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func TestHeadCommits(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	mustGit(t, r.Root, "checkout", "-q", "-b", "person")
	person := commitFile(t, r.Root, "p.txt", "p\n", "commit: by a person")
	mustGit(t, r.Root, "checkout", "-q", "-")
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, r.Root, "worktree", "add", "-q", "-b", "task", wt)
	if err := os.Mkdir(filepath.Join(wt, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	log := HeadLog(filepath.Join(wt, "sub"))
	if !strings.HasSuffix(filepath.ToSlash(log), "/.git/worktrees/wt/logs/HEAD") {
		t.Fatalf("HeadLog in a worktree = %q", log)
	}
	from := logSize(t, log)
	base := mustGit(t, wt, "rev-parse", "HEAD")
	one := commitFile(t, wt, "a.txt", "a\n", "one")
	writeFile(t, wt, "a.txt", "a\nb\n")
	mustGit(t, wt, "commit", "-q", "-a", "--amend", "-m", "one, amended")
	amended := mustGit(t, wt, "rev-parse", "HEAD")
	// None of these is a commit the work tree's user made.
	mustGit(t, wt, "cherry-pick", person)
	mustGit(t, wt, "reset", "-q", "--hard", "HEAD^")
	mustGit(t, wt, "merge", "-q", "--no-ff", "-m", "m", "person")
	to := logSize(t, log)
	commitFile(t, wt, "later.txt", "l\n", "after the window")

	got, err := HeadCommits(log, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Hash != one || got[0].Before != base || got[0].Amend || got[0].At != from ||
		got[1].Hash != amended || got[1].Before != one || !got[1].Amend || got[1].At <= from || got[1].At >= to {
		t.Fatalf("HeadCommits = %+v", got)
	}
	if _, err := HeadCommits(log, 0, maxHeadLog+1); err == nil {
		t.Error("a log of any size was read")
	}
	if got, err := HeadCommits(log, to, to); err != nil || len(got) != 0 {
		t.Errorf("nothing since: %v, %v", got, err)
	}

	missing := strings.Repeat("1", len(one))
	infos, err := r.CommitInfos(ctx, []string{one, missing, base})
	if err != nil || len(infos) != 2 || infos[one].Time == 0 || len(infos[one].Parents) != 1 || infos[one].Parents[0] != base || len(infos[base].Parents) != 0 {
		t.Errorf("CommitInfos = %+v, %v", infos, err)
	}
	if _, err := r.CommitInfos(ctx, []string{"--all"}); err == nil {
		t.Error("an option was taken for a commit")
	}
}

func TestHeadLogOfAnotherWorktree(t *testing.T) {
	r := newRepo(t)
	if got := HeadLog(r.Root); got != filepath.Join(r.Root, ".git", "logs", "HEAD") {
		t.Errorf("HeadLog = %q", got)
	}
	if got := HeadLog(t.TempDir()); got != "" {
		t.Errorf("outside a repository: %q", got)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, r.Root, "worktree", "add", "-q", wt)
	// A folder whose .git names the main checkout, or another worktree.
	for _, target := range []string{filepath.Join(r.Root, ".git"), filepath.Join(r.Root, ".git", "worktrees", "wt")} {
		dir := t.TempDir()
		writeFile(t, dir, ".git", "gitdir: "+target+"\n")
		if got := HeadLog(dir); got != "" {
			t.Errorf(".git naming %s: %q", target, got)
		}
	}
}

func TestChangeIDs(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	base := mustGit(t, r.Root, "rev-parse", "HEAD")
	ten := "1\n2\n3\n4\n5\n6\n7\n8\n9\n"
	first := commitFile(t, r.Root, "a.go", ten, "a file")
	change := commitFile(t, r.Root, "a.go", strings.Replace(ten, "8\n", "eight\n", 1), "a change")
	spaces := commitFile(t, r.Root, "a.go", strings.Replace(ten, "8\n", "eight \n", 1), "whitespace")
	binary := commitFile(t, r.Root, "b.bin", "\x00\x01", "binary")
	empty := commitAll(t, r.Root, "empty")
	// The same change, five lines further down and under another message.
	mustGit(t, r.Root, "checkout", "-q", "-b", "other", first)
	commitFile(t, r.Root, "a.go", "x\nx\nx\nx\nx\n"+ten, "more above")
	mustGit(t, r.Root, "cherry-pick", change)
	mustGit(t, r.Root, "commit", "-q", "--amend", "-m", "other words")
	picked := mustGit(t, r.Root, "rev-parse", "HEAD")
	// A squash of two commits is neither of them.
	mustGit(t, r.Root, "checkout", "-q", "-b", "squash", base)
	mustGit(t, r.Root, "merge", "-q", "--squash", change)
	squash := commitAll(t, r.Root, "squashed")
	// The user's own settings for diffs change nothing.
	mustGit(t, r.Root, "config", "diff.noprefix", "true")
	mustGit(t, r.Root, "config", "diff.context", "9")

	all := []string{base, first, change, spaces, binary, empty, picked, squash}
	ids, err := r.ChangeIDs(ctx, all, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if ids[change] == "" || ids[change] != ids[picked] {
		t.Errorf("a cherry-pick: %q and %q", ids[change], ids[picked])
	}
	if ids[binary] != "" || ids[empty] != "" {
		t.Errorf("binary %q, empty %q", ids[binary], ids[empty])
	}
	seen := map[string]bool{}
	for _, h := range []string{base, first, change, spaces, squash} {
		if ids[h] == "" || seen[ids[h]] {
			t.Errorf("%s has the id %q", h, ids[h])
		}
		seen[ids[h]] = true
	}
	cut, err := r.ChangeIDs(ctx, all, 300)
	if err != nil || cut[base] != ids[base] || len(cut) >= len(ids) {
		t.Errorf("past the limit: %v, %v", cut, err)
	}
	if _, err := r.ChangeIDs(ctx, []string{"-p"}, 100); err == nil {
		t.Error("an option was taken for a commit")
	}
}
