package search

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"flint/internal/fuzzy"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// Go to File (QuickOpen.tsx): a picker whose rows are the files FindFiles
// ranks for the query, the file's name with the matched letters in bold and
// its path after it; choosing one opens it.

// QuickOpen opens Go to File (nav.goToFile, ⌘P). A file index older than
// 15 s is refreshed in the background.
func (a *Area) QuickOpen() {
	if len(a.roots) > 0 && time.Since(a.filesLoaded) > quickOpenStale {
		a.refreshFiles()
	}
	placeholder := "Open a folder first"
	if len(a.roots) > 0 {
		placeholder = "Go to file… (" + groupThousands(a.fileCount) + " files)"
	}
	a.s.OpenPicker(shell.Picker{Placeholder: placeholder, Query: a.findFiles})
}

func (a *Area) findFiles(q string, reply func([]shell.PickItem)) {
	if len(a.roots) == 0 {
		reply(nil)
		return
	}
	roots := slices.Clone(a.roots)
	shell.Go(a.s, func() (fuzzy.Result, error) { return a.b.FindFiles(roots, q, quickOpenLimit) }, func(r fuzzy.Result, err error) {
		if err != nil {
			reply(nil)
			return
		}
		reply(a.pickItems(r.Matches, roots))
	})
}

// pickItems are the picker's rows for FindFiles' matches.
func (a *Area) pickItems(ms []fuzzy.Match, roots []string) []shell.PickItem {
	items := make([]shell.PickItem, 0, len(ms))
	for _, m := range ms {
		name, positions := nameAndPositions(m)
		path := matchPath(m, roots[0])
		items = append(items, shell.PickItem{Label: name, Positions: positions, Detail: m.Path,
			Run: func() { a.s.Bus.Publish(files.OpenFileRequest{Path: path}) }})
	}
	return items
}

// nameAndPositions is the file name of a match and the matched letters that
// fall in it (indices are code points of the whole path).
func nameAndPositions(m fuzzy.Match) (string, []int) {
	runes := []rune(m.Path)
	start := 0
	for i, r := range runes {
		if r == '/' {
			start = i + 1
		}
	}
	var pos []int
	for _, i := range m.Indices {
		if i >= start && i < len(runes) {
			pos = append(pos, i-start)
		}
	}
	return string(runes[start:]), pos
}

// matchPath is the absolute path of a match (lib/highlight.ts' matchPath):
// with several folders the path starts with the folder's label, Offset code
// points long.
func matchPath(m fuzzy.Match, fallbackRoot string) string {
	rel := m.Path
	if m.Offset > 0 {
		r := []rune(m.Path)
		rel = string(r[min(m.Offset, len(r)):])
	}
	root := m.Root
	if root == "" {
		root = fallbackRoot
	}
	return joinPath(root, rel)
}

// refreshFiles lists the folders' files again and counts them
// (workspace.refreshFiles): one listing at a time, further requests
// collapse into one re-run.
func (a *Area) refreshFiles() {
	if a.listing {
		a.relist = true
		return
	}
	roots := slices.Clone(a.roots)
	if len(roots) == 0 {
		return
	}
	a.listing, a.relist = true, false
	shell.Go(a.s, func() (int, error) {
		n := 0
		for _, r := range roots {
			c, err := a.b.IndexFiles(r)
			if err != nil {
				return 0, err
			}
			n += c
		}
		return n, nil
	}, func(n int, err error) {
		a.listing = false
		switch {
		case err != nil:
			a.s.Toast(err.Error(), shell.ToastError)
		case slices.Equal(roots, a.roots):
			a.fileCount, a.filesLoaded = n, time.Now()
		}
		if a.relist {
			a.refreshFiles()
		}
	})
}

// FileCount is the number of files the folders hold (for Go to File's hint).
func (a *Area) FileCount() int { return a.fileCount }

// groupThousands is toLocaleString for en-US ("12,345").
func groupThousands(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}
