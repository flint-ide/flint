package diff

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"flint/internal/git"
	"flint/internal/workspace"
)

// The backend, as narrow as the views need it. Each method is one call the
// web UI makes through Wails; the comment names the Go function behind it
// (package main's API types, which nativeui may not import, so the host
// passes an adapter). Methods are called on a background goroutine, never
// the UI's.

// DiffSource gives a diff view its two texts.
type DiffSource interface {
	// FileAt returns an absolute path's content at rev ("HEAD", ":" for the
	// index, ":1"…":3" for conflict stages, a hash, "hash^") in the
	// repository containing dir: GitAPI.FileAt (api_git.go) →
	// git.Repo.FileAt.
	FileAt(dir, rev, path string) (git.Revision, error)
	// ReadFile reads a working-tree file: WorkspaceAPI.ReadFile
	// (api_workspace.go) → workspace.ReadFile.
	ReadFile(path string) (workspace.FileContent, error)
}

// HistorySource adds a file's log to DiffSource.
type HistorySource interface {
	DiffSource
	// FileHistory lists the commits touching a file (absolute path),
	// newest first, following renames, and the work-tree root their paths
	// are relative to: GitAPI.FileHistory (api_git.go, which returns them
	// as main.FileHistory{Root, Commits}) → git.Repo.FileHistory.
	FileHistory(path string, limit int) (root string, commits []git.FileCommit, err error)
}

// MergeSource is what the merge editor reads and writes.
type MergeSource interface {
	// Conflict loads a conflicted file (absolute path): its stages, the
	// working file and the sides' names: GitAPI.Conflict (api_merge.go) →
	// git.Repo.Conflict.
	Conflict(path string) (git.ConflictFile, error)
	// SaveMergeResult writes the result without staging it, refusing with
	// git.ErrChangedOnDisk unless overwrite when the file no longer holds
	// expected: GitAPI.SaveMergeResult (api_merge.go) → git.Repo.SaveResult.
	SaveMergeResult(path, content, expected string, overwrite bool) error
	// MarkResolved writes the result and stages it (git add), refusing with
	// git.ErrConflictMarkers unless allowMarkers and with
	// git.ErrChangedOnDisk unless overwrite: GitAPI.MarkResolved
	// (api_merge.go) → git.Repo.MarkResolved.
	MarkResolved(path, content, expected string, allowMarkers, overwrite bool) error
}

// Request says what a diff view compares; the fields of the web UI's
// DiffTab (frontend/src/store/editor.ts).
type Request struct {
	// RepoRoot is the work tree the revisions are read from.
	RepoRoot string
	// Path is the right side's file (absolute).
	Path string
	// BasePath is the left side's file (absolute); it differs from Path
	// for a rename. Empty means Path.
	BasePath string
	// BaseRev is the left side's revision; empty means HEAD.
	BaseRev string
	// Rev is the right side's revision; empty means the working tree.
	Rev string
	// BaseLabel and Label name the sides in the toolbar; empty means the
	// revision ("HEAD", the short hash, "Working tree").
	BaseLabel, Label string
}

// Working reports whether the right side is the working tree (it follows
// saves; DiffView.tsx refetches it on file changes).
func (r Request) Working() bool { return r.Rev == "" }

// Labels returns the toolbar's names for the two sides (DiffView.tsx).
func (r Request) Labels() (base, current string) {
	base, current = r.BaseLabel, r.Label
	if base == "" {
		base = r.BaseRev
		if base == "" {
			base = "HEAD"
		}
	}
	if current == "" {
		current = "Working tree"
		if r.Rev != "" {
			current = short(r.Rev)
		}
	}
	return base, current
}

// Rel returns Path relative to RepoRoot when it is inside it.
func (r Request) Rel() string {
	if rel, ok := strings.CutPrefix(r.Path, r.RepoRoot); ok && r.RepoRoot != "" && len(rel) > 1 && (rel[0] == '/' || rel[0] == filepath.Separator) {
		return rel[1:]
	}
	return r.Path
}

