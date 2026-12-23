// Package coverage reads what a test run with coverage wrote (the profile of
// `go test -coverprofile`, or the LCOV file jest, vitest and coverage.py
// write) and says which lines of a file the tests ran. A report keeps the text
// of every file as the tests saw it, so the lines can still be found after the
// file was edited; a line changed since then has no coverage.
package coverage

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"time"

	"flint/internal/textdiff"
)

// Status of a line.
type Status string

const (
	Covered   Status = "covered"
	Uncovered Status = "uncovered"
	// Partial: some of the line's statements or branches ran and others did not.
	Partial Status = "partial"
)

// Mark is the coverage of one 1-based line. Lines without statements have none.
type Mark struct {
	Line   int    `json:"line"`
	Status Status `json:"status"`
}

// File sums up one file.
type File struct {
	Path string `json:"path"`
	// Statements in the file (LCOV: lines with code), and how many of them ran.
	Statements int `json:"statements"`
	Covered    int `json:"covered"`
}

// MaxContents bounds the source text a report holds in memory.
const MaxContents = 64 << 20

const (
	maxProfile = 64 << 20
	maxFile    = 2 << 20
)

type fileReport struct {
	content string
	marks   []Mark
}

// Report is the coverage of one test run.
type Report struct {
	files  []File
	byPath map[string]fileReport
	size   int
}

// Files lists the files with statements, the least covered first.
func (r *Report) Files() []File { return r.files }

// Size is how many bytes of source text the report holds.
func (r *Report) Size() int { return r.size }

// Has reports whether the run measured lines of path.
func (r *Report) Has(path string) bool {
	_, ok := r.byPath[resolve(path)]
	return ok
}

// Exact returns the coverage of path's lines when content is exactly the text
// the tests saw; ok is false for any other text and for a file the run did not
// measure.
func (r *Report) Exact(path, content string) (marks []Mark, ok bool) {
	f, ok := r.byPath[resolve(path)]
	if !ok || f.content != content {
		return nil, false
	}
	return f.marks, true
}

// measured is what a run said about one file; marks finds the lines in the
// text the tests saw.
type measured struct {
	File
	marks func(content string) []Mark
}

// newReport keeps files, those with any code. A file written after started,
// when the tests began, has totals but no lines: what the run says about its
// lines may not fit it.
func newReport(files []measured, started time.Time) *Report {
	r := &Report{files: []File{}, byPath: map[string]fileReport{}}
	for _, f := range files {
		if f.Statements == 0 {
			continue
		}
		r.files = append(r.files, f.File)
		content, ok := readUnchanged(f.Path, started)
		if !ok || r.size+len(content) > MaxContents {
			continue
		}
		r.size += len(content)
		r.byPath[resolve(f.Path)] = fileReport{content: content, marks: f.marks(content)}
	}
	slices.SortFunc(r.files, func(a, b File) int {
		// a.Covered/a.Statements against b's, without rounding.
		return cmp.Or(cmp.Compare(a.Covered*b.Statements, b.Covered*a.Statements), cmp.Compare(a.Path, b.Path))
	})
	return r
}

// resolve names a file the same whichever way it was reached: git and the
// workspace may differ in a symbolic link above it (/var on macOS).
func resolve(file string) string {
	if real, err := filepath.EvalSymlinks(file); err == nil {
		return real
	}
	return filepath.Clean(file)
}

func readUnchanged(file string, started time.Time) (string, bool) {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFile || info.ModTime().After(started) {
		return "", false
	}
	data, err := os.ReadFile(file)
	return string(data), err == nil
}

// Marks returns the coverage of path's lines in content, the file's current
// text: only lines unchanged since the tests ran have any.
func (r *Report) Marks(path, content string) []Mark {
	f, ok := r.byPath[resolve(path)]
	if !ok {
		return []Mark{}
	}
	hunks := textdiff.Lines(f.content, content)
	out := make([]Mark, 0, len(f.marks))
	next, shift := 0, 0
	for _, m := range f.marks {
		for next < len(hunks) && hunks[next].ToA <= m.Line-1 {
			shift = hunks[next].ToB - hunks[next].ToA
			next++
		}
		if next < len(hunks) && hunks[next].FromA <= m.Line-1 {
			continue // changed since
		}
		out = append(out, Mark{Line: m.Line + shift, Status: m.Status})
	}
	return out
}
