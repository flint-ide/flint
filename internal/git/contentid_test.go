package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ContentIDs: git's blob id of a regular file (hashed in one call), a link's
// target (never followed), "deleted" for a missing path, and "" for what has
// no content identity or leads out of the work tree.
func TestContentIDs(t *testing.T) {
	r := newRepo(t)
	writeFile(t, r.Root, "a.txt", "one\n")
	writeFile(t, r.Root, "dir/b.txt", "two\n")
	outside := t.TempDir()
	writeFile(t, outside, "secret.txt", "keep\n")
	if err := os.Symlink(outside, filepath.Join(r.Root, "out")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if err := os.Symlink("a.txt", filepath.Join(r.Root, "link")); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"gone.txt": DeletedID, "link": "link:a.txt", "out/secret.txt": "", "dir": "", "../x": ""}
	// A FIFO is never handed to git, which would block reading it.
	if err := mkfifo(filepath.Join(r.Root, "fifo")); err == nil {
		want["fifo"] = ""
	}
	ids, err := r.ContentIDs(t.Context(), []string{"a.txt", "dir/b.txt", "gone.txt", "link", "out/secret.txt", "fifo", "dir", "../x"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "blob:" + mustGit(t, r.Root, "hash-object", "a.txt"); ids["a.txt"] != want {
		t.Errorf("a.txt = %q, want %q", ids["a.txt"], want)
	}
	if !strings.HasPrefix(ids["dir/b.txt"], "blob:") || ids["dir/b.txt"] == ids["a.txt"] {
		t.Errorf("dir/b.txt = %q", ids["dir/b.txt"])
	}
	for p, w := range want {
		if ids[p] != w {
			t.Errorf("%s = %q, want %q", p, ids[p], w)
		}
	}
	writeFile(t, r.Root, "a.txt", "changed\n")
	if again, _ := r.ContentIDs(t.Context(), []string{"a.txt"}); again["a.txt"] == ids["a.txt"] {
		t.Error("a changed file kept its identity")
	}
}
