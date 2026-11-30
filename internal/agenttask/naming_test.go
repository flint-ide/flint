package agenttask

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSlug(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Add rate limiting to the public API", "add-rate-limiting-to-the-public-api"},
		{"  Fix: crash when   saving!!  ", "fix-crash-when-saving"},
		{"Zażółć gęślą jaźń", "zazolc-gesla-jazn"},
		{"Straße über Café", "strasse-uber-cafe"},
		{"日本語だけ", "task"},
		{"", "task"},
		{"---", "task"},
		{"refactor the session restore code so that dormant chats wake up faster", "refactor-the-session-restore-code-so"},
		{"averyveryveryveryveryveryveryveryveryverylongword", "averyveryveryveryveryveryveryveryveryver"},
		{"first line\nsecond line is ignored", "first-line"},
		{"..lock ref.lock", "lock-ref-lock"},
	}
	for _, tt := range tests {
		got := Slug(tt.in)
		if got != tt.want {
			t.Errorf("Slug(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if len(got) > maxSlug {
			t.Errorf("Slug(%q) longer than %d", tt.in, maxSlug)
		}
	}
}

func TestTitle(t *testing.T) {
	if got := Title("\n\n  Add   a   button \nmore"); got != "Add a button" {
		t.Errorf("Title = %q", got)
	}
	long := strings.Repeat("ab ", 60)
	if got := Title(long); len([]rune(got)) != maxTitle || !strings.HasSuffix(got, "…") {
		t.Errorf("Title(long) = %q", got)
	}
	if Title("   ") != "Agent task" {
		t.Error("empty title")
	}
}

func TestUnique(t *testing.T) {
	taken := map[string]bool{"agent/x": true, "agent/x-2": true}
	got, err := Unique("agent/x", func(s string) bool { return taken[s] })
	if err != nil || got != "agent/x-3" {
		t.Errorf("Unique = %q, %v", got, err)
	}
	if got, _ := Unique("agent/y", func(string) bool { return false }); got != "agent/y" {
		t.Errorf("free name changed: %q", got)
	}
	if _, err := Unique("a", func(string) bool { return true }); err == nil {
		t.Error("no error when every name is taken")
	}
}

func TestWorktreePath(t *testing.T) {
	// A host path: built with filepath, so the expectations use host-valid
	// absolute paths.
	root := t.TempDir()
	main := filepath.Join(root, "src", "flint")
	home := filepath.Join(root, "home")
	if got, want := WorktreePath("", home, main, "agent/fix-x"), filepath.Join(root, "src", "flint.worktrees", "agent-fix-x"); got != want {
		t.Errorf("default = %q, want %q", got, want)
	}
	if got, want := WorktreePath("~/worktrees", home, main, "agent/fix-x"), filepath.Join(home, "worktrees", "flint", "agent-fix-x"); got != want {
		t.Errorf("home = %q, want %q", got, want)
	}
	wt := filepath.Join(root, "wt")
	if got, want := WorktreePath(wt+string(filepath.Separator), home, main, "b"), filepath.Join(wt, "flint", "b"); got != want {
		t.Errorf("absolute = %q, want %q", got, want)
	}
}

func TestSafeFolder(t *testing.T) {
	for _, tc := range []struct{ goos, in, want string }{
		{"windows", "con", "con-task"},
		{"windows", "NUL.txt", "NUL.txt-task"},
		{"windows", "com1", "com1-task"},
		{"windows", "lpt9", "lpt9-task"},
		{"windows", "Com0", "Com0-task"},
		{"windows", "name.", "name.-task"},
		{"windows", "name ", "name -task"},
		{"windows", "console", "console"},
		{"windows", "com10", "com10"},
		{"windows", "com", "com"},
		{"windows", "fix-login", "fix-login"},
		{"linux", "con", "con"},
		{"linux", "name.", "name."},
		{"darwin", "nul", "nul"},
	} {
		if got := safeFolder(tc.goos, tc.in); got != tc.want {
			t.Errorf("safeFolder(%s, %q) = %q, want %q", tc.goos, tc.in, got, tc.want)
		}
	}
}

func TestWorktreePathForTheSystem(t *testing.T) {
	// filepath is the host's, so compare the last element only.
	if got := filepath.Base(worktreePath("windows", "", "", "/src/app", "Nul")); got != "Nul-task" {
		t.Errorf("windows: %q", got)
	}
	if got := worktreePath("linux", "", "", filepath.FromSlash("/src/app"), "nul"); got != filepath.Join(filepath.FromSlash("/src"), "app.worktrees", "nul") {
		t.Errorf("linux: %q", got)
	}
}
