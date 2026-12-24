package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const identity = "[user]\n\tname = T\n\temail = t@example.com\n[commit]\n\tgpgsign = false\n"

// A copy is a repository git accepts: clean, with its commit, ready for
// another one, and apart from the other copies.
func TestCopy(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	tm := &Template{Config: identity, Files: map[string]string{"a.txt": "one\n", "sub/b.txt": "two\n"}, Message: "initial"}
	empty := &Template{Config: identity}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	first, second, bare := t.TempDir(), filepath.Join(t.TempDir(), "new", "repo"), t.TempDir()
	tm.Copy(t, first)
	tm.Copy(t, second)
	empty.Copy(t, bare)

	if got := git(first, "status", "--porcelain"); got != "" {
		t.Errorf("a copy is not clean: %q", got)
	}
	if got := git(first, "fsck", "--strict"); got != "" {
		t.Errorf("fsck: %q", got)
	}
	if err := os.WriteFile(filepath.Join(first, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(first, "commit", "-q", "-am", "second")
	if got := git(first, "log", "--format=%s %an <%ae>", "main"); got != "second T <t@example.com>\ninitial T <t@example.com>" {
		t.Errorf("log = %q", got)
	}
	if got := git(second, "log", "--format=%s"); got != "initial" {
		t.Errorf("the other copy has %q", got)
	}
	if got := git(bare, "status", "--porcelain", "--branch"); got != "## No commits yet on main" {
		t.Errorf("without files: %q", got)
	}
}
