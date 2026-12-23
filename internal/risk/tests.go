package risk

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"
)

// testSyntax is how a language names its tests and leaves them out.
type testSyntax struct {
	name *regexp.Regexp // the last group is the name
	skip *regexp.Regexp
}

var (
	goTests = testSyntax{
		name: regexp.MustCompile(`(?m)^func ((?:Test|Benchmark|Fuzz|Example)\w*)\(`),
		skip: regexp.MustCompile(`\.Skip(f|Now)?\(|^//go:build |testing\.Short\(\)`),
	}
	jsTests = testSyntax{
		name: regexp.MustCompile("\\b(?:it|test|describe)(?:\\.\\w+)*\\(\\s*(?:'([^'\\n]+)'|\"([^\"\\n]+)\"|`([^`\\n]+)`)"),
		skip: regexp.MustCompile(`\b(it|test|describe)(\.\w+)*\.(skip|skipIf|todo|only|fails|failing)\b|\b(xit|xtest|xdescribe|fit|fdescribe)\(|\bskip:`),
	}
	pyTests = testSyntax{
		name: regexp.MustCompile(`(?m)^\s*(?:async )?def (test_\w+)\(`),
		skip: regexp.MustCompile(`mark\.(skip|skipif|xfail)\b|pytest\.(skip|xfail|importorskip)\(|unittest\.skip|\.skipTest\(`),
	}
)

func syntaxOf(file string) (testSyntax, bool) {
	switch path.Ext(file) {
	case ".go":
		return goTests, true
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return jsTests, true
	case ".py":
		return pyTests, true
	}
	return testSyntax{}, false
}

// testNames maps the tests of a file to the 1-based line of each.
func testNames(file, text string) map[string]int {
	out := map[string]int{}
	syntax, ok := syntaxOf(file)
	if !ok {
		return out
	}
	line, at := 1, 0
	for _, m := range syntax.name.FindAllStringSubmatchIndex(text, -1) {
		line += strings.Count(text[at:m[0]], "\n")
		at = m[0]
		for g := len(m) - 2; g >= 2; g -= 2 {
			if m[g] >= 0 {
				out[text[m[g]:m[g+1]]] = line + strings.Count(text[at:m[g]], "\n")
				break
			}
		}
	}
	return out
}

func movedTest(file, name string) string { return "test\x00" + path.Ext(file) + "\x00" + name }

// OrigOr is where the file was before the change.
func (c Change) OrigOr() string { return cmp.Or(c.OrigPath, c.Path) }

// cutTests adds tests the change deletes or skips.
func (a *assessment) cutTests() {
	old := a.OrigOr()
	if !IsTest(old) && !IsTest(a.Path) {
		return
	}
	if IsTest(old) && !a.Deleted && !IsTest(a.Path) {
		a.add(Sensitive, "a test file no more: "+path.Base(old)+" was renamed")
		return
	}
	if a.Unread != "" {
		if a.Deleted {
			a.add(Sensitive, "deletes a test file")
		}
		return
	}
	before, after := unixLines(a.Before), unixLines(a.After)
	now := testNames(a.Path, after)
	was := testNames(old, before)
	var gone []string
	for name, line := range was {
		if _, there := now[name]; there || a.moved[movedTest(old, name)] {
			continue
		}
		gone = append(gone, name)
		a.at(true, line, line, Reason{Sensitive, "removes or renames test " + name})
	}
	slices.SortFunc(gone, func(x, y string) int { return was[x] - was[y] })
	switch {
	case a.Deleted && (len(gone) > 0 || len(was) == 0):
		a.add(Sensitive, "deletes a test file")
		return
	case len(gone) > 0:
		a.add(Sensitive, "removes or renames tests: "+names(gone))
	}
	a.skippedTests(before, after)
}

// skippedTests adds the lines that make the runner leave tests out, when a hunk
// has more of them than it replaces.
func (a *assessment) skippedTests(before, after string) {
	syntax, ok := syntaxOf(a.Path)
	if !ok {
		return
	}
	marks := func(text string, from, to int) (lines []int) {
		all := strings.Split(text, "\n")
		for i := from; i < min(to, len(all)); i++ {
			if syntax.skip.MatchString(all[i]) {
				lines = append(lines, i+1)
			}
		}
		return lines
	}
	var skips []int
	for i, h := range a.hunks {
		added := marks(after, h.FromB, h.ToB)
		if len(added) > len(marks(before, h.FromA, h.ToA)) {
			skips = append(skips, added...)
			a.byHunk[i] = append(a.byHunk[i], Reason{Sensitive, "skips or limits tests on " + lineRanges(added)})
		}
	}
	if len(skips) > 0 {
		a.add(Sensitive, "skips or limits tests on "+lineRanges(skips))
	}
}
