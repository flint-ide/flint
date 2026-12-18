//go:build !server || headless

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"flint/internal/cli"
	"flint/internal/cli/clisock"
)

// cliSocket serves reg on a socket in a short temporary folder; flint runs a
// command line there from f.repo as the caller setCaller last set.
func cliSocket(t *testing.T, f *taskFixture, reg *cli.Registry, confirm func(cli.Question) bool) (flint func(args ...string) (string, string, int), setCaller func(cli.Caller)) {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "ftask")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	paths := clisock.PathsIn(filepath.Join(d, "run"))
	var mu sync.Mutex
	caller := cli.Caller{}
	opts := clisock.Options{Paths: paths, Registry: reg, Classify: func(int) cli.Caller {
		mu.Lock()
		defer mu.Unlock()
		return caller
	}}
	if confirm != nil {
		opts.Confirm = func(_ context.Context, q cli.Question) bool { return confirm(q) }
	}
	srv, err := clisock.Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	flint = func(args ...string) (string, string, int) {
		t.Helper()
		var out, errb bytes.Buffer
		code := clisock.RunIn(t.Context(), paths, args, f.repo, strings.NewReader(""), &out, &errb)
		return out.String(), errb.String(), code
	}
	setCaller = func(c cli.Caller) {
		mu.Lock()
		defer mu.Unlock()
		caller = c
	}
	return flint, setCaller
}

// task revert asks in Flint's own dialog, which no program answers, and
// reverts through RevertFile; an agent Flint started is refused.
func TestCLITaskRevert(t *testing.T) {
	f, reg := cliApp(t)
	flint, setCaller := cliSocket(t, f, reg, nil)
	commitT(t, f.repo, "b.txt", "bee\n", "b")
	v := f.create("Edit b")
	writeT(t, filepath.Join(v.Worktree, "b.txt"), "changed\n")

	setCaller(cli.Caller{Agent: true, What: "fake", InFlint: true})
	if _, errs, code := flint("task", "revert", v.ID, "b.txt"); code != 1 || !strings.Contains(errs, "run by an agent (fake)") {
		t.Fatalf("an agent's revert = %d %q", code, errs)
	}
	setCaller(cli.Caller{})

	var asked []string
	f.app.ask = func(title, msg, ok string) bool {
		asked = append(asked, title+": "+msg)
		return false
	}
	if _, errs, code := flint("task", "revert", v.ID, "b.txt"); code != 1 || errs != "flint: not reverted: cancelled\n" {
		t.Fatalf("declined revert = %d %q", code, errs)
	}
	if len(asked) != 1 || !strings.Contains(asked[0], "b.txt goes back to how it was") {
		t.Fatalf("asked %q", asked)
	}
	if s, _ := readT(t, filepath.Join(v.Worktree, "b.txt")); s != "changed\n" {
		t.Fatalf("b.txt after a no = %q", s)
	}
	f.app.ask = func(string, string, string) bool { return true }
	if _, errs, code := flint("task", "revert", v.ID, "../b.txt"); code != 1 || errs == "" {
		t.Fatalf("revert outside = %d %q", code, errs)
	}
	if out, errs, code := flint("task", "revert", v.ID, "b.txt"); code != 0 || !strings.HasPrefix(out, "Reverted b.txt in the worktree") {
		t.Fatalf("revert = %d %q %q", code, out, errs)
	}
	if s, _ := readT(t, filepath.Join(v.Worktree, "b.txt")); s != "bee\n" {
		t.Fatalf("b.txt = %q", s)
	}
}

// task reviewed is the user's statement: Flint asks in its own dialog for a
// person in a terminal, and refuses every agent with no dialog. task diff
// shows the marks to anyone, agents included.
func TestCLITaskReviewed(t *testing.T) {
	f, reg := cliApp(t)
	var asked []cli.Question
	answer := false
	flint, setCaller := cliSocket(t, f, reg, func(q cli.Question) bool {
		asked = append(asked, q)
		return answer
	})
	commitT(t, f.repo, "b.txt", "bee\n", "b")
	v := f.create("Edit b")
	writeT(t, filepath.Join(v.Worktree, "b.txt"), "changed\n")

	for _, inFlint := range []bool{true, false} {
		setCaller(cli.Caller{Agent: true, What: "fake", InFlint: inFlint})
		if _, errs, code := flint("task", "reviewed", v.ID, "b.txt"); code != 1 || errs == "" {
			t.Fatalf("an agent's mark (in Flint %v) = %d %q", inFlint, code, errs)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("an agent's mark was asked about: %+v", asked)
	}
	// An agent reads the marks.
	if out, _, code := flint("task", "diff", v.ID); code != 0 || strings.Contains(out, "(reviewed)") {
		t.Fatalf("an agent's task diff = %d\n%s", code, out)
	}
	setCaller(cli.Caller{})

	if _, errs, code := flint("task", "reviewed", v.ID, "b.txt"); code != 1 || !strings.Contains(errs, cli.NotApproved) {
		t.Fatalf("declined = %d %q", code, errs)
	}
	if len(asked) != 1 || asked[0].Title != "Mark as reviewed by you?" || !strings.Contains(asked[0].Message, "File: b.txt") {
		t.Fatalf("asked %+v", asked)
	}
	if len(f.savedTask(v.ID).Reviewed) != 0 {
		t.Fatal("marked after a no")
	}
	answer = true
	if out, errs, code := flint("task", "reviewed", v.ID, "b.txt"); code != 0 || !strings.Contains(out, "Marked b.txt reviewed (1 of 1 file(s) reviewed by you)") {
		t.Fatalf("mark = %d %q %q", code, out, errs)
	}
	if out, _, code := flint("task", "diff", v.ID); code != 0 || !strings.Contains(out, "b.txt (reviewed)") || !strings.Contains(out, "1 of 1 file(s) reviewed by you") {
		t.Fatalf("task diff = %d\n%s", code, out)
	}
	if out, _, code := flint("task", "diff", v.ID, "--json"); code != 0 || !strings.Contains(out, `"reviewed": [`) {
		t.Fatalf("task diff --json = %d\n%s", code, out)
	}
	if _, errs, code := flint("task", "reviewed", v.ID, "a.txt"); code != 1 || !strings.Contains(errs, "not one of the files") {
		t.Fatalf("mark of an unchanged file = %d %q", code, errs)
	}
	if out, errs, code := flint("task", "reviewed", "--unmark", v.ID, "b.txt"); code != 0 || !strings.HasPrefix(out, "Unmarked b.txt") {
		t.Fatalf("unmark = %d %q %q", code, out, errs)
	}
}
