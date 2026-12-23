package git

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func added(t *testing.T, r *Repo, max int, hashes ...string) ([]string, bool) {
	t.Helper()
	var got []string
	over, err := r.AddedLines(context.Background(), hashes, max, func(l AddedLine) {
		got = append(got, fmt.Sprintf("%s %s:%d %s|%s", l.Commit[:4], l.Path, l.Line, l.Text, l.Next))
	})
	if err != nil {
		t.Fatal(err)
	}
	return got, over
}

func TestOutgoing(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	main := currentBranch(t, r.Root)
	newBareRemote(t, r)
	first := mustGit(t, r.Root, "rev-parse", "HEAD")
	mustGit(t, r.Root, "checkout", "-q", "-b", "task")
	one := commitFile(t, r.Root, "a.txt", "a\n", "one")
	two := commitFile(t, r.Root, "b.txt", "b\n", "two")
	check := func(what string, limit int, more bool, want ...string) {
		t.Helper()
		got, m, err := r.Outgoing(ctx, "task", "origin", main, limit)
		if err != nil || m != more || !slices.Equal(got, want) {
			t.Errorf("%s: %v, more %v, %v; want %v", what, got, m, err, want)
		}
	}
	check("nothing known of the remote: beyond the base", 9, false, one, two)
	if got, _, err := r.Outgoing(ctx, "task", "origin", "", 9); err != nil || !slices.Contains(got, first) {
		t.Errorf("without a base: %v, %v", got, err)
	}
	check("the newest within the limit", 1, true, two)
	mustGit(t, r.Root, "push", "-q", "origin", main)
	check("the remote has the base", 9, false, one, two)
	mustGit(t, r.Root, "push", "-q", "-u", "origin", "task")
	check("pushed", 9, false)
	three := commitFile(t, r.Root, "c.txt", "c\n", "three")
	check("after a push", 9, false, three)

	for name, args := range map[string][2]string{"branch": {"nope", "origin"}, "option": {"--all", "origin"}, "remote": {"task", "nope"}, "remote option": {"task", "--all"}} {
		if _, _, err := r.Outgoing(ctx, args[0], args[1], "", 9); err == nil {
			t.Errorf("unknown %s accepted", name)
		}
	}
}

func TestAddedLines(t *testing.T) {
	r := newRepo(t)
	main := currentBranch(t, r.Root)
	one := commitFile(t, r.Root, "a.txt", "1\n2\n3\n4\n", "one")
	two := commitFile(t, r.Root, "a.txt", "1\n2b\n3\n4\n++ b/x\n@@ -1 +1 @@\nlast", "two") // lines like headers
	if got, over := added(t, r, 1<<20, one, two); over || !slices.Equal(got, []string{
		one[:4] + " a.txt:1 1|2", one[:4] + " a.txt:2 2|3", one[:4] + " a.txt:3 3|4", one[:4] + " a.txt:4 4|",
		two[:4] + " a.txt:2 2b|", two[:4] + " a.txt:5 ++ b/x|@@ -1 +1 @@", two[:4] + " a.txt:6 @@ -1 +1 @@|last", two[:4] + " a.txt:7 last|",
	}) {
		t.Errorf("two commits:\n%s", strings.Join(got, "\n"))
	}

	odd := commitFile(t, r.Root, "żółw \"x\".txt", "z\r\n", "odd name")
	if got, _ := added(t, r, 1<<20, odd); !slices.Equal(got, []string{odd[:4] + " żółw \"x\".txt:1 z|"}) {
		t.Errorf("odd name: %q", got)
	}
	binary := commitFile(t, r.Root, "b.bin", "a\x00b\n", "binary")
	gone := commitFile(t, r.Root, "a.txt", "1\n", "deleted lines")
	if got, _ := added(t, r, 1<<20, binary, gone); len(got) != 0 {
		t.Errorf("binary and deleted lines: %q", got)
	}

	// A merge adds what it holds beyond its parents: the resolution.
	mustGit(t, r.Root, "checkout", "-q", "-b", "side")
	commitFile(t, r.Root, "a.txt", "side\n", "side")
	mustGit(t, r.Root, "checkout", "-q", main)
	commitFile(t, r.Root, "a.txt", "main\n", "main")
	_, _ = tryGit(r.Root, "merge", "side")
	writeFile(t, r.Root, "a.txt", "main\nresolved\nside\n")
	merge := commitAll(t, r.Root, "merge")
	if got, _ := added(t, r, 1<<20, merge); !slices.Equal(got, []string{merge[:4] + " a.txt:2 resolved|"}) {
		t.Errorf("merge: %q", got)
	}

	big := commitFile(t, r.Root, "big.txt", strings.Repeat("0123456789\n", 1000), "big")
	if got, over := added(t, r, 4000, big); !over || len(got) == 0 || len(got) >= 1000 {
		t.Errorf("a bound: %d lines, over %v", len(got), over)
	}
	if _, err := r.AddedLines(context.Background(), []string{"--all"}, 10, nil); err == nil {
		t.Error("an option was taken for a commit")
	}
}
