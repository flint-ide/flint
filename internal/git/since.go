package git

import (
	"context"
	"slices"
	"strings"

	"flint/internal/textdiff"
)

// What a work tree holds at a moment, kept in memory to say later what
// changed since (docs/design/limits-and-progress.md). Nothing is written to
// the repository for it.

const (
	// maxStateFiles is how many files may differ from the last commit; with
	// more, WorkState is ErrTooManyChanged.
	maxStateFiles = 2000
	// maxStateText bounds the texts one WorkState keeps, for the +/- of files
	// with uncommitted changes.
	maxStateText = 1 << 20
	// maxSinceCounted is how many changed files get their +/- counted: each
	// may take a git process.
	maxSinceCounted = 100
)

// WorkState is a work tree at a moment: its commit and the content of what
// differed from it.
type WorkState struct {
	Head string
	// ids is the identity (ContentIDs) of every file that differed from Head.
	ids map[string]string
	// texts are the contents of those files, as far as they were kept.
	texts map[string]string
}

// Same reports whether both hold the same commit and the same content.
func (s WorkState) Same(o WorkState) bool {
	if s.Head != o.Head || len(s.ids) != len(o.ids) {
		return false
	}
	for p, id := range s.ids {
		if id == "" || o.ids[p] != id {
			return false // "": a content Flint cannot tell is never the same
		}
	}
	return true
}

// WorkState reads the work tree as it is now. With texts it keeps the
// changed files' contents too, so ChangedSince can count lines.
func (r *Repo) WorkState(ctx context.Context, texts bool) (WorkState, error) {
	head, err := r.Resolve(ctx, "HEAD")
	if err != nil {
		return WorkState{}, err
	}
	paths, err := r.changedFrom(ctx, head, maxStateFiles)
	if err != nil {
		return WorkState{}, err
	}
	s := WorkState{Head: head}
	if s.ids, err = r.ContentIDs(ctx, paths); err != nil {
		return WorkState{}, err
	}
	if !texts {
		return s, nil
	}
	s.texts = map[string]string{}
	left := maxStateText
	for _, p := range paths {
		if !strings.HasPrefix(s.ids[p], "blob:") {
			continue
		}
		if text, unread := r.workText(p, left); unread == "" {
			s.texts[p] = text
			left -= len(text)
		}
	}
	return s, nil
}

// SinceStat is one file ChangedSince lists; Counted is false when Flint does
// not know how many lines (a binary or large file, too many files).
type SinceStat struct {
	Path           string
	Added, Deleted int
	Counted        bool
}

// ChangedSince lists the files whose content is not what it was in s,
// committed meanwhile or not, sorted by path.
func (r *Repo) ChangedSince(ctx context.Context, s WorkState) ([]SinceStat, error) {
	if !objectName.MatchString(s.Head) {
		return nil, nil
	}
	now, err := r.changedFrom(ctx, s.Head, maxStateFiles)
	if err != nil {
		return nil, err
	}
	paths := slices.Clone(now)
	for p := range s.ids {
		paths = append(paths, p) // it may be as in s.Head again
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	ids, err := r.ContentIDs(ctx, paths)
	if err != nil {
		return nil, err
	}
	var out []SinceStat
	for _, p := range paths {
		was, differed := s.ids[p]
		if differed && was == ids[p] {
			continue
		}
		st := SinceStat{Path: p}
		if len(out) < maxSinceCounted {
			if old, ok := r.textIn(ctx, s, p); ok {
				if cur, ok := r.textNow(p, ids[p]); ok {
					n := textdiff.Count(textdiff.Lines(old, cur))
					st.Added, st.Deleted, st.Counted = n.Added, n.Deleted, true
				}
			}
		}
		out = append(out, st)
	}
	return out, nil
}

// textIn is the text p had in s; ok is false when it is not known.
func (r *Repo) textIn(ctx context.Context, s WorkState, p string) (string, bool) {
	if id, differed := s.ids[p]; differed {
		text, kept := s.texts[p]
		return text, kept || id == DeletedID
	}
	b, ok := r.Object(ctx, s.Head+":"+p)
	if !ok {
		return "", true // not in the commit: it is new
	}
	if len(b) > maxChangeText || isBinary(b) {
		return "", false
	}
	return string(b), true
}

// textNow is the text of p in the work tree, where its identity is id.
func (r *Repo) textNow(p, id string) (string, bool) {
	if id == DeletedID {
		return "", true
	}
	text, unread := r.workText(p, maxChangeText)
	return text, unread == ""
}
