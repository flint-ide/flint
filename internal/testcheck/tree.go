package testcheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"flint/internal/git"
	"flint/internal/pathcmp"
)

// Bounds of a copy.
const (
	maxFiles    = 100_000
	maxBytes    = 2 << 30
	maxChanged  = 5000
	maxBaseText = 64 << 20
	// maxPackages bounds the package.json folders whose dependencies are linked.
	maxPackages = 500
)

// copyTree copies files (slash-separated paths) of the work tree src into the
// new folder dst: regular files with their executable bit, and links as
// links. What is no longer there, or is something else, is left out. Both
// sides go through os.Root, so a folder swapped for a link meanwhile leads
// nowhere outside.
//
// It is a plain copy, not a linked git worktree: a test that runs git in it
// cannot change the user's repository, and a crash leaves nothing in it.
func copyTree(ctx context.Context, src string, files []string, dst string) error {
	if len(files) > maxFiles {
		return fmt.Errorf("the repository has more than %d files", maxFiles)
	}
	from, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer from.Close()
	if err := os.Mkdir(dst, 0o700); err != nil {
		return err
	}
	to, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer to.Close()
	left := int64(maxBytes)
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := copyEntry(from, to, src, dst, filepath.FromSlash(f), left)
		if err != nil {
			return err
		}
		if left -= n; left < 0 {
			return fmt.Errorf("the repository's files are larger than %d GiB", maxBytes>>30)
		}
	}
	return nil
}

func copyEntry(from, to *os.Root, src, dst, rel string, left int64) (int64, error) {
	info, err := from.Lstat(rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 0, nil // deleted, and not committed yet
	case err != nil:
		return 0, err
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := from.Readlink(rel)
		if err != nil {
			return 0, err
		}
		return 0, writeLink(to, rel, moved(target, src, dst))
	case !info.Mode().IsRegular():
		return 0, nil // a submodule's folder
	case info.Size() > left:
		return info.Size(), nil
	}
	in, err := from.Open(rel)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	if now, err := in.Stat(); err != nil || !now.Mode().IsRegular() {
		return 0, fmt.Errorf("%s changed while Flint copied it", rel)
	}
	if err := parent(to, rel); err != nil {
		return 0, err
	}
	out, err := to.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode(info.Mode()&0o100 != 0))
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(in, left+1))
	return n, errors.Join(err, out.Close())
}

func mode(executable bool) fs.FileMode {
	if executable {
		return 0o700
	}
	return 0o600
}

func parent(root *os.Root, rel string) error {
	if dir := filepath.Dir(rel); dir != "." {
		return root.MkdirAll(dir, 0o700)
	}
	return nil
}

func writeLink(root *os.Root, rel, target string) error {
	if err := parent(root, rel); err != nil {
		return err
	}
	return root.Symlink(target, rel)
}

// moved is the target of a link that names a place in src, in dst instead.
func moved(target, src, dst string) string {
	if !filepath.IsAbs(target) {
		return target
	}
	if rel, ok := pathcmp.Rel(src, target); ok {
		return filepath.Join(dst, rel)
	}
	return target
}

// base is the changed files as they were where the task started.
type base struct {
	commit string
	files  map[string]git.TreeFile
	blobs  map[string][]byte
}

// readBase reads the changed paths as they are at commit.
func readBase(ctx context.Context, repo *git.Repo, commit string, paths []string) (base, error) {
	files, err := repo.FilesAt(ctx, commit, paths)
	if err != nil {
		return base{}, err
	}
	var ids []string
	var size int64
	for p, f := range files {
		if !f.Regular && !f.Link { // a submodule
			delete(files, p)
			continue
		}
		ids = append(ids, f.Hash)
		size += f.Size
	}
	if size > maxBaseText {
		return base{}, fmt.Errorf("the changed files are larger than %d MiB", maxBaseText>>20)
	}
	blobs, err := repo.Blobs(ctx, ids)
	return base{commit: commit, files: files, blobs: blobs}, err
}

// text is path's content at the base, "" when it was not there.
func (b base) text(path string) string { return string(b.blobs[b.files[path].Hash]) }

