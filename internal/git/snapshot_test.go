package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSnapshotOfTheLastCommit(t *testing.T) {
	ctx := context.Background()
	empty := newEmptyRepo(t)
	if files, err := empty.HeadFiles(ctx, []string{"a"}); err != nil || len(files) != 0 {
		t.Errorf("before the first commit: %v, %v", files, err)
	}
	if at, err := empty.HeadTime(ctx); err != nil || at != 0 {
		t.Errorf("HeadTime before the first commit = %d, %v", at, err)
	}

	r := newRepo(t)
	writeFile(t, r.Root, ".gitignore", "*.log\n")
	writeFile(t, r.Root, "dir/a b.txt", "a\n\nb")
	writeFile(t, r.Root, "dir/*", "star\n")
	writeFile(t, r.Root, "kept.log", "tracked\n")
	mustGit(t, r.Root, "add", "-f", "kept.log")
	commitAll(t, r.Root, "more")

	ignored, err := r.Ignored(ctx, []string{"x.log", "kept.log", "dir/a b.txt", "dir/y.log"})
	if err != nil || len(ignored) != 2 || !ignored["x.log"] || !ignored["dir/y.log"] {
		t.Errorf("Ignored = %v, %v", ignored, err)
	}
	if ignored, err = r.Ignored(ctx, []string{"dir/a b.txt"}); err != nil || len(ignored) != 0 {
		t.Errorf("Ignored with none = %v, %v", ignored, err)
	}

	one, err := r.HeadFiles(ctx, []string{"dir/*", "nothing"})
	if err != nil || len(one) != 1 || one["dir/*"].Size != 5 {
		t.Errorf("a file named * = %v, %v", one, err)
	}
	// More paths than one command line takes.
	paths := []string{"dir"}
	for range 300 {
		paths = append(paths, strings.Repeat("n", 100))
	}
	files, err := r.HeadFiles(ctx, append(paths, "README.md"))
	if err != nil || len(files) != 3 {
		t.Fatalf("HeadFiles = %v, %v", files, err)
	}
	blobs, err := r.Blobs(ctx, []string{files["dir/a b.txt"].Hash, strings.Repeat("0", 40), files["README.md"].Hash})
	if err != nil || len(blobs) != 2 || string(blobs[files["dir/a b.txt"].Hash]) != "a\n\nb" || string(blobs[files["README.md"].Hash]) != "hello\n" {
		t.Errorf("Blobs = %q, %v", blobs, err)
	}
	if _, err := r.Blobs(ctx, []string{"--batch-all-objects"}); err == nil {
		t.Error("an option was taken for an object")
	}
	if at, err := r.HeadTime(ctx); err != nil || at == 0 {
		t.Errorf("HeadTime = %d, %v", at, err)
	}
}

func TestFilesOfARevisionAndTheWorkTree(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	writeFile(t, r.Root, ".gitignore", "*.log\n")
	writeFile(t, r.Root, "run.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(r.Root, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("README.md", filepath.Join(r.Root, "link")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	base := commitAll(t, r.Root, "base")
	writeFile(t, r.Root, "new.txt", "new\n")
	writeFile(t, r.Root, "x.log", "ignored\n")
	if err := removeFile(r.Root, "README.md"); err != nil {
		t.Fatal(err)
	}

	at, err := r.FilesAt(ctx, base, []string{"run.sh", "link", "new.txt", "README.md"})
	if err != nil || len(at) != 3 || at["link"].Mode != "120000" || at["run.sh"].Mode != "100755" || at["README.md"].Size != 6 {
		t.Errorf("FilesAt = %v, %v", at, err)
	}
	if _, err := r.FilesAt(ctx, "--name-only", nil); err == nil {
		t.Error("an option was taken for a revision")
	}
	head, err := r.HeadFiles(ctx, []string{"link", "run.sh"})
	if err != nil || len(head) != 1 {
		t.Errorf("HeadFiles with a link = %v, %v", head, err)
	}
	files, err := r.WorkFiles(ctx)
	if want := []string{".gitignore", "README.md", "link", "new.txt", "run.sh"}; err != nil || !slices.Equal(files, want) {
		t.Errorf("WorkFiles = %v, %v, want %v", files, err, want)
	}
}
