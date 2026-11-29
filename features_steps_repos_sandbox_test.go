package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flint/internal/extensions/sandbox"
	"flint/internal/feature"
	"flint/internal/runner"
)

// A script step of a task in a joint group (a run across several
// repositories) is granted its own worktree, not the other repositories'.
func TestSandboxedScriptGrantsOnlyItsOwnWorktree(t *testing.T) {
	j := newJointFixture(t, 2, 0)
	made := j.createJoint("Joint")

	probe, launcher := probeSandbox, sandboxLauncher
	probeSandbox = func() sandbox.Support { return sandbox.Support{Available: true, Mechanism: "test"} }
	sandboxLauncher = func() (string, error) { return "/bin/true", nil }
	t.Cleanup(func() { probeSandbox, sandboxLauncher = probe, launcher })
	useStepTempBase(t)

	for i, own := range made {
		sb, err := j.app.stepSandbox(own.Worktree, feature.Sandbox{})
		if err != nil {
			t.Fatal(err)
		}
		granted := func(dir string) bool {
			real := realPath(dir)
			return slices.ContainsFunc(sb.policy.Write, func(w string) bool {
				return w == real || strings.HasPrefix(real, w+string(filepath.Separator))
			})
		}
		if !granted(own.Worktree) {
			t.Errorf("task %d: its own worktree is not writable: %v", i, sb.policy.Write)
		}
		for k, other := range made {
			if k != i && (granted(other.Worktree) || granted(other.Checkout)) {
				t.Errorf("task %d: the sandbox grants repository %d: %v", i, k, sb.policy.Write)
			}
		}
		sb.cleanup()
	}
}

// The same in the real sandbox: a script writes its own worktree and is
// refused the other repository's worktree.
func TestSandboxedScriptCannotWriteTheOtherRepositories(t *testing.T) {
	requirePTY(t)
	needSandbox(t)
	j := newJointFixture(t, 2, 0)
	a := j.app
	a.runEvents = newRunEvents(a)
	a.runs = runner.NewManager(a.runEvents)
	a.mcp, a.mcpSources = newMCP(a)
	t.Cleanup(func() {
		a.runs.CloseAll()
		_ = a.mcp.Close()
	})
	made := j.createJoint("Joint")
	inside := filepath.Join(made[0].Worktree, "inside.txt")
	other := filepath.Join(made[1].Worktree, "other.txt")
	writeRunJSON(t, made[0].Checkout, "echo in > "+inside+" && echo wrote-inside; echo out > "+other+" || echo refused-other")
	res, err := (featureHost{a}).RunConfiguration(context.Background(), made[0].ID, "test", feature.RunOptions{Sandbox: &feature.Sandbox{}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "wrote-inside") || !strings.Contains(res.Output, "refused-other") {
		t.Fatalf("result %+v", res)
	}
	if _, err := os.Stat(other); err == nil {
		t.Error("the script wrote another repository's worktree")
	}
}
