// Package risk orders the files of a change by where a person is needed when
// they review an agent's work: changed lines no test ran, changes to an
// exported API, sensitive paths, and large changes come first; pure renames,
// formatting and generated code last.
//
// The rules are plain and deterministic, and each file says which one put it
// where it is. What a rule can't tell (coverage nobody measured, a file that
// was not read) is said, never taken as fine. The change is the agent's own
// writing, so nothing in it can make a file look harmless: a header or a name
// only counts as "generated" when it was there before the change.
package risk

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"flint/internal/coverage"
	"flint/internal/textdiff"
)

// Groups of files, in the order they are shown.
const (
	Look       = "look"       // a rule says a person should look
	Other      = "other"      // no rule marks it
	Mechanical = "mechanical" // nothing to decide
)

// Kinds of reasons to look, the most pressing first.
const (
	Untested  = "untested"
	API       = "api"
	Sensitive = "sensitive"
	Large     = "large"
)

var kinds = []string{Untested, API, Sensitive, Large}

// sections are the titles of File.Section by group, or kind of first reason.
var sections = map[string]string{
	Untested: "Not run by tests", API: "Changed API", Sensitive: "Sensitive", Large: "Large changes",
	Other: "Other changes", Mechanical: "Mechanical",
}

// What is known about the tests of a file's changed lines.
const (
	TestsNone     = "none"     // not code that tests cover
	TestsUnknown  = "unknown"  // not measured on exactly this text
	TestsPartial  = "partial"  // measured with only some tests
	TestsMeasured = "measured" // by every test that matters
)

const (
	// largeChange is how many changed lines make a file's change large.
	largeChange = 400
	// maxHunks bounds the hunks listed per file.
	maxHunks = 200
	// maxNames bounds the names and line ranges a reason spells out.
	maxNames = 3
)

// Change is one changed file.
type Change struct {
	Path string
	// OrigPath is where a rename came from, "" otherwise.
	OrigPath     string
	New, Deleted bool
	// Before and After are the whole texts, "" on the side that doesn't exist.
	Before, After string
	// Unread says why the texts are missing ("binary", "too large to check");
	// "" when they are there.
	Unread string
	// ModeChanged: the file became executable, a link, or stopped being one.
	ModeChanged bool
	// Tests and Marks are the coverage of exactly After.
	Tests string
	Marks []coverage.Mark
}

// Reason is one rule that applies to a file or hunk.
type Reason struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Hunk is one changed block. Lines are 1-based lines of the new text; Lines 0
// is a pure deletion before line From.
type Hunk struct {
	From    int      `json:"from"`
	Lines   int      `json:"lines"`
	Deleted int      `json:"deleted"`
	Reasons []Reason `json:"reasons"`
}

// Tests is how many changed lines of code the tests ran.
type Tests struct {
	State string `json:"state"`
	Lines int    `json:"lines"`
	Ran   int    `json:"ran"`
}

// File says where a changed file belongs and why.
type File struct {
	Path  string `json:"path"`
	Group string `json:"group"`
	// Section titles the files listed together: the group, or for Look the
	// first reason.
	Section string `json:"section"`
	// Reasons to look, the most pressing first (group Look only).
	Reasons []Reason `json:"reasons"`
	// Why says in a sentence why the file is where it is, in every group.
	Why   string `json:"why"`
	Tests Tests  `json:"tests"`
	// Hunks in the order to look at them, at most maxHunks.
	Hunks []Hunk `json:"hunks"`
}

// Order assesses the changed files and sorts them by where a person is needed.
// sensitive are the user's own globs (see Sensitivity).
func Order(ctx context.Context, changes []Change, sensitive []string) ([]File, error) {
	moved := movedNames(changes)
	out := make([]File, len(changes))
	untested := map[string]int{}
	for i, c := range changes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a := assessment{Change: c, moved: moved}
		out[i] = a.file(sensitive)
		untested[c.Path] = len(a.untested)
	}
	groups := []string{Look, Other, Mechanical}
	slices.SortStableFunc(out, func(a, b File) int {
		return cmp.Or(
			cmp.Compare(slices.Index(groups, a.Group), slices.Index(groups, b.Group)),
			cmp.Compare(rank(a.Reasons), rank(b.Reasons)),
			cmp.Compare(countKinds(b.Reasons), countKinds(a.Reasons)),
			cmp.Compare(untested[b.Path], untested[a.Path]),
			strings.Compare(a.Path, b.Path),
		)
	})
	return out, nil
}

func rank(reasons []Reason) int {
	if len(reasons) == 0 {
		return len(kinds)
	}
	return slices.Index(kinds, reasons[0].Kind)
}

