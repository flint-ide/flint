package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// What local history (internal/features/localhistory) and going back in a chat
// (internal/features/rewind) ask about the files that changed: which are
// ignored, and what a commit holds of them.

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
	entries, err := r.filesAt(ctx, "HEAD", paths)
	if err != nil {
		if r.unborn(err) {
			return map[string]HeadFile{}, nil
		}
		return nil, err
	}
	files := make(map[string]HeadFile, len(entries))
	for path, e := range entries {
		if e.Regular {
			files[path] = HeadFile{Hash: e.Hash, Size: e.Size}
		}
	}
	return files, nil
}

// TreeFile is what a commit has at a path.
type TreeFile struct {
	// Hash is git's object id, Size the length in bytes as git stores it.
	Hash string
	Size int64
	// Regular is a file and Link a symbolic link, whose text is its target;
	// neither: a submodule.
	Regular, Exec, Link bool
}

// FilesAt is what commit (a full hash) has at the repo-relative paths, or
// below one that is a folder there.
func (r *Repo) FilesAt(ctx context.Context, commit string, paths []string) (map[string]TreeFile, error) {
	if !objectName.MatchString(commit) {
		return nil, fmt.Errorf("invalid commit %q", commit)
	}
	return r.filesAt(ctx, commit, paths)
}

func (r *Repo) filesAt(ctx context.Context, rev string, paths []string) (map[string]TreeFile, error) {
	files := map[string]TreeFile{}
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
			if !ok || len(f) != 4 {
				continue
			}
			e := TreeFile{Hash: f[2], Regular: f[1] == "blob" && strings.HasPrefix(f[0], "100"), Exec: f[0] == "100755", Link: f[0] == "120000"}
			if size, err := strconv.ParseInt(f[3], 10, 64); err == nil {
				e.Size = size
			}
			files[path] = e
		}
	}
	return files, nil
}

// ChangedBetween lists the paths that differ between two commits (full
// hashes), a rename as both its names, and over reports that there are more
// than max.
func (r *Repo) ChangedBetween(ctx context.Context, a, b string, max int) (paths []string, over bool, err error) {
	if !objectName.MatchString(a) || !objectName.MatchString(b) {
		return nil, false, fmt.Errorf("invalid commits %q and %q", a, b)
	}
	out, err := r.git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", "--no-commit-id", a, b, "--")
	if err != nil {
		return nil, false, err
	}
	paths = splitNUL(out)
	if len(paths) > max {
		return paths[:max], true, nil
	}
	return paths, false, nil
}

// maxConverted bounds the files CheckoutTexts converts one git process each.
const maxConverted = 200

// CheckoutTexts are the texts commit has at paths as a checkout writes them:
// with the line ends and keywords git converts, exactly. A path is left out
// when a filter (Git LFS, git-crypt) makes its text, because that runs a
// program, and when more than maxConverted need converting.
func (r *Repo) CheckoutTexts(ctx context.Context, commit string, files map[string]TreeFile) (map[string][]byte, error) {
	texts := map[string][]byte{}
	if len(files) == 0 {
		return texts, nil
	}
	if !objectName.MatchString(commit) {
		return nil, fmt.Errorf("invalid commit %q", commit)
	}
	conv, err := r.conversions(ctx, slices.Collect(maps.Keys(files)))
	if err != nil {
		return nil, err
	}
	var ids []string
	converted := 0
	for path, f := range files {
		switch conv[path] {
		case convertNone:
			ids = append(ids, f.Hash)
		case convertText:
			if converted++; converted > maxConverted {
				continue
			}
			if texts[path], err = r.git(ctx, "cat-file", "--filters", commit+":"+path); err != nil {
				return nil, err
			}
		}
	}
	blobs, err := r.Blobs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for path, f := range files {
		if text, ok := blobs[f.Hash]; ok && conv[path] == convertNone {
			texts[path] = text
		}
	}
	return texts, nil
}

const (
	convertNone   = iota // the text is as git stores it
	convertText          // line ends, keywords or the encoding may differ
	convertFilter        // a program makes it
)

// conversions says what a checkout may do to the text of each path.
func (r *Repo) conversions(ctx context.Context, paths []string) (map[string]int, error) {
	set := map[string]string{}
	// Exit status 1: neither is set. The last value of a key counts.
	if out, err := r.git(ctx, "config", "--get-regexp", `^core\.(autocrlf|eol)$`); err == nil {
		for line := range strings.Lines(strings.ToLower(string(out))) {
			key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
			set[key] = value
		}
	}
	// On Windows the default line end is CRLF.
	crlf := set["core.autocrlf"] == "true" || set["core.eol"] == "crlf" || runtime.GOOS == "windows"
	out, err := r.gitInput(ctx, []byte(strings.Join(paths, "\x00")+"\x00"), "check-attr", "-z", "--stdin", "filter", "eol", "ident", "working-tree-encoding")
	if err != nil {
		return nil, err
	}
	conv := make(map[string]int, len(paths))
	for _, p := range paths {
		if crlf {
			conv[p] = convertText
		}
	}
	fields := splitNUL(out) // <path> <attribute> <value>, repeated
	for i := 0; i+2 < len(fields); i += 3 {
		path, attr, value := fields[i], fields[i+1], fields[i+2]
		switch {
		case value == "unspecified" || value == "unset":
		case attr == "filter":
			conv[path] = convertFilter
		case attr == "eol" && value != "crlf":
		case conv[path] == convertNone:
			conv[path] = convertText
		}
	}
	return conv, nil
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