// putBack makes paths in the copy tree what they were at the base: their old
// content, or nothing for a new file.
func putBack(tree string, paths []string, b base) error {
	root, err := os.OpenRoot(tree)
	if err != nil {
		return err
	}
	defer root.Close()
	// First what is there now goes, what is in a folder before the folder: it
	// may have been a file.
	for _, p := range slices.Backward(slices.Sorted(slices.Values(paths))) {
		rel := filepath.FromSlash(p)
		if _, err := root.Lstat(rel); err != nil {
			continue
		}
		if err := root.Remove(rel); err != nil {
			return err
		}
		for dir := filepath.Dir(rel); dir != "." && root.Remove(dir) == nil; dir = filepath.Dir(dir) {
			// A folder the change made goes too.
		}
	}
	for _, p := range paths {
		f, ok := b.files[p]
		if !ok {
			continue
		}
		blob, ok := b.blobs[f.Hash]
		if !ok {
			return fmt.Errorf("git has no content of %s where the task started", p)
		}
		rel := filepath.FromSlash(p)
		if f.Link {
			if err := writeLink(root, rel, string(blob)); err != nil {
				return err
			}
			continue
		}
		if err := parent(root, rel); err != nil {
			return err
		}
		if err := root.WriteFile(rel, blob, mode(f.Exec)); err != nil {
			return err
		}
	}
	return nil
}

// linkModules gives every package.json folder of the copy the packages
// installed for it: a folder of links to each installed package, the work
// tree's own or else the checkout's, so nothing is installed and what a tool
// adds to node_modules stays in the copy. A link to a package of the
// repository itself (a workspace) leads to the copy's, which will run at runs.
func linkModules(tree, runs string, files []string, worktree, checkout string) error {
	n := 0
	for _, f := range files {
		if path.Base(f) != "package.json" {
			continue
		}
		if n++; n > maxPackages {
			return fmt.Errorf("the repository has more than %d package.json files", maxPackages)
		}
		dir := filepath.FromSlash(path.Dir(f))
		at := filepath.Join(tree, dir, "node_modules")
		if _, err := os.Lstat(at); err == nil {
			continue // committed
		}
		if _, err := os.Stat(filepath.Dir(at)); err != nil {
			continue
		}
		for _, top := range []string{worktree, checkout} {
			from := filepath.Join(top, dir, "node_modules")
			entries, err := os.ReadDir(from)
			if err != nil {
				continue
			}
			if err := linkPackages(at, from, entries, top, tree, runs); err != nil {
				return err
			}
			break
		}
	}
	return nil
}

// cacheEntry: name is what a tool wrote into node_modules, not a package.
func cacheEntry(name string) bool {
	return strings.HasPrefix(name, ".") && name != ".bin" && name != ".pnpm" && name != ".modules.yaml" && name != ".package-lock.json"
}

func linkPackages(at, from string, entries []fs.DirEntry, top, tree, runs string) error {
	if err := os.Mkdir(at, 0o700); err != nil {
		return err
	}
	for _, e := range entries {
		src, dst := filepath.Join(from, e.Name()), filepath.Join(at, e.Name())
		if cacheEntry(e.Name()) {
			continue
		}
		if strings.HasPrefix(e.Name(), "@") && e.IsDir() {
			scoped, err := os.ReadDir(src)
			if err != nil {
				return err
			}
			if err := linkPackages(dst, src, scoped, top, tree, runs); err != nil {
				return err
			}
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 {
			if rel := workspace(src, top, tree); rel != "" {
				src = filepath.Join(runs, rel)
			}
		}
		if err := os.Symlink(src, dst); err != nil {
			return err
		}
	}
	return nil
}

// workspace is the folder in the repository top a link of node_modules leads
// to, when it is one of its packages the copy tree has; "" when it is not.
func workspace(link, top, tree string) string {
	real, err := filepath.EvalSymlinks(link)
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(top); err == nil {
		top = resolved
	}
	rel, ok := pathcmp.Rel(top, real)
	if !ok || strings.Contains("/"+filepath.ToSlash(rel)+"/", "/node_modules/") {
		return ""
	}
	if _, err := os.Stat(filepath.Join(tree, rel)); err != nil {
		return ""
	}
	return rel
}

// RemoveAll removes a check's folder with whatever its tests left in it, a
// folder they made read-only included. Links are removed, never followed.
func RemoveAll(dir string) error {
	if os.RemoveAll(dir) == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
			if err != nil {
				return nil // unreadable until now: the walk is over it, RemoveAll is not
			}
		}
		return nil
	})
	return os.RemoveAll(dir)
}
