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
