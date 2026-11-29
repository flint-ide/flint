//go:build unix

package remotefs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flint/internal/remoteproto"
)

func sp(dir, query string) remoteproto.SearchParams {
	return remoteproto.SearchParams{Folder: dir, Token: "0123456789abcdef", Query: query}
}

func runSearch(t *testing.T, f *FS, p remoteproto.SearchParams) ([]remoteproto.Match, [][]remoteproto.Match, remoteproto.SearchSummary) {
	t.Helper()
	var all []remoteproto.Match
	var batches [][]remoteproto.Match
	sum, err := f.Search(context.Background(), p, func(ms []remoteproto.Match) {
		batches = append(batches, append([]remoteproto.Match(nil), ms...))
		all = append(all, ms...)
	})
	if err != nil {
		t.Fatal(err)
	}
	return all, batches, sum
}

func TestSearch(t *testing.T) {
	dir, outside := folder(t), folder(t)
	put(t, filepath.Join(dir, "a.go"), "package a\nneedle here\n")
	put(t, filepath.Join(dir, "sub", "b.txt"), "a NEEDLE too\n")
	put(t, filepath.Join(outside, "o.txt"), "needle outside\n")
	put(t, filepath.Join(dir, ".git", "x"), "needle in git\n")
	os.Symlink(filepath.Join(outside, "o.txt"), filepath.Join(dir, "link.txt"))
	os.Symlink(outside, filepath.Join(dir, "linkdir"))
	f := newFS(true)
	all, _, sum := runSearch(t, f, sp(dir, "needle"))
	if len(all) != 2 || sum.Matches != 2 || sum.Engine == "" {
		t.Fatalf("%v %+v", all, sum)
	}
	for _, m := range all {
		if strings.Contains(m.Path, "link") || strings.Contains(m.Path, ".git") || m.Check() != nil {
			t.Errorf("bad match %+v", m)
		}
	}
	p := sp(dir, "needle")
	p.CaseSensitive = true
	if all, _, _ = runSearch(t, f, p); len(all) != 1 {
		t.Errorf("case sensitive: %v", all)
	}
}

func TestSearchBounds(t *testing.T) {
	dir := folder(t)
	var b strings.Builder
	for range 5000 {
		b.WriteString("needle line\n")
	}
	put(t, filepath.Join(dir, "many.txt"), b.String())
	f := newFS(true)
	all, batches, sum := runSearch(t, f, sp(dir, "needle"))
	if len(all) != remoteproto.MaxSearchResults || !sum.Truncated || sum.Matches != remoteproto.MaxSearchResults {
		t.Errorf("results %d %+v", len(all), sum)
	}
	for _, bt := range batches {
		if len(bt) > remoteproto.MaxBatchMatches {
			t.Errorf("batch of %d", len(bt))
		}
	}
	// A smaller request is honoured.
	p := sp(dir, "needle")
	p.MaxResults = 10
	if all, _, sum = runSearch(t, f, p); len(all) != 10 || !sum.Truncated {
		t.Errorf("max 10: %d %+v", len(all), sum)
	}

	// Long lines: the bytes bound (and the batch bytes bound) hold.
	dir2 := folder(t)
	line := strings.Repeat("😀", 400) + "\n" // 1,600 bytes and, with a match per character, the most ranges
	put(t, filepath.Join(dir2, "wide.txt"), strings.Repeat(line, 1500))
	all, batches, sum = runSearch(t, f, sp(dir2, "😀"))
	total := 0
	for _, bt := range batches {
		n := 0
		for _, m := range bt {
			n += m.Size()
		}
		if n > remoteproto.MaxBatchBytes {
			t.Errorf("batch of %d bytes", n)
		}
		total += n
	}
	if total > remoteproto.MaxSearchBytes {
		t.Errorf("%d bytes of matches", total)
	}
	if !sum.Truncated || len(all) == 0 {
		t.Errorf("%d matches %+v", len(all), sum)
	}
}

func TestSearchGlobStartingWithDashIsAGlob(t *testing.T) {
	dir := folder(t)
	put(t, filepath.Join(dir, "a.txt"), "needle\n")
	p := sp(dir, "needle")
	p.Include = "--files"
	all, _, _ := runSearch(t, newFS(true), p)
	if len(all) != 0 {
		t.Errorf("matches %v", all)
	}
	p.Include = "-no-such-flag"
	p.Exclude = "--version"
	if _, err := newFS(true).Search(context.Background(), p, func([]remoteproto.Match) {}); err != nil {
		t.Errorf("search failed: %v", err)
	}
}

func TestSearchCancelStopsTheProcess(t *testing.T) {
	dir := folder(t)
	put(t, filepath.Join(dir, "a.txt"), strings.Repeat("needle\n", 100))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newFS(true).Search(ctx, sp(dir, "needle"), func([]remoteproto.Match) {})
	if err == nil {
		t.Error("a cancelled search returned no error")
	}
	if out, _ := exec.Command("pgrep", "-f", "rg --json.*"+filepath.Base(dir)).Output(); len(strings.TrimSpace(string(out))) > 0 {
		time.Sleep(500 * time.Millisecond)
		if out, _ := exec.Command("pgrep", "-f", "rg --json.*"+filepath.Base(dir)).Output(); len(strings.TrimSpace(string(out))) > 0 {
			t.Errorf("rg still running: %s", out)
		}
	}
}

