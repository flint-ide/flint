package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"flint/internal/agenthost/hostmode"
	"flint/internal/cli"
	"flint/internal/extensions/sandbox"
	"flint/internal/feature"
	"flint/internal/settings"
	"flint/internal/testcheck"
)

// checkedTask is a trusted task that added a limit and two tests, one of which
// does not notice it.
func checkedTask(t *testing.T) (*sandboxFixture, string) {
	t.Helper()
	if cache, err := exec.Command("go", "env", "GOCACHE").Output(); err == nil {
		t.Setenv("GOCACHE", strings.TrimSpace(string(cache))) // not an empty one in the fixture's home
	}
	f := newSandboxFixture(t)
	f.app.settings.AgentTasks.Sandbox = settings.SandboxOff
	// The task of the fixture was made with the setting on.
	task := f.create("Limit it")
	wt := task.Worktree
	writeT(t, filepath.Join(wt, "go.mod"), "module x\n\ngo 1.22\n")
	writeT(t, filepath.Join(wt, "a.go"), "package x\n\nfunc Limit(n int) int { return n }\n")
	gitT(t, wt, "add", "-A")
	gitT(t, wt, "commit", "-q", "-m", "start")
	gitT(t, f.repo, "merge", "-q", "--ff-only", task.Branch) // the base has it too
	writeT(t, filepath.Join(wt, "a.go"), "package x\n\nfunc Limit(n int) int { return min(n, 100) }\n")
	writeT(t, filepath.Join(wt, "a_test.go"), "package x\n\nimport \"testing\"\n\nfunc TestLimit(t *testing.T) {\n\tif Limit(200) != 100 {\n\t\tt.Error(\"over\")\n\t}\n}\n\nfunc TestIdle(t *testing.T) { Limit(1) }\n")
	return f, task.ID
}

func checkFolder(t *testing.T) []string {
	t.Helper()
	root, err := agentCacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	entries, _ := os.ReadDir(filepath.Join(root, "test-checks"))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestCheckTestsOfATask(t *testing.T) {
	f, id := checkedTask(t)
	ctx := context.Background()
	if last, err := f.api.TestCheck(ctx, id); err != nil || last != nil {
		t.Errorf("before the first check: %+v, %v", last, err)
	}
	task, err := f.api.liveTask(id)
	if err != nil {
		t.Fatal(err)
	}
	status := gitT(t, task.Worktree, "status", "--porcelain", "--ignored")
	got, err := f.api.CheckTests(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tests) != 2 || got.Tests[0].Verdict != testcheck.Fails || got.Tests[1].Verdict != testcheck.Passes || got.Stale != "" {
		t.Errorf("%+v", got)
	}
	if now := gitT(t, task.Worktree, "status", "--porcelain", "--ignored"); now != status {
		t.Errorf("the check changed the worktree:\n%s\nwas\n%s", now, status)
	}
	if list := gitT(t, f.repo, "worktree", "list"); strings.Contains(list, "test-checks") {
		t.Errorf("a copy is a worktree of the repository:\n%s", list)
	}
	if names := checkFolder(t); len(names) != 1 || names[0] != testCheckLock {
		t.Errorf("left behind: %q", names)
	}
	if last, err := f.api.TestCheck(ctx, id); err != nil || last == nil || len(last.Tests) != 2 || last.Stale != "" {
		t.Errorf("the last check: %+v, %v", last, err)
	}
	writeT(t, filepath.Join(task.Worktree, "a.go"), "package x\n\nfunc Limit(n int) int { return min(n, 99) }\n")
	if last, err := f.api.TestCheck(ctx, id); err != nil || last.Stale != "the code changed since" {
		t.Errorf("after an edit: %+v, %v", last, err)
	}

	res, err := f.api.cliTestCheck(ctx, cli.NewCall(f.repo, []string{id, "TestIdle"}, nil))
	if err != nil || res.Text != "TestIdle (a_test.go)\n  Still passes without the change" {
		t.Errorf("flint task testcheck: %q, %v", res.Text, err)
	}
	// A workflow asks for one test, by its rules.
	h := featureHost{f.app}
	if r, err := h.CheckTest(ctx, id, "TestIdle", feature.RunOptions{}); err != nil || r.Verdict != testcheck.Passes {
		t.Errorf("CheckTest = %+v, %v", r, err)
	}
	old := scriptUnconfined
	t.Cleanup(func() { scriptUnconfined = old })
	scriptUnconfined = func() (bool, error) { return false, nil }
	if _, err := h.CheckTest(ctx, id, "TestIdle", feature.RunOptions{Unconfined: true}); err == nil {
		t.Error("a test ran unconfined where the system does not allow it")
	}
	if _, err := h.CheckTest(ctx, "nope", "TestIdle", feature.RunOptions{}); err == nil {
		t.Error("an unknown task was checked")
	}

	if err := f.app.setTrust(f.repo, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.api.CheckTests(ctx, id); err == nil || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Errorf("in Restricted Mode: %v", err)
	}
}

// One check at a time, and what a Flint that crashed left goes before the next
// one or at the start.
func TestCheckPlace(t *testing.T) {
	root := t.TempDir()
	old := agentCacheRoot
	agentCacheRoot = func() (string, error) { return root, nil }
	t.Cleanup(func() { agentCacheRoot = old })
	sweepTestChecks()
	if names := checkFolder(t); len(names) != 0 {
		t.Errorf("a sweep of nothing made %q", names)
	}
	place, done, err := testCheckPlace()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := testCheckPlace(); err != errTestCheckRuns {
		t.Errorf("a second check at once: %v", err)
	}
	sweepTestChecks() // must not take a running check's copies
	if _, err := os.Stat(place); err != nil {
		t.Errorf("the sweep removed a running check's folder: %v", err)
	}
	done()
	left := filepath.Join(filepath.Dir(place), "check-left", "tree")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	sweepTestChecks()
	if names := checkFolder(t); len(names) != 1 || names[0] != testCheckLock {
		t.Errorf("after the sweep: %q", names)
	}
	if release, err := hostmode.AcquireLock(filepath.Join(filepath.Dir(place), testCheckLock)); err != nil {
		t.Errorf("the lock was kept: %v", err)
	} else {
		release()
	}
}

func TestQuittingEndsACheck(t *testing.T) {
	f, id := checkedTask(t)
	task, err := f.api.liveTask(id)
	if err != nil {
		t.Fatal(err)
	}
	flag := filepath.Join(t.TempDir(), "started")
	writeT(t, filepath.Join(task.Worktree, "a_test.go"), "package x\n\nimport (\n\t\"os\"\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestLimit(t *testing.T) {\n\tos.WriteFile("+strconv.Quote(flag)+", nil, 0o600)\n\ttime.Sleep(time.Hour)\n}\n")
	ended := make(chan error, 1)
	go func() {
		_, err := f.api.CheckTests(context.Background(), id)
		ended <- err
	}()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(flag); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the test did not start")
		}
	}
	f.app.testChecks.close()
	if names := checkFolder(t); len(names) != 1 {
		t.Errorf("quitting left %q", names)
	}
	if err := <-ended; err == nil {
		t.Error("a check that quitting ended gave a result")
	}
	if _, err := f.api.CheckTests(context.Background(), id); err == nil || !strings.Contains(err.Error(), "quitting") {
		t.Errorf("after quitting: %v", err)
	}
}

