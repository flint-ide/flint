package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/runner"
)

// A workflow step in one repository of a run across several (StepChatOptions.
// Alone) works in that repository's worktree and no other, also when it is
// the lead's; a step in several is the lead's chat with every worktree.
func TestStepChatAloneInAJointGroup(t *testing.T) {
	j := newJointFixture(t, 3, 0)
	made := j.createJoint("Joint")
	h := featureHost{j.app}
	ctx := context.Background()
	start := func(task string, opts feature.StepChatOptions) string {
		t.Helper()
		chat, err := h.StartStepChat(ctx, task, "claude", "go", opts)
		if err != nil {
			t.Fatal(err)
		}
		return chat
	}

	// Not alone: any member's chat is the lead's, with the other worktrees.
	chat := start(made[1].ID, feature.StepChatOptions{})
	if n, _ := j.app.orch.Get(chat); n.Cwd != made[0].Worktree {
		t.Errorf("a member's chat runs in %s, want the lead's %s", n.Cwd, made[0].Worktree)
	}
	if got := j.claude.foldersOf(chat); len(got) != 2 {
		t.Errorf("folders %v", got)
	}

	// Alone, in a member's repository: its own worktree, no folders.
	chat = start(made[1].ID, feature.StepChatOptions{Alone: true})
	if n, _ := j.app.orch.Get(chat); n.Cwd != made[1].Worktree {
		t.Errorf("an alone chat runs in %s, want %s", n.Cwd, made[1].Worktree)
	}
	if got := j.claude.foldersOf(chat); got != nil {
		t.Errorf("an alone chat got folders %v", got)
	}

	// Alone, in the lead's repository: still no folders.
	chat = start(made[0].ID, feature.StepChatOptions{Alone: true})
	if n, _ := j.app.orch.Get(chat); n.Cwd != made[0].Worktree {
		t.Errorf("an alone chat of the lead runs in %s", n.Cwd)
	}
	if got := j.claude.foldersOf(chat); got != nil {
		t.Errorf("the lead's alone chat got folders %v", got)
	}

	// An alone chat in an untrusted or gone worktree is refused, naming it.
	if err := os.RemoveAll(made[2].Worktree); err != nil {
		t.Fatal(err)
	}
	if _, err := h.StartStepChat(ctx, made[2].ID, "claude", "go", feature.StepChatOptions{Alone: true}); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("a gone worktree: %v", err)
	}
	if _, err := h.StartStepChat(ctx, made[0].ID, "claude", "go", feature.StepChatOptions{}); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("the group's chat with a worktree gone: %v", err)
	}
}

func TestContinueStepChatAloneInAJointGroup(t *testing.T) {
	j := newJointFixture(t, 2, 0)
	made := j.createJoint("Joint")
	h := featureHost{j.app}
	ctx := context.Background()
	chat, err := h.ContinueStepChat(ctx, made[1].ID, "claude", "session-1", "go on", feature.StepChatOptions{Alone: true})
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := j.app.orch.Get(chat); n.Cwd != made[1].Worktree {
		t.Errorf("continued in %s, want %s", n.Cwd, made[1].Worktree)
	}
	if got := j.claude.foldersOf(chat); got != nil {
		t.Errorf("folders %v", got)
	}
}

// A script in one repository must not plant what a later step reads in
// another repository of the group.
func TestRunConfigurationWatchesEveryWorktreeOfTheGroup(t *testing.T) {
	requirePTY(t)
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
	writeRunJSON(t, made[0].Checkout, "mkdir -p '"+filepath.Join(made[1].Worktree, ".claude")+"' && echo '{}' > '"+filepath.Join(made[1].Worktree, ".claude", "settings.json")+"'")
	res, err := featureHost{a}.RunConfiguration(context.Background(), made[0].ID, "test", feature.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) == 0 || !strings.Contains(strings.Join(res.Changed, " "), filepath.Base(made[1].Worktree)) {
		t.Errorf("Changed = %q", res.Changed)
	}
}