func countKinds(reasons []Reason) int {
	n := 0
	for _, k := range kinds {
		if slices.ContainsFunc(reasons, func(r Reason) bool { return r.Kind == k }) {
			n++
		}
	}
	return n
}

// assessment collects what the rules say about one file.
type assessment struct {
	Change
	moved map[string]bool

	hunks    []textdiff.Hunk
	byHunk   [][]Reason
	reasons  []Reason
	notes    []string
	untested []int
}

func (a *assessment) add(kind, text string) {
	a.reasons = append(a.reasons, Reason{kind, text})
}

// at adds a reason to the hunks that touch lines [from, to] (1-based) of the
// new text, or of the old one.
func (a *assessment) at(old bool, from, to int, r Reason) {
	side := func(h textdiff.Hunk) (lo, hi int) {
		if old {
			return h.FromA, h.ToA
		}
		return h.FromB, h.ToB
	}
	first, _ := slices.BinarySearchFunc(a.hunks, from, func(h textdiff.Hunk, line int) int {
		_, hi := side(h)
		return cmp.Compare(hi, line)
	})
	for i := first; i < len(a.hunks); i++ {
		lo, hi := side(a.hunks[i])
		if lo >= to {
			return
		}
		if from <= hi && !slices.Contains(a.byHunk[i], r) {
			a.byHunk[i] = append(a.byHunk[i], r)
		}
	}
}

// hunkOf is the hunk that wrote a 1-based line of the new text, or -1.
func (a *assessment) hunkOf(line int) int {
	i, _ := slices.BinarySearchFunc(a.hunks, line, func(h textdiff.Hunk, line int) int { return cmp.Compare(h.ToB, line) })
	if i < len(a.hunks) && line > a.hunks[i].FromB {
		return i
	}
	return -1
}

func (a *assessment) file(sensitive []string) File {
	before, after := unixLines(a.Before), unixLines(a.After)
	if a.Unread == "" {
		a.hunks = textdiff.Compare(before, after)
		a.byHunk = make([][]Reason, len(a.hunks))
	}
	size := textdiff.Count(a.hunks)

	if what := Sensitivity(a.Path, sensitive); what != "" {
		a.add(Sensitive, "touches "+what)
	} else if what := Sensitivity(a.OrigPath, sensitive); what != "" {
		a.add(Sensitive, "moved out of "+what)
	}
	if a.ModeChanged {
		a.add(Sensitive, "its permissions or file type changed")
	}
	a.cutTests()

	mechanical := ""
	if a.Unread == "" && len(a.reasons) == 0 {
		mechanical = a.mechanical(before, after)
	}
	tests := Tests{State: TestsNone}
	if mechanical == "" {
		tests = a.tests()
		a.api()
		switch {
		case strings.HasPrefix(a.Unread, "too large"):
			a.add(Large, a.Unread)
		case a.Unread != "":
			a.notes = append(a.notes, a.Unread+", not checked")
		case size.Added+size.Deleted >= largeChange:
			a.add(Large, fmt.Sprintf("large change (%d lines)", size.Added+size.Deleted))
		}
	}

	f := File{Path: a.Path, Group: Look, Tests: tests, Reasons: []Reason{}, Hunks: a.ordered()}
	slices.SortStableFunc(a.reasons, func(x, y Reason) int {
		return cmp.Compare(slices.Index(kinds, x.Kind), slices.Index(kinds, y.Kind))
	})
	f.Reasons = append(f.Reasons, a.reasons...)
	switch {
	case mechanical != "":
		f.Group, a.notes = Mechanical, []string{mechanical}
	case len(a.reasons) == 0:
		f.Group = Other
		a.notes = append([]string{"no rule marks it"}, a.notes...)
	}
	f.Section = sections[f.Group]
	if len(f.Reasons) > 0 {
		f.Section = sections[f.Reasons[0].Kind]
	}
	var why []string
	for _, r := range f.Reasons {
		why = append(why, r.Text)
	}
	f.Why = strings.Join(append(why, a.notes...), "; ")
	return f
}

// mechanical says why nothing in the change needs a decision, "" when
// something may.
func (a *assessment) mechanical(before, after string) string {
	switch {
	case a.New || a.Deleted:
	case a.OrigPath != "" && a.Before == a.After:
		return "renamed, content unchanged"
	case generatedBefore(a.OrigOr(), before, after):
		return "generated code, as it was before this change"
	case before == after:
		return "only line endings changed"
	case formattingOnly(a.Path, before, after):
		return "only formatting changed"
	}
	if a.New && generatedPath(a.Path) {
		a.notes = append(a.notes, "named like generated code, but new in this change")
	}
	return ""
}

