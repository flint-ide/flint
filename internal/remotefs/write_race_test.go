//go:build unix

package remotefs

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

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

// Saves of one file based on the same version, from several sessions at
// once: exactly one succeeds, every other gets the conflict.
func TestConcurrentWritesOneWins(t *testing.T) {
	dir := folder(t)
	put(t, filepath.Join(dir, "a.txt"), "one")
	_, v := readText(t, newFS(true), dir, "a.txt")
	// Widen the window between the version check and the rename.
	setHook(t, func(s string) {
		if s == "checked" {
			time.Sleep(20 * time.Millisecond)
		}
	})
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f := newFS(true) // one FS per session
			_, errs[i] = f.Write(context.Background(), dir, wp(dir, "a.txt", "writer "+string(rune('a'+i)), v))
		}()
	}
	wg.Wait()
	ok, conflicts := 0, 0
	winner := ""
	for i, err := range errs {
		switch code(err) {
		case 0:
			ok++
			winner = "writer " + string(rune('a'+i))
		case remoteproto.CodeConflict:
			conflicts++
		default:
			t.Errorf("write %d: %v", i, err)
		}
	}
	if ok != 1 || conflicts != n-1 {
		t.Fatalf("%d succeeded, %d conflicts; want 1 and %d", ok, conflicts, n-1)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != winner {
		t.Errorf("file = %q, want %q", b, winner)
	}
	pathLocksMu.Lock()
	left := len(pathLocks)
	pathLocksMu.Unlock()
	if left != 0 {
		t.Errorf("%d path locks left", left)
	}
}
