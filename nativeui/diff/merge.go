package diff

import (
	"strings"

	"flint/nativeui/editor/buffer"
	"flint/nativeui/editor/syntax"
)

// Conflict blocks in a file as git writes them, and how the merge editor
// resolves them. Port of frontend/src/lib/mergeConflicts.ts (findConflicts,
// conflictText, resolvedLines, replaceConflict, conflictAt, nextConflict);
// the marker rules are internal/git/markers.go's. Lines are 0-based here
// (the TypeScript uses CodeMirror's 1-based line numbers).

// Conflict is one conflict block: the 0-based lines of its markers; Base
// is -1 without a base section.
type Conflict struct {
	Open, Base, Sep, Close int
}

// ConflictText holds the lines of each side of a conflict. Base is nil when
// the block has no base section.
type ConflictText struct {
	Current, Base, Incoming []string
}

// Resolution is how an action resolves a conflict.
type Resolution uint8

const (
	// AcceptCurrent keeps the current side (ours).
	AcceptCurrent Resolution = iota
	// AcceptIncoming keeps the incoming side (theirs).
	AcceptIncoming
	// AcceptBoth keeps current, then incoming.
	AcceptBoth
	// AcceptBothIncomingFirst keeps incoming, then current.
	AcceptBothIncomingFirst
)

const markerSize = 7

// MarkerKind classifies a line: '<' opens a conflict, '|' starts its base,
// '=' separates the sides, '>' closes it; 0 for an ordinary line. A marker
// is exactly seven of its character, alone or followed by a space and a
// label (never for '='), so a Markdown heading underline is not one.
func MarkerKind(line string) byte {
	line = strings.TrimRight(line, "\r\n")
	if len(line) < markerSize {
		return 0
	}
	c := line[0]
	if c != '<' && c != '|' && c != '=' && c != '>' {
		return 0
	}
	if line[:markerSize] != strings.Repeat(string(c), markerSize) {
		return 0
	}
	rest := line[markerSize:]
	if rest == "" || (c != '=' && rest[0] == ' ') {
		return c
	}
	return 0
}

// FindConflicts returns the complete conflict blocks of src, in order.
func FindConflicts(src syntax.Lines) []Conflict {
	var found []Conflict
	open, base, sep := -1, -1, -1
	for n := range src.LineCount() {
		switch MarkerKind(src.Line(n)) {
		case '<':
			open, base, sep = n, -1, -1
		case '|':
			if open >= 0 && sep < 0 && base < 0 {
				base = n
			}
		case '=':
			if open >= 0 && sep < 0 {
				sep = n
			}
		case '>':
			if sep >= 0 {
				found = append(found, Conflict{Open: open, Base: base, Sep: sep, Close: n})
				open, base, sep = -1, -1, -1
			}
		}
	}
	return found
}

func slice(src syntax.Lines, from, to int) []string {
	out := make([]string, 0, max(0, to-from))
	for n := from; n < to; n++ {
		out = append(out, src.Line(n))
	}
	return out
}

// Text returns the lines of each side of c.
func (c Conflict) Text(src syntax.Lines) ConflictText {
	end := c.Sep
	if c.Base >= 0 {
		end = c.Base
	}
	t := ConflictText{Current: slice(src, c.Open+1, end), Incoming: slice(src, c.Sep+1, c.Close)}
	if c.Base >= 0 {
		t.Base = slice(src, c.Base+1, c.Sep)
	}
	return t
}

// Resolved returns the lines a resolution keeps.
func (t ConflictText) Resolved(how Resolution) []string {
	switch how {
	case AcceptIncoming:
		return t.Incoming
	case AcceptBoth:
		return append(append([]string{}, t.Current...), t.Incoming...)
	case AcceptBothIncomingFirst:
		return append(append([]string{}, t.Incoming...), t.Current...)
	default:
		return t.Current
	}
}

// ReplaceEdit returns the edit replacing c (its marker lines included) by
// lines. An empty resolution removes the lines entirely, with one of their
// line breaks.
func (c Conflict) ReplaceEdit(src syntax.Lines, lines []string) buffer.Edit {
	from := buffer.Pos{Line: c.Open}
	if c.Close < src.LineCount()-1 {
		var sb strings.Builder
		for _, l := range lines {
			sb.WriteString(l)
			sb.WriteByte('\n')
		}
		return buffer.Edit{From: from, To: buffer.Pos{Line: c.Close + 1}, Text: sb.String()}
	}
	to := buffer.Pos{Line: c.Close, Col: len(src.Line(c.Close))}
	if len(lines) == 0 && c.Open > 0 {
		return buffer.Edit{From: buffer.Pos{Line: c.Open - 1, Col: len(src.Line(c.Open - 1))}, To: to}
	}
	return buffer.Edit{From: from, To: to, Text: strings.Join(lines, "\n")}
}

// ConflictAt returns the index of the conflict containing line, or -1.
func ConflictAt(cs []Conflict, line int) int {
	for i, c := range cs {
		if line >= c.Open && line <= c.Close {
			return i
		}
	}
	return -1
}

// NextConflict returns the next (dir 1) or previous (-1) conflict from line,
// wrapping around; -1 when there are none.
func NextConflict(cs []Conflict, line, dir int) int {
	if len(cs) == 0 {
		return -1
	}
	if dir >= 0 {
		for i, c := range cs {
			if c.Open > line {
				return i
			}
		}
		return 0
	}
	for i := len(cs) - 1; i >= 0; i-- {
		if cs[i].Close < line {
			return i
		}
	}
	return len(cs) - 1
}

// TargetConflict is the conflict the commands act on: the one at line, else
// the next one (MergeView.tsx resolveAtCursor); -1 when none is left.
func TargetConflict(cs []Conflict, line int) int {
	if i := ConflictAt(cs, line); i >= 0 {
		return i
	}
	return NextConflict(cs, line, 1)
}

// ConflictCount is the toolbar's position text (MergeView.tsx conflictCount).
func ConflictCount(total, index int) string {
	switch {
	case total == 0:
		return "No conflicts left"
	case index >= 0:
		return "Conflict " + itoa(index+1) + " of " + itoa(total)
	case total == 1:
		return "1 conflict"
	default:
		return itoa(total) + " conflicts"
	}
}

// MinimalChange returns the smallest single replacement turning a into b:
// bytes [from, to) of a become insert. ok is false when a == b. Port of
// minimalChange in frontend/src/lib/textDiff.ts, on bytes instead of UTF-16
// units, backed off to rune boundaries.
func MinimalChange(a, b string) (from, to int, insert string, ok bool) {
	if a == b {
		return 0, 0, "", false
	}
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	for start > 0 && !runeStart(a, start) {
		start--
	}
	endA, endB := len(a), len(b)
	for endA > start && endB > start && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	for endA < len(a) && !runeStart(a, endA) {
		endA++
		endB++
	}
	return start, endA, b[start:endB], true
}

func runeStart(s string, i int) bool { return i >= len(s) || s[i]&0xC0 != 0x80 }

// PosAt converts a byte offset of text (lines joined with "\n") to a
// buffer position.
func PosAt(text string, off int) buffer.Pos {
	off = min(max(off, 0), len(text))
	line := strings.Count(text[:off], "\n")
	col := off - (strings.LastIndexByte(text[:off], '\n') + 1)
	return buffer.Pos{Line: line, Col: col}
}

// MergeLines adapts a []string to syntax.Lines.
type MergeLines []string

// LineCount implements syntax.Lines.
func (l MergeLines) LineCount() int { return len(l) }

// Line implements syntax.Lines.
func (l MergeLines) Line(i int) string { return l[i] }
