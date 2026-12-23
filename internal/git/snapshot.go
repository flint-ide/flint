package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// What local history (internal/features/localhistory) asks about the files
// that changed: which are ignored, and what the last commit holds of them.

// maxPathArgs bounds the paths given to one git process, in bytes: Windows
// takes 32 KiB of command line.
const maxPathArgs = 16 << 10

// Ignored returns those of the repo-relative paths git ignores. A tracked
// file is never ignored, whatever .gitignore says.
func (r *Repo) Ignored(ctx context.Context, paths []string) (map[string]bool, error) {
	ignored := map[string]bool{}
	if len(paths) == 0 {
		return ignored, nil
	}
	out, err := r.gitInput(ctx, []byte(strings.Join(paths, "\x00")+"\x00"), "check-ignore", "-z", "--stdin")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return ignored, nil // none is
	}
	if err != nil {
		return nil, err
	}
	for _, p := range splitNUL(out) {
		ignored[p] = true
	}
	return ignored, nil
}

// HeadFile is a regular file of the last commit.
type HeadFile struct {
	// Hash is git's object id, Size the length in bytes.
	Hash string
	Size int64
}

// HeadFiles are the regular files the last commit has at the repo-relative
// paths, or below one that is a folder there; nothing before the first
// commit.
func (r *Repo) HeadFiles(ctx context.Context, paths []string) (map[string]HeadFile, error) {
	files := map[string]HeadFile{}
	at, err := r.FilesAt(ctx, "HEAD", paths)
	if err != nil {
		if r.unborn(err) {
			return files, nil
		}
		return nil, err
	}
	for path, f := range at {
		if strings.HasPrefix(f.Mode, fileMode) { // no link
			files[path] = f.HeadFile
		}
	}
	return files, nil
}

// FileAtRev is a file or a link of a commit; Mode is git's ("100644",
// "100755", or "120000" for a link, whose contents are its target).
type FileAtRev struct {
	HeadFile
	Mode string
}

// FilesAt are the files and links the commit rev has at the repo-relative
// paths, or below one that is a folder there. Submodules are left out.
func (r *Repo) FilesAt(ctx context.Context, rev string, paths []string) (map[string]FileAtRev, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return nil, errors.New("invalid revision " + rev)
	}
	files := map[string]FileAtRev{}
	for len(paths) > 0 {
		n, size := 0, 0
		for n < len(paths) && (n == 0 || size+len(paths[n]) < maxPathArgs) {
			size += len(paths[n]) + len(literal(""))
			n++
		}
		out, err := r.git(ctx, append([]string{"ls-tree", "-r", "-l", "-z", rev, "--"}, literals(paths[:n])...)...)
		if err != nil {
			return nil, err
		}
		paths = paths[n:]
		for _, line := range splitNUL(out) {
			// <mode> <type> <hash> <size>\t<path>
			meta, path, ok := strings.Cut(line, "\t")
			f := strings.Fields(meta)
			if !ok || len(f) != 4 || f[1] != "blob" {
				continue
			}
			if size, err := strconv.ParseInt(f[3], 10, 64); err == nil {
				files[path] = FileAtRev{HeadFile: HeadFile{Hash: f[2], Size: size}, Mode: f[0]}
			}
		}
	}
	return files, nil
}

// WorkFiles lists the files of the work tree git knows or would add: tracked
// ones (also one deleted from disk) and untracked ones it does not ignore.
// The paths are slash-separated, relative to the top, sorted, each once.
func (r *Repo) WorkFiles(ctx context.Context) ([]string, error) {
	out, err := r.git(ctx, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	paths := splitNUL(out)
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// unborn reports whether err is git saying that HEAD has no commit yet.
func (r *Repo) unborn(err error) bool {
	var gerr *Error
	return errors.As(err, &gerr) && strings.Contains(gerr.Msg, "Not a valid object name")
}

// Blobs reads the objects with these ids with one git process.
func (r *Repo) Blobs(ctx context.Context, ids []string) (map[string][]byte, error) {
	blobs := make(map[string][]byte, len(ids))
	if len(ids) == 0 {
		return blobs, nil
	}
	for _, id := range ids {
		if !isObjectID(id) {
			return nil, fmt.Errorf("invalid object id %q", id)
		}
	}
	out, err := r.gitInput(ctx, []byte(strings.Join(ids, "\n")+"\n"), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	for len(out) > 0 {
		// <id> <type> <size>\n<contents>\n, or "<id> missing\n"
		header, rest, ok := bytes.Cut(out, []byte{'\n'})
		if !ok {
			return nil, errors.New("git cat-file: output cut off")
		}
		f := strings.Fields(string(header))
		if len(f) == 2 {
			out = rest
			continue
		}
		if len(f) != 3 {
			return nil, fmt.Errorf("git cat-file: unexpected line %q", header)
		}
		size, err := strconv.Atoi(f[2])
		if err != nil || size < 0 || size >= len(rest) {
			return nil, errors.New("git cat-file: output cut off")
		}
		if f[1] == "blob" {
			blobs[f[0]] = rest[:size]
		}
		out = rest[size+1:]
	}
	return blobs, nil
}

func isObjectID(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}

// HeadTime is when the last commit was made (unix seconds, the committer's
// time), 0 before the first commit.
func (r *Repo) HeadTime(ctx context.Context) (int64, error) {
	out, err := r.git(ctx, "log", "-1", "--format=%ct")
	if err != nil {
		if strings.Contains(err.Error(), "does not have any commits yet") {
			return 0, nil
		}
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
}
