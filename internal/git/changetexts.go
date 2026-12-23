package git

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"flint/internal/osfile"
)

const (
	// maxChangeText bounds one side of a file read by ChangeTexts.
	maxChangeText = 512 << 10
	// maxChangeTexts bounds all the text of one ChangeTexts.
	maxChangeTexts = 16 << 20
)

// Why ChangeTexts gives no text of a file (ChangeText.Unread).
const (
	unreadBinary = "binary"
	unreadLarge  = "too large to check"
	unreadMany   = "too large a change to check every file"
	unreadOther  = "not a regular file"
)

// ChangeText is a changed file's text at the merge base and in the work tree.
type ChangeText struct {
	New, Deleted bool
	// ModeChanged: executable or not, a link or a regular file.
	ModeChanged   bool
	Before, After string
	// Unread says why there is no text; "" when there is.
	Unread string
}

const (
	noMode   = "000000"
	fileMode = "100" // 100644 or 100755
)

// ChangeTexts reads the listed files of a DiffStat taken against mergeBase, by
// their Path. What is missing in the answer changed meanwhile. Whether a file
// is binary is decided from its bytes, not from .gitattributes, which the
// change may edit. Links are not followed.
func (r *Repo) ChangeTexts(ctx context.Context, mergeBase string, files []FileStat) (map[string]ChangeText, error) {
	return r.changeTexts(ctx, files, mergeBase)
}

// CommitTexts is ChangeTexts for the files of a CommitStat: their texts at
// mergeBase and in commit.
func (r *Repo) CommitTexts(ctx context.Context, mergeBase, commit string, files []FileStat) (map[string]ChangeText, error) {
	return r.changeTexts(ctx, files, mergeBase, commit)
}

// changeTexts compares the first commit of revs with the second, or with the
// work tree when there is none.
func (r *Repo) changeTexts(ctx context.Context, files []FileStat, revs ...string) (map[string]ChangeText, error) {
	for _, rev := range revs {
		if !objectName.MatchString(rev) {
			return nil, fmt.Errorf("invalid commit %q", rev)
		}
	}
	args := []string{"diff", "--raw", "-z", "-M", "--no-abbrev", "--no-ext-diff", "--no-textconv"}
	raw, err := r.git(ctx, append(append(args, revs...), "--")...)
	if err != nil {
		return nil, err
	}
	entries := parseRaw(raw)
	out := make(map[string]ChangeText, len(files))
	committed := len(revs) > 1
	blobs := map[string]string{}  // the old side of each path that has one to read
	latest := map[string]string{} // the new side, when it is a commit's
	for _, f := range files {
		e, tracked := entries[f.Path]
		switch {
		case f.Untracked:
			out[f.Path] = ChangeText{New: true}
			continue
		case !tracked:
			continue
		}
		t := ChangeText{New: e.oldMode == noMode, Deleted: e.newMode == noMode}
		t.ModeChanged = !t.New && !t.Deleted && e.oldMode != e.newMode
		if !t.New && !strings.HasPrefix(e.oldMode, fileMode) || !t.Deleted && !strings.HasPrefix(e.newMode, fileMode) {
			t.Unread = unreadOther
		} else {
			if !t.New {
				blobs[f.Path] = e.oldBlob
			}
			if committed && !t.Deleted {
				latest[f.Path] = e.newBlob
			}
		}
		out[f.Path] = t
	}
	sizes, err := r.blobSizes(ctx, blobs, latest)
	if err != nil {
		return nil, err
	}
	budget := maxChangeTexts
	var read []string
	for _, f := range files { // in order, so that the same files are read each time
		t, ok := out[f.Path]
		if !ok || t.Unread != "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		size, after := sizes[blobs[f.Path]], sizes[latest[f.Path]]
		switch {
		case max(size, after) > maxChangeText:
			t.Unread = unreadLarge
		case size+after > budget:
			t.Unread = unreadMany
		case !t.Deleted && !committed:
			t.After, t.Unread = r.workText(f.Path, budget-size)
		}
		if t.Unread == "" {
			budget -= size + after + len(t.After)
			if !t.New {
				read = append(read, blobs[f.Path])
			}
			if b, ok := latest[f.Path]; ok {
				read = append(read, b)
			}
		}
		out[f.Path] = t
	}
	texts, err := r.blobTexts(ctx, read)
	if err != nil {
		return nil, err
	}
	for p, t := range out {
		if t.Unread != "" {
			continue
		}
		if !t.New {
			t.Before = texts[blobs[p]]
		}
		if committed && !t.Deleted {
			t.After = texts[latest[p]]
		}
		if binaryText(t.Before) || committed && binaryText(t.After) {
			t = ChangeText{New: t.New, Deleted: t.Deleted, ModeChanged: t.ModeChanged, Unread: unreadBinary}
		}
		out[p] = t
	}
	return out, nil
}

