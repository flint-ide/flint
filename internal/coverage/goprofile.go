package coverage

import (
	"bufio"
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

// block is one line of the profile: columns are 1-based bytes, the end exclusive.
type block struct {
	fromLine, fromCol, toLine, toCol int
	statements                       int
	ran                              bool
}

// LoadGo reads the profile at profile. dirOf maps an import path to its
// directory ("" when unknown); files outside root are left out.
func LoadGo(profile, root string, started time.Time, dirOf func(importPath string) string) (*Report, error) {
	f, err := os.Open(profile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	blocks, err := parse(io.LimitReader(f, maxProfile+1))
	if err != nil {
		return nil, err
	}
	files := make([]measured, 0, len(blocks))
	for name, list := range blocks {
		dir := dirOf(path.Dir(name))
		if dir == "" {
			continue
		}
		file := filepath.Join(dir, filepath.FromSlash(path.Base(name)))
		if !pathcmp.Within(root, file) {
			continue
		}
		m := measured{File: File{Path: file}, marks: func(content string) []Mark { return blockMarks(content, list) }}
		for _, b := range list {
			m.Statements += b.statements
			if b.ran {
				m.Covered += b.statements
			}
		}
		files = append(files, m)
	}
	return newReport(files, started), nil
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

// blockMarks turns blocks into line coverage. A block runs from its opening
// brace to its closing one, so the parts of a line that hold only braces or
// comments don't count: `if err != nil {` belongs to the block around it,
// not to the body that starts at its brace.
func blockMarks(content string, blocks []block) []Mark {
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