func short(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

// BinaryNote is shown instead of a diff of binary files.
const BinaryNote = "Binary file — contents not shown."

// Sides are the two texts of a diff, line breaks normalized, or a Note
// saying why there is no diff to show.
type Sides struct {
	Base, Current string
	Note          string
}

// Load reads both sides of r, as DiffView.tsx does: the base at BaseRev
// (HEAD by default), the right side at Rev or from the working tree, where
// a missing file reads as empty (deleted).
func Load(src DiffSource, r Request) (Sides, error) {
	baseRev := r.BaseRev
	if baseRev == "" {
		baseRev = "HEAD"
	}
	basePath := r.BasePath
	if basePath == "" {
		basePath = r.Path
	}
	base, err := src.FileAt(r.RepoRoot, baseRev, basePath)
	if err != nil {
		return Sides{}, err
	}
	var cur git.Revision
	if r.Rev != "" {
		if cur, err = src.FileAt(r.RepoRoot, r.Rev, r.Path); err != nil {
			return Sides{}, err
		}
	} else if f, err := src.ReadFile(r.Path); err == nil {
		cur = git.Revision{Exists: true, Content: f.Content, Binary: f.Binary || f.TooLarge}
	}
	if base.Binary || cur.Binary {
		return Sides{Note: BinaryNote}, nil
	}
	return Sides{Base: Normalize(base.Content), Current: Normalize(cur.Content)}, nil
}

// ChangedOnDisk reports whether a merge write was refused because the file
// changed since it was loaded (MergeView.tsx matches the message; Go keeps
// the error, so errors.Is works too).
func ChangedOnDisk(err error) bool {
	return err != nil && (errors.Is(err, git.ErrChangedOnDisk) || strings.Contains(err.Error(), "changed on disk"))
}

// HistoryLimit is how many commits the history view asks for (HistoryView.tsx LIMIT).
const HistoryLimit = 500

// CommitRequest is the diff of what commit c changed in its file, from its
// first parent (HistoryView.tsx revisionOf and its diff tab; gitHistory.ts
// openCommitDiff).
func CommitRequest(root string, c git.FileCommit) Request {
	base := c.OrigPath
	if base == "" {
		base = c.Path
	}
	h := c.Commit.Hash
	return Request{
		RepoRoot: root, Path: joinRoot(root, c.Path), BasePath: joinRoot(root, base),
		BaseRev: h + "^", Rev: h, BaseLabel: short(h) + "^", Label: short(h),
	}
}

// CompareWithCurrentRequest compares the file at hash (named pathAtCommit,
// repo-relative, then) with its working-tree version at currentPath
// (gitHistory.ts compareWithCurrent).
func CompareWithCurrentRequest(root, hash, pathAtCommit, currentPath string) Request {
	return Request{
		RepoRoot: root, Path: currentPath, BasePath: joinRoot(root, pathAtCommit),
		BaseRev: hash, BaseLabel: short(hash), Label: "Working tree",
	}
}

// joinRoot joins a repo-relative, slash-separated path to root (lib/blame.ts joinRoot).
func joinRoot(root, rel string) string {
	if root == "" {
		return rel
	}
	return strings.TrimRight(root, "/") + "/" + rel
}

// FormatDateTime is "YYYY-MM-DD HH:MM" in local time from unix seconds, ""
// for 0 (lib/blame.ts formatDateTime).
func FormatDateTime(unix int64) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).Local().Format("2006-01-02 15:04")
}

// CommitCount is the history toolbar's count ("12 commits", "500+ commits").
func CommitCount(n int) string {
	s := itoa(n)
	if n == HistoryLimit {
		s += "+"
	}
	if n == 1 {
		return "1 commit"
	}
	return s + " commits"
}

// KindLetter is the change-kind badge of a history row: "" for a
// modification, else the kind's first letter (HistoryView.tsx).
func KindLetter(kind string) string {
	if kind == "" || strings.EqualFold(kind, "modified") {
		return ""
	}
	return strings.ToUpper(kind[:1])
}

func itoa(n int) string { return strconv.Itoa(n) }