func binaryText(s string) bool { return isBinary([]byte(s[:min(len(s), 8000)])) }

// workText reads at most limit bytes of a regular file of the work tree, and
// says why it did not.
func (r *Repo) workText(rel string, limit int) (text, unread string) {
	abs, info, err := r.workTreeFile(rel)
	if err != nil || info == nil {
		return "", unreadOther
	}
	if info.Size() > maxChangeText {
		return "", unreadLarge
	}
	f, err := osfile.OpenRegular(abs)
	if err != nil {
		return "", unreadOther
	}
	defer f.Close()
	limit = min(limit, maxChangeText)
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	switch {
	case err != nil:
		return "", unreadOther
	case len(b) > limit:
		return "", unreadMany
	case isBinary(b):
		return "", unreadBinary
	}
	return string(b), ""
}

type rawEntry struct{ oldMode, newMode, oldBlob, newBlob string }

// parseRaw reads `git diff --raw -z`: ":oldmode newmode oldblob newblob
// status\0path\0", with two paths for a rename.
func parseRaw(out []byte) map[string]rawEntry {
	entries := map[string]rawEntry{}
	fields := splitNUL(out)
	for i := 0; i+1 < len(fields); i++ {
		head := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(head) != 5 {
			continue
		}
		i++
		if (head[4][0] == 'R' || head[4][0] == 'C') && i+1 < len(fields) {
			i++
		}
		entries[fields[i]] = rawEntry{oldMode: head[0], newMode: head[1], oldBlob: head[2], newBlob: head[3]}
	}
	return entries
}

// blobSizes maps the blobs of paths to their sizes.
func (r *Repo) blobSizes(ctx context.Context, sides ...map[string]string) (map[string]int, error) {
	sizes := map[string]int{}
	var names []string
	for _, blobs := range sides {
		for _, b := range blobs {
			names = append(names, b)
		}
	}
	if len(names) == 0 {
		return sizes, nil
	}
	slices.Sort(names)
	out, err := r.gitInput(ctx, []byte(strings.Join(slices.Compact(names), "\n")+"\n"), "cat-file", "--batch-check=%(objectname) %(objectsize)")
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(string(out)) {
		name, size, _ := strings.Cut(strings.TrimSpace(line), " ")
		if sizes[name], err = strconv.Atoi(size); err != nil {
			return nil, fmt.Errorf("git cat-file: %s", strings.TrimSpace(line))
		}
	}
	return sizes, nil
}

// blobTexts reads blobs whose sizes the caller checked.
func (r *Repo) blobTexts(ctx context.Context, names []string) (map[string]string, error) {
	texts := map[string]string{}
	if len(names) == 0 {
		return texts, nil
	}
	names = slices.Compact(slices.Sorted(slices.Values(names)))
	out, err := r.gitInput(ctx, []byte(strings.Join(names, "\n")+"\n"), "cat-file", "--batch=%(objectname) %(objectsize)")
	if err != nil {
		return nil, err
	}
	for len(out) > 0 {
		head, rest, _ := bytes.Cut(out, []byte("\n"))
		name, size, _ := strings.Cut(string(head), " ")
		n, err := strconv.Atoi(size)
		if err != nil || n < 0 || n+1 > len(rest) {
			return nil, fmt.Errorf("git cat-file: %s", head)
		}
		texts[name], out = string(rest[:n]), rest[n+1:]
	}
	return texts, nil
}
