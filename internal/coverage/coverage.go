// Package coverage reads the profile `go test -coverprofile` writes and says
// which lines of a file the tests ran. A report keeps the text of every file
// as the tests saw it, so the lines can still be found after the file was
// edited; a line changed since then has no coverage.
package coverage

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"flint/internal/pathcmp"
	"flint/internal/textdiff"
)

// Status of a line.
type Status string

const (
	Covered   Status = "covered"
	Uncovered Status = "uncovered"
	// Partial: some of the line's statements ran and others did not.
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
	// Statements in the file, and how many of them ran.
	Statements int `json:"statements"`
	Covered    int `json:"covered"`
}

// Limits: a report must not hold a huge repository's sources in memory.
const (
	maxProfile  = 64 << 20
	maxFile     = 2 << 20
	maxContents = 64 << 20
)

// block is one line of the profile: columns are 1-based bytes, the end exclusive.
type block struct {
	fromLine, fromCol, toLine, toCol int
	statements                       int
	ran                              bool
}

type fileReport struct {
	content string
	marks   []Mark
}

// Report is the coverage of one test run.
type Report struct {
	files  []File
	byPath map[string]fileReport
}

// Files lists the files with statements, the least covered first.
func (r *Report) Files() []File { return r.files }

// Load reads the profile at profile. dirOf maps an import path to its
// directory ("" when unknown); files outside root are left out. A file
// written after started, when the tests began, has totals but no lines: the
// profile's positions may not fit it.
func Load(profile, root string, started time.Time, dirOf func(importPath string) string) (*Report, error) {
	f, err := os.Open(profile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	blocks, err := parse(io.LimitReader(f, maxProfile+1))
	if err != nil {
		return nil, err
	}
	r := &Report{files: []File{}, byPath: map[string]fileReport{}}
	contents := 0
	for name, list := range blocks {
		dir := dirOf(path.Dir(name))
		if dir == "" {
			continue
		}
		file := filepath.Join(dir, filepath.FromSlash(path.Base(name)))
		if !pathcmp.Within(root, file) {
			continue
		}
		sum := File{Path: file}
		for _, b := range list {
			sum.Statements += b.statements
			if b.ran {
				sum.Covered += b.statements
			}
		}
		if sum.Statements == 0 {
			continue
		}
		r.files = append(r.files, sum)
		content, ok := readUnchanged(file, started)
		if !ok || contents+len(content) > maxContents {
			continue
		}
		contents += len(content)
		r.byPath[resolve(file)] = fileReport{content: content, marks: lineMarks(content, list)}
	}
	slices.SortFunc(r.files, func(a, b File) int {
		// a.Covered/a.Statements against b's, without rounding.
		return cmp.Or(cmp.Compare(a.Covered*b.Statements, b.Covered*a.Statements), cmp.Compare(a.Path, b.Path))
	})
	return r, nil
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

var errProfile = errors.New("not a Go coverage profile")

// blockLine is "import/path/file.go:12.34,15.2 3 1".
var blockLine = regexp.MustCompile(`^(.+):(\d{1,9})\.(\d{1,9}),(\d{1,9})\.(\d{1,9}) (\d{1,9}) (\d+)$`)

// parse groups the blocks by file name (import path and base name). A block
// listed by several test binaries counts once, and ran if any of them ran it.
func parse(in io.Reader) (map[string][]block, error) {
	type key struct {
		name                             string
		fromLine, fromCol, toLine, toCol int
	}
	blocks := map[key]*block{}
	files := map[string][]*block{}
	scan := bufio.NewScanner(in)
	scan.Buffer(nil, 1<<20)
	size := 0
	for first := true; scan.Scan(); first = false {
		line := scan.Text()
		if size += len(line) + 1; size > maxProfile {
			return nil, fmt.Errorf("the coverage profile is over %d MiB", maxProfile>>20)
		}
		if first {
			if !strings.HasPrefix(line, "mode: ") {
				return nil, errProfile
			}
			continue
		}
		if line == "" {
			continue
		}
		m := blockLine.FindStringSubmatch(line)
		if m == nil {
			return nil, errProfile
		}
		var n [5]int
		for i := range n {
			n[i], _ = strconv.Atoi(m[i+2]) // at most nine digits
		}
		ran := strings.Trim(m[7], "0") != ""
		k := key{m[1], n[0], n[1], n[2], n[3]}
		if b := blocks[k]; b != nil {
			b.ran = b.ran || ran
			continue
		}
		b := &block{fromLine: n[0], fromCol: n[1], toLine: n[2], toCol: n[3], statements: n[4], ran: ran}
		blocks[k] = b
		files[k.name] = append(files[k.name], b)
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	out := make(map[string][]block, len(files))
	for name, list := range files {
		for _, b := range list {
			out[name] = append(out[name], *b)
		}
	}
	return out, nil
}

// lineMarks turns blocks into line coverage. A block runs from its opening
// brace to its closing one, so the parts of a line that hold only braces or
// comments don't count: `if err != nil {` belongs to the block around it,
// not to the body that starts at its brace.
func lineMarks(content string, blocks []block) []Mark {
	lines := textdiff.SplitLines(content)
	status := map[int]Status{}
	for _, b := range blocks {
		if b.statements == 0 {
			continue
		}
		s := Uncovered
		if b.ran {
			s = Covered
		}
		for n := max(b.fromLine, 1); n <= min(b.toLine, len(lines)); n++ {
			part := lines[n-1]
			if n == b.toLine {
				part = part[:min(max(b.toCol-1, 0), len(part))]
			}
			if n == b.fromLine {
				part = part[min(max(b.fromCol-1, 0), len(part)):]
			}
			if !hasCode(part) {
				continue
			}
			if have, ok := status[n]; ok && have != s {
				status[n] = Partial
			} else {
				status[n] = s
			}
		}
	}
	marks := make([]Mark, 0, len(status))
	for line, s := range status {
		marks = append(marks, Mark{Line: line, Status: s})
	}
	slices.SortFunc(marks, func(a, b Mark) int { return a.Line - b.Line })
	return marks
}

func hasCode(s string) bool {
	s = strings.TrimLeft(s, " \t{}()")
	return s != "" && !strings.HasPrefix(s, "//")
}
