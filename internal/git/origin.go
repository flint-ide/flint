package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"flint/internal/osfile"
	"flint/internal/pathcmp"
)

// What agent blame (internal/features/agentblame) asks: which commits
// `git commit` made in a work tree since a moment, and which commits make the
// same change under another hash.

// maxHeadLog bounds the part of a HEAD log read at once.
const maxHeadLog = 1 << 20

// HeadLog is the reflog of HEAD of the work tree that contains dir: the file
// git appends a line to whenever HEAD moves there. It starts no process, so
// it can be asked at every command an agent runs. "" when dir is in no work
// tree, or in one whose .git names a folder that doesn't name it back (then
// the log could be another work tree's).
func HeadLog(dir string) string {
	for {
		dot := filepath.Join(dir, ".git")
		info, err := os.Lstat(dot)
		switch {
		case err != nil:
		case info.IsDir():
			return filepath.Join(dot, "logs", "HEAD")
		case info.Mode().IsRegular():
			gitDir, ok := strings.CutPrefix(readLine(dot), "gitdir: ")
			if !ok {
				return ""
			}
			if !filepath.IsAbs(gitDir) {
				gitDir = filepath.Join(dir, gitDir)
			}
			back := readLine(filepath.Join(gitDir, "gitdir"))
			if back == "" {
				return ""
			}
			if !filepath.IsAbs(back) {
				back = filepath.Join(gitDir, back)
			}
			if a, err := filepath.EvalSymlinks(back); err != nil {
				return ""
			} else if b, err := filepath.EvalSymlinks(dot); err != nil || !pathcmp.Same(a, b) {
				return ""
			}
			return filepath.Join(gitDir, "logs", "HEAD")
		default:
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// readLine is the first line of a small file git writes, "" on any error.
func readLine(path string) string {
	f, err := osfile.OpenRegular(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 8<<10))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimSpace(line)
}

// HeadCommit is a commit `git commit` made, as HEAD's reflog has it.
type HeadCommit struct {
	Hash string
	// Before is where HEAD was: the commit's parent, or, for an amend, the
	// commit it replaced. All zeros for a branch's first commit.
	Before string
	Amend  bool
	// At is the offset of its line in the log.
	At int64
}

// HeadCommits are the commits the log's lines between the offsets from and to
// say `git commit` made. Merges, rebases, cherry-picks, resets, checkouts and
// pulls are not among them.
func HeadCommits(log string, from, to int64) ([]HeadCommit, error) {
	if to-from > maxHeadLog {
		return nil, fmt.Errorf("HEAD moved too often (%d bytes of its log)", to-from)
	}
	f, err := osfile.OpenRegular(log)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, max(to-from, 0))
	if _, err := f.ReadAt(data, from); err != nil {
		return nil, err
	}
	var commits []HeadCommit
	for at := from; len(data) > 0; {
		line, rest, _ := bytes.Cut(data, []byte{'\n'})
		// <before> <after> <name> <email> <time> <zone>\t<what>: <subject>
		ids, what, ok := strings.Cut(string(line), "\t")
		f := strings.Fields(ids)
		what, _, _ = strings.Cut(what, ":")
		amend := what == "commit (amend)"
		if ok && len(f) > 2 && isObjectID(f[0]) && isObjectID(f[1]) && (amend || what == "commit" || what == "commit (initial)") {
			commits = append(commits, HeadCommit{Before: f[0], Hash: f[1], Amend: amend, At: at})
		}
		at += int64(len(data) - len(rest))
		data = rest
	}
	return commits, nil
}

// CommitInfo is what a commit says of itself besides its message.
type CommitInfo struct {
	Parents []string
	// Time is the committer's, unix seconds.
	Time int64
}

// CommitInfos reads the commits with these full hashes; ones the repository
// doesn't have are left out.
func (r *Repo) CommitInfos(ctx context.Context, hashes []string) (map[string]CommitInfo, error) {
	infos := make(map[string]CommitInfo, len(hashes))
	in, err := objectLines(hashes)
	if len(hashes) == 0 || err != nil {
		return infos, err
	}
	out, err := r.gitInput(ctx, in, "log", "--no-walk=unsorted", "--ignore-missing", "--stdin", "--format=%H %ct %P")
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		at, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("git log: unexpected line %q", line)
		}
		infos[f[0]] = CommitInfo{Parents: f[2:], Time: at}
	}
	return infos, nil
}

func objectLines(ids []string) ([]byte, error) {
	for _, id := range ids {
		if !isObjectID(id) {
			return nil, fmt.Errorf("invalid object id %q", id)
		}
	}
	return []byte(strings.Join(ids, "\n") + "\n"), nil
}

// ChangeIDs name what each commit changes: two commits have the same id when
// they make the same change to the same files between the same lines, wherever
// it is applied, as after a rebase or a cherry-pick (`git patch-id` with
// whitespace counted). Merges, empty commits and ones with a binary file have
// none, nor do those past maxBytes of diff in all.
func (r *Repo) ChangeIDs(ctx context.Context, hashes []string, maxBytes int) (map[string]string, error) {
	ids := map[string]string{}
	in, err := objectLines(hashes)
	if len(hashes) == 0 || err != nil {
		return ids, err
	}
	// Everything a user's configuration could change about the text is fixed.
	out, over, err := runIn(ctx, r.Root, in, r.untrusted(), maxBytes, "diff-tree", "--stdin", "-r", "--root", "-p", "-U3",
		"--diff-algorithm=myers", "--no-indent-heuristic", "--no-renames", "--no-color", "--no-ext-diff", "--no-textconv",
		"--src-prefix=a/", "--dst-prefix=b/", "--full-index")
	if err != nil && !over {
		return nil, err
	}
	var hash string
	sum, some, usable := sha256.New(), false, false
	end := func() {
		if hash != "" && some && usable {
			ids[hash] = hex.EncodeToString(sum.Sum(nil)[:16])
		}
	}
	for len(out) > 0 {
		line, rest, whole := bytes.Cut(out, []byte{'\n'})
		out = rest
		switch {
		case isObjectID(string(line)): // a diff's own lines all start with another character
			end()
			hash, some, usable = string(line), false, true
			sum.Reset()
			continue
		case !whole && over:
			usable = false
		case bytes.HasPrefix(line, []byte("Binary files ")):
			usable = false
		case bytes.HasPrefix(line, []byte("index ")):
			continue // the files' other lines may differ
		case bytes.HasPrefix(line, []byte("@@ ")):
			line = []byte("@@") // so may their numbers and the function named here
		}
		some = true
		sum.Write(line)
		sum.Write([]byte{'\n'})
	}
	if over {
		usable = false // the last one is cut off
	}
	end()
	return ids, nil
}