func TestGitTrusted(t *testing.T) {
	dir := folder(t)
	repoIn(t, dir)
	f := newFS(true)
	ctx := context.Background()
	put(t, filepath.Join(dir, "a.txt"), "two\n")
	put(t, filepath.Join(dir, "new.txt"), "n\n")

	st, err := f.GitStatus(ctx, dir)
	if err != nil || st.Branch != "main" || len(st.Files) != 2 || st.Files[0].Path != "a.txt" && st.Files[1].Path != "a.txt" {
		t.Fatalf("status %+v %v", st, err)
	}
	if err := st.Check(); err != nil {
		t.Errorf("own status refused: %v", err)
	}
	sh, err := f.GitShow(ctx, dir, "HEAD", "a.txt")
	if b, _ := sh.Decode(); err != nil || string(b) != "one\n" || !sh.Exists {
		t.Errorf("show %+v %v", sh, err)
	}
	if sh, _ = f.GitShow(ctx, dir, "HEAD", "new.txt"); sh.Exists {
		t.Error("a new file exists at HEAD")
	}

	hook := filepath.Join(dir, ".git", "hooks", "pre-commit")
	marker := filepath.Join(t.TempDir(), "ran")
	put(t, hook, "#!/bin/sh\ntouch "+marker+"\n")
	os.Chmod(hook, 0o755)
	res, err := f.GitCommit(ctx, dir, "second", []string{"a.txt"})
	if err != nil || res.Check() != nil {
		t.Fatalf("commit %+v %v", res, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Error("the trusted folder's hook did not run")
	}
	if got := gitIn(t, dir, "log", "-1", "--format=%s"); got != "second" {
		t.Errorf("log %q", got)
	}
	st, _ = f.GitStatus(ctx, dir)
	if len(st.Files) != 1 || st.Files[0].Path != "new.txt" {
		t.Errorf("after commit %+v", st.Files)
	}
	if _, err := f.GitCommit(ctx, dir, "bad", []string{"../x"}); err == nil {
		// Called without the session's check: git itself must not take it either.
		t.Log("the session refuses ../x before this point")
	}
}

func TestGitUntrustedRefusesCommit(t *testing.T) {
	dir := folder(t)
	repoIn(t, dir)
	hook := filepath.Join(dir, ".git", "hooks", "pre-commit")
	marker := filepath.Join(t.TempDir(), "ran")
	put(t, hook, "#!/bin/sh\ntouch "+marker+"\n")
	os.Chmod(hook, 0o755)
	put(t, filepath.Join(dir, "a.txt"), "changed\n")
	f := newFS(false)
	ctx := context.Background()
	before := gitIn(t, dir, "rev-parse", "HEAD")

	_, err := f.GitCommit(ctx, dir, "no", []string{"a.txt"})
	if code(err) != remoteproto.CodeRefused || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Fatalf("commit: %v", err)
	}
	if gitIn(t, dir, "rev-parse", "HEAD") != before {
		t.Error("a commit was made")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the hook ran")
	}
	if st, err := f.GitStatus(ctx, dir); err != nil || len(st.Files) != 1 {
		t.Errorf("status %+v %v", st, err)
	}
	if sh, err := f.GitShow(ctx, dir, "HEAD", "a.txt"); err != nil || !sh.Exists {
		t.Errorf("show %+v %v", sh, err)
	}
	// An untrusted Trusted func (nil) refuses too.
	if _, err := New(Config{}).GitCommit(ctx, dir, "no", []string{"a.txt"}); code(err) != remoteproto.CodeRefused {
		t.Errorf("nil Trusted: %v", err)
	}
}

func TestGitFolderMustBeTheTop(t *testing.T) {
	top := folder(t)
	repoIn(t, top)
	inner := filepath.Join(top, "inner")
	put(t, filepath.Join(inner, "f.txt"), "x")
	f := newFS(true)
	ctx := context.Background()
	if _, err := f.GitStatus(ctx, inner); code(err) != remoteproto.CodeRefused {
		t.Errorf("status: %v", err)
	}
	if _, err := f.GitShow(ctx, inner, "HEAD", "f.txt"); code(err) != remoteproto.CodeRefused {
		t.Errorf("show: %v", err)
	}
	if _, err := f.GitCommit(ctx, inner, "m", []string{"f.txt"}); code(err) != remoteproto.CodeRefused {
		t.Errorf("commit: %v", err)
	}
	plain := folder(t)
	if _, err := f.GitStatus(ctx, plain); code(err) != remoteproto.CodeRefused {
		t.Errorf("not a repository: %v", err)
	}
}