// tests adds the changed lines no test ran.
func (a *assessment) tests() Tests {
	t := Tests{State: cmp.Or(a.Tests, TestsNone)}
	if a.Deleted || t.State == TestsNone {
		return Tests{State: TestsNone}
	}
	if t.State == TestsUnknown {
		a.notes = append(a.notes, "test coverage not measured")
		return t
	}
	var none, part []int
	for _, m := range a.Marks {
		if a.hunkOf(m.Line) < 0 {
			continue
		}
		t.Lines++
		switch m.Status {
		case coverage.Covered:
			t.Ran++
		case coverage.Partial:
			part = append(part, m.Line)
		default:
			none = append(none, m.Line)
		}
	}
	switch {
	case t.Lines == t.Ran && t.Lines > 0:
		a.notes = append(a.notes, "tests ran every changed line")
	case t.Lines == 0:
		a.notes = append(a.notes, "no changed line has code to run")
	case t.State == TestsPartial:
		// Another test may run the rest: that is not known.
		a.notes = append(a.notes, fmt.Sprintf("some tests ran %d of %d changed lines, the rest is not measured", t.Ran, t.Lines))
	default:
		a.untested = append(none, part...)
		a.untestedLines("no test ran", none)
		a.untestedLines("tests ran only part of", part)
	}
	return t
}

func (a *assessment) untestedLines(what string, lines []int) {
	if len(lines) == 0 {
		return
	}
	a.add(Untested, what+" "+lineRanges(lines))
	for len(lines) > 0 {
		i, n := a.hunkOf(lines[0]), 1
		for n < len(lines) && lines[n] <= a.hunks[i].ToB {
			n++
		}
		a.byHunk[i] = append(a.byHunk[i], Reason{Untested, what + " " + lineRanges(lines[:n])})
		lines = lines[n:]
	}
}

// api adds the exported declarations that changed or are gone. New ones break
// nobody.
func (a *assessment) api() {
	if a.New {
		return
	}
	if apiFile(a.Path) {
		a.add(API, "describes an API")
		return
	}
	if a.Unread != "" || IsTest(a.OrigOr()) {
		return
	}
	before, ok := exports(a.OrigOr(), unixLines(a.Before))
	after, okAfter := exports(a.Path, unixLines(a.After))
	if !ok || !a.Deleted && !okAfter {
		a.notes = append(a.notes, "its exports could not be compared")
		return
	}
	now := map[string]decl{}
	for _, d := range after {
		now[d.name] = d
	}
	var changed, removed []string
	for _, d := range before {
		n, there := now[d.name]
		switch {
		case !there && a.moved[movedKey(a.Path, d)]:
		case !there:
			removed = append(removed, d.name)
			a.at(true, d.from, d.to, Reason{API, "removes exported " + d.name})
		case n.sig != d.sig:
			changed = append(changed, d.name)
			a.at(false, n.from, n.to, Reason{API, "changes exported " + d.name})
		}
	}
	if len(changed) > 0 {
		a.add(API, "changes exported "+names(changed))
	}
	if len(removed) > 0 {
		a.add(API, "removes exported "+names(removed))
	}
}

// ordered lists the hunks: those with reasons first, by kind, then by line.
func (a *assessment) ordered() []Hunk {
	out := make([]Hunk, len(a.hunks))
	for i, h := range a.hunks {
		out[i] = Hunk{From: h.FromB + 1, Lines: h.ToB - h.FromB, Deleted: h.ToA - h.FromA, Reasons: append([]Reason{}, a.byHunk[i]...)}
		slices.SortStableFunc(out[i].Reasons, func(x, y Reason) int {
			return cmp.Compare(slices.Index(kinds, x.Kind), slices.Index(kinds, y.Kind))
		})
	}
	slices.SortStableFunc(out, func(x, y Hunk) int {
		return cmp.Or(cmp.Compare(rank(x.Reasons), rank(y.Reasons)), cmp.Compare(x.From, y.From))
	})
	return out[:min(len(out), maxHunks)]
}

func unixLines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// names is "A, B, C and 2 more".
func names(list []string) string {
	if len(list) <= maxNames {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(list[:maxNames], ", "), len(list)-maxNames)
}

// lineRanges is "line 4" or "lines 3–5, 9" for sorted lines.
func lineRanges(lines []int) string {
	var ranges []string
	for i := 0; i < len(lines); {
		j := i
		for j+1 < len(lines) && lines[j+1] == lines[j]+1 {
			j++
		}
		if i == j {
			ranges = append(ranges, fmt.Sprint(lines[i]))
		} else {
			ranges = append(ranges, fmt.Sprintf("%d–%d", lines[i], lines[j]))
		}
		i = j + 1
	}
	if len(lines) == 1 {
		return "line " + ranges[0]
	}
	return "lines " + names(ranges)
}
