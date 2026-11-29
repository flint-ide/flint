//go:build unix

package remotefs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"flint/internal/remoteproto"
)

// setHook sets Write's test hook for the test.
func setHook(t *testing.T, fn func(stage string)) {
	t.Helper()
	testHookFn = fn
	t.Cleanup(func() { testHookFn = nil })
}

// swapForHooks replaces dir/a with a link to dir/.git/hooks, keeping the
// real directory as dir/a.old.
func swapForHooks(t *testing.T, dir string) {
	t.Helper()
	if err := os.Rename(filepath.Join(dir, "a"), filepath.Join(dir, "a.old")); err != nil {
		t.Error(err)
	}
	if err := os.Symlink(".git/hooks", filepath.Join(dir, "a")); err != nil {
		t.Error(err)
	}
}

// A directory of the path swapped for a link to .git/hooks after the file
// was checked (or written, right before the rename) does not carry the save
// into .git: it lands in the directory that was checked.
func TestWriteParentSwapAfterCheck(t *testing.T) {
	for _, stage := range []string{"checked", "written"} {
		t.Run(stage, func(t *testing.T) {
			dir := folder(t)
			put(t, filepath.Join(dir, "a", "pre-commit"), "echo one\n")
			if err := os.MkdirAll(filepath.Join(dir, ".git", "hooks"), 0o755); err != nil {
				t.Fatal(err)
			}
			f := newFS(true)
			_, v := readText(t, f, dir, "a/pre-commit")
			setHook(t, func(s string) {
				if s == stage {
					swapForHooks(t, dir)
				}
			})
			_, err := f.Write(context.Background(), dir, wp(dir, "a/pre-commit", "echo two\n", v))
			if _, statErr := os.Lstat(filepath.Join(dir, ".git", "hooks", "pre-commit")); statErr == nil {
				t.Fatal("the save landed in .git/hooks")
			}
			if err != nil {
				t.Fatalf("write: %v", err)
			}
			if b, _ := os.ReadFile(filepath.Join(dir, "a.old", "pre-commit")); string(b) != "echo two\n" {
				t.Errorf("checked file = %q, want the save", b)
			}
		})
	}
}

// Swapped after the path was resolved and before the directory was opened,
// the save is refused, even though .git/hooks holds a file of the same
// version.
func TestWriteParentSwapAfterResolve(t *testing.T) {
	dir := folder(t)
	put(t, filepath.Join(dir, "a", "pre-commit"), "echo one\n")
	put(t, filepath.Join(dir, ".git", "hooks", "pre-commit"), "echo one\n")
	f := newFS(true)
	_, v := readText(t, f, dir, "a/pre-commit")
	setHook(t, func(s string) {
		if s == "resolved" {
			swapForHooks(t, dir)
		}
	})
	if _, err := f.Write(context.Background(), dir, wp(dir, "a/pre-commit", "echo two\n", v)); code(err) != remoteproto.CodeRefused {
		t.Fatalf("write = %v, want a refusal", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".git", "hooks", "pre-commit")); string(b) != "echo one\n" {
		t.Errorf(".git/hooks/pre-commit = %q", b)
	}
}