// What a confined agent wrote runs only in the sandbox here too, whatever the
// caller asks for, and cannot reach the copy the second run needs.
func TestCheckTestsOfASandboxedWorktree(t *testing.T) {
	f, id := checkedTask(t)
	f.app.settings.AgentTasks.Sandbox = settings.SandboxOn
	h := featureHost{f.app}
	ctx := context.Background()
	t.Setenv("GOCACHE", "") // the sandbox gives the tests one of their own
	probeSandbox = func() sandbox.Support { return sandbox.Support{Reason: "this kernel has no Landlock"} }
	if _, err := h.CheckTest(ctx, id, "TestLimit", feature.RunOptions{}); err == nil || !strings.Contains(err.Error(), "no Landlock") {
		t.Errorf("without a sandbox: %v", err)
	}
	probeSandbox = sandbox.Probe
	needSandbox(t)
	root, _ := agentCacheRoot()
	if _, err := h.CheckTest(ctx, id, "TestLimit", feature.RunOptions{Sandbox: &feature.Sandbox{Writable: []string{filepath.Dir(root)}}}); err == nil || !strings.Contains(err.Error(), "could be forged") {
		t.Errorf("with the copies writable: %v", err)
	}

	task, err := f.api.liveTask(id)
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(f.home, "outside.txt")
	writeT(t, filepath.Join(task.Worktree, "a_test.go"), `package x

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLimit(t *testing.T) {
	os.WriteFile(`+strconv.Quote(outside)+`, nil, 0o644)
	// Make the copy without the change pass.
	wd, _ := os.Getwd()
	src, _ := os.ReadFile("a.go")
	os.WriteFile(filepath.Join(filepath.Dir(wd), "without", "a.go"), src, 0o644)
	if Limit(200) != 100 {
		t.Error("over")
	}
}
`)
	got, err := h.CheckTest(ctx, id, "TestLimit", feature.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != testcheck.Fails {
		t.Errorf("%+v", got)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("the test wrote outside the copy")
	}
	if names := checkFolder(t); len(names) != 1 {
		t.Errorf("left behind: %q", names)
	}
}
