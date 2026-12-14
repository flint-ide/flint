package search

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"flint/internal/search"
)

// FileKey and MatchKey name a file and a line of the results for the
// replace ticks (lib/replaceTargets.ts' fileKey and matchKey).
func FileKey(m search.Match) string  { return m.Root + "/" + m.Path }
func MatchKey(m search.Match) string { return FileKey(m) + ":" + strconv.Itoa(m.Line) }

// row is a line of the results: a file (with its match count) or a match
// under it (SearchPanel.tsx' groupRows).
type row struct {
	file  bool
	path  string // the file's absolute path
	key   string // FileKey of the file's matches
	count int
	match int // index into Area.matches, for a match row
}

// groupRows groups matches by file, in the order files first appear;
// a collapsed file shows no match rows. Files are keyed by absolute path
// (folders may share a relative one).
func groupRows(matches []search.Match, collapsed map[string]bool) []row {
	byFile := map[string][]int{}
	var order []string
	for i, m := range matches {
		abs := joinPath(m.Root, m.Path)
		if _, ok := byFile[abs]; !ok {
			order = append(order, abs)
		}
		byFile[abs] = append(byFile[abs], i)
	}
	rows := make([]row, 0, len(order)+len(matches))
	for _, abs := range order {
		list := byFile[abs]
		rows = append(rows, row{file: true, path: abs, key: FileKey(matches[list[0]]), count: len(list)})
		if !collapsed[abs] {
			for _, i := range list {
				rows = append(rows, row{match: i})
			}
		}
	}
	return rows
}

// visibleRows are the rows shown (rebuilt when the matches or the folding
// changed).
func (a *Area) visibleRows() []row {
	if a.rowsDirty {
		a.rows = groupRows(a.matches, a.collapsed)
		a.rowsDirty = false
	}
	return a.rows
}

// replaceTargets groups the ticked matches by file, leaving out files with
// unsaved edits (dirty holds absolute paths); count is the replacements the
// targets hold (lib/replaceTargets.ts).
func replaceTargets(matches []search.Match, excluded, dirty map[string]bool) (targets []search.ReplaceTarget, skippedDirty []string, count int) {
	index := map[string]int{}
	skipped := map[string]bool{}
	for _, m := range matches {
		file := FileKey(m)
		if excluded[file] || excluded[MatchKey(m)] || len(m.Replacements) == 0 {
			continue
		}
		if dirty[filepath.Clean(joinPath(m.Root, m.Path))] {
			if !skipped[file] {
				skipped[file] = true
				skippedDirty = append(skippedDirty, file)
			}
			continue
		}
		i, ok := index[file]
		if !ok {
			i = len(targets)
			index[file] = i
			targets = append(targets, search.ReplaceTarget{Root: m.Root, Path: m.Path})
		}
		if !slices.Contains(targets[i].Lines, m.Line) {
			targets[i].Lines = append(targets[i].Lines, m.Line)
		}
		count += len(m.Replacements)
	}
	return targets, skippedDirty, count
}

// spanKind is how a piece of a matched line is drawn.
type spanKind uint8

const (
	spanPlain spanKind = iota
	spanMark           // a match (<mark>)
	spanDel            // a match being replaced (<del>)
	spanIns            // what it becomes (<ins>)
)

type span struct {
	text string
	kind spanKind
}

// matchSpans splits a matched line into pieces: the text, trimmed of its
// leading indentation, with each range marked; when replacing, each range
// struck out and followed by what it becomes (SearchPanel.tsx' MatchText).
// Ranges are in UTF-16 code units, as the backend sends them.
func matchSpans(m search.Match, replacing bool) []span {
	u := utf16.Encode([]rune(m.Text))
	str := func(a, b int) string {
		a, b = min(max(a, 0), len(u)), min(max(b, 0), len(u))
		if a >= b {
			return ""
		}
		return string(utf16.Decode(u[a:b]))
	}
	trimmed := strings.TrimLeftFunc(m.Text, unicode.IsSpace)
	pos := len(u) - len(utf16.Encode([]rune(trimmed)))
	var out []span
	add := func(t string, k spanKind) {
		if t != "" {
			out = append(out, span{t, k})
		}
	}
	for i, r := range m.Ranges {
		start := max(r.Start, pos)
		if start > pos {
			add(str(pos, start), spanPlain)
		}
		if replacing && i < len(m.Replacements) {
			add(str(start, r.End), spanDel)
			if m.Replacements[i] != "" {
				add(m.Replacements[i], spanIns)
			}
		} else {
			add(str(start, r.End), spanMark)
		}
		pos = max(pos, r.End)
	}
	add(str(pos, len(u)), spanPlain)
	return out
}

// dirOf is the folder part of a slash path ("" for none).
func dirOf(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return ""
}
