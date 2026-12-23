package git

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
)

// Outgoing lists the commits a push of the local branch to remote would
// publish, oldest first: those that no branch of remote has, as far as the
// last fetch or push knows. Where nothing of remote is known yet, they are the
// ones beyond base ("": all). At most limit, the newest; more reports that
// there are others.
func (r *Repo) Outgoing(ctx context.Context, branch, remote, base string, limit int) (hashes []string, more bool, err error) {
	if !r.BranchExists(ctx, branch) {
		return nil, false, errors.New("no local branch " + branch)
	}
	if err := r.validRemote(ctx, remote); err != nil {
		return nil, false, err
	}
	args := []string{"rev-list", "--topo-order", "--max-count=" + strconv.Itoa(limit+1), HeadRef(branch), "--not"}
	known, err := r.git(ctx, "for-each-ref", "--count=1", "--format=%(refname)", "refs/remotes/"+remote+"/")
	if err != nil {
		return nil, false, err
	}
	// The branch's own upstream may be on another remote (a fork).
	up, err := r.git(ctx, "for-each-ref", "--format=%(upstream)", HeadRef(branch))
	if err != nil {
		return nil, false, err
	}
	upstream := strings.TrimSpace(string(up))
	if upstream != "" && r.exists(ctx, upstream) {
		args = append(args, upstream)
	}
	if len(known) > 0 {
		args = append(args, "--remotes="+remote)
	} else if base != "" && r.BranchExists(ctx, base) {
		args = append(args, HeadRef(base))
	}
	out, err := r.git(ctx, append(args, "--")...)
	if err != nil {
		return nil, false, err
	}
	hashes = strings.Fields(string(out))
	if len(hashes) > limit {
		hashes, more = hashes[:limit], true
	}
	for i, j := 0, len(hashes)-1; i < j; i, j = i+1, j-1 {
		hashes[i], hashes[j] = hashes[j], hashes[i]
	}
	return hashes, more, nil
}

func (r *Repo) exists(ctx context.Context, ref string) bool {
	_, err := r.git(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	return err == nil
}

// AddedLine is a line a commit adds.
type AddedLine struct {
	Commit string
	// Path is the file in the commit, slash-separated.
	Path string
	// Line is its number there, from 1.
	Line int
	Text string
	// Next is the line added right after it, "" for none.
	Next string
}

// AddedLines calls each with every line the commits with these full hashes
// add, in their order. A merge adds the lines none of its parents has. Lines
// of binary files are left out, and so is what lies beyond maxBytes of diff
// in all; over reports that.
func (r *Repo) AddedLines(ctx context.Context, hashes []string, maxBytes int, each func(AddedLine)) (over bool, err error) {
	in, err := objectLines(hashes)
	if len(hashes) == 0 || err != nil {
		return false, err
	}
	// Everything a user's configuration could change about the text is fixed.
	out, over, err := runIn(ctx, r.Root, in, r.untrusted(), maxBytes, "diff-tree", "--stdin", "-r", "--root", "--cc", "-U0",
		"--diff-algorithm=myers", "--no-indent-heuristic", "--find-renames", "--no-color", "--no-ext-diff", "--no-textconv",
		"--src-prefix=a/", "--dst-prefix=b/", "--full-index")
	if err != nil && !over {
		return false, err
	}
	readAdded(out, over, each)
	return over, nil
}

// readAdded reads diff-tree's patches. The counts of a hunk's header say
// where it ends: an added line may look like a header.
func readAdded(out []byte, cut bool, each func(AddedLine)) {
	var at, pending AddedLine
	have := false
	flush := func() {
		if have {
			each(pending)
		}
		have = false
	}
	olds, left := []int(nil), 0 // lines still to come: of each parent, of the result
	open := func() bool {
		for _, n := range olds {
			if n > 0 {
				return true
			}
		}
		return left > 0
	}
	for len(out) > 0 {
		line, rest, whole := bytes.Cut(out, []byte{'\n'})
		out = rest
		if !whole && cut {
			break // cut off by the bound
		}
		if open() && len(line) > 0 && line[0] != '\\' {
			n := len(olds)
			if len(line) < n {
				return // not a diff we can read
			}
			marks, text := line[:n], line[n:]
			gone := bytes.IndexByte(marks, '-') >= 0
			for i, m := range marks {
				if m == '-' || m == ' ' && !gone {
					olds[i]--
				}
			}
			if gone {
				continue
			}
			left--
			at.Line++
			if bytes.IndexByte(marks, ' ') >= 0 {
				flush() // a parent has it
				continue
			}
			now := at
			now.Text = strings.TrimSuffix(string(text), "\r")
			if have && pending.Line == now.Line-1 {
				pending.Next = now.Text
			}
			flush()
			pending, have = now, true
			continue
		}
		switch {
		case isObjectID(string(line)):
			flush()
			at = AddedLine{Commit: string(line)}
		case bytes.HasPrefix(line, []byte("diff ")):
			flush()
			at.Path = ""
		case bytes.HasPrefix(line, []byte("+++ ")):
			at.Path = diffPath(string(line[len("+++ "):]), "b/")
		case bytes.HasPrefix(line, []byte("@@")):
			flush()
			var first int
			olds, first, left = hunkCounts(string(line))
			at.Line = first - 1
		}
	}
	flush()
}

// hunkCounts reads "@@ -a,b +c,d @@", with one more @ and one more -a,b for
// each further parent: the lines of each parent, and the first line and the
// lines of the result.
func hunkCounts(line string) (olds []int, first, count int) {
	for _, f := range strings.Fields(strings.TrimLeft(line, "@")) {
		if f[0] != '-' && f[0] != '+' {
			break
		}
		start, n, some := strings.Cut(f[1:], ",")
		lines := 1
		if some {
			lines, _ = strconv.Atoi(n)
		}
		if f[0] == '-' {
			olds = append(olds, lines)
			continue
		}
		first, _ = strconv.Atoi(start)
		count = lines
		break
	}
	return olds, first, count
}
