//go:build windows

package agenttask

import "testing"

func TestByWorktreeIgnoresCaseAndSeparatorsOnWindows(t *testing.T) {
	s := Store{`C:\src\app`: {{ID: "t1", Worktree: `C:\src\app.worktrees\Fix-1`}}}
	for _, p := range []string{`C:\src\app.worktrees\Fix-1`, `c:\SRC\app.worktrees\fix-1`, `C:/src/app.worktrees/Fix-1`} {
		if got := s.ByWorktree(p); got != "t1" {
			t.Errorf("ByWorktree(%q) = %q", p, got)
		}
	}
	if s.ByWorktree(`C:\src\app.worktrees\Fix-2`) != "" {
		t.Error("another folder matched")
	}
}
