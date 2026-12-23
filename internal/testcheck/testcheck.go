// Package testcheck asks whether a test notices the change it is meant for:
// it copies a task's work tree, puts the changed code in the copy back to
// where the task started while keeping its tests, runs the test there, and
// says whether it now fails (docs/design/test-check.md).
package testcheck

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"flint/internal/redact"
	"flint/internal/textsafe"
)

// The verdicts on one test.
const (
	// Fails: it passes with the change and fails without it.
	Fails = "fails"
	// Passes: it passes with the change and without it.
	Passes = "passes"
	// Broken: without the change its package or file does not compile or
	// load, so the test never ran: that says little about the test.
	Broken = "broken"
	// Unknown: Flint could not tell; Result.Why says why.
	Unknown = "unknown"
)

// Verdicts are all of them.
var Verdicts = []string{Fails, Passes, Broken, Unknown}

// Bounds of what a result keeps.
const (
	// MaxName and MaxWhy are in characters, MaxOutput in bytes.
	MaxName   = 300
	MaxWhy    = 300
	MaxOutput = 2 << 10
	// MaxBack is how many of the files put back a result names.
	MaxBack = 5
	// maxPath bounds a path, in characters.
	maxPath = 1000
)

// Result is what became of one test. It is written by Flint only.
type Result struct {
	// Test is the test's full name and File the file it is in, relative to
	// the work tree ("" when it was not found).
	Test string `json:"test"`
	File string `json:"file,omitempty"`
	// Verdict is one of Verdicts, and Why the reason of Unknown.
	Verdict string `json:"verdict"`
	Why     string `json:"why,omitempty"`
	// Output is how it failed, when it did, without credentials.
	Output string `json:"output,omitempty"`
	// Back names the first files that were put back, of BackCount.
	Back      []string `json:"back,omitempty"`
	BackCount int      `json:"backCount,omitempty"`
}

// Text is the verdict in words, the same wherever it is shown.
func (r Result) Text() string {
	switch r.Verdict {
	case Fails:
		return "Fails without the change"
	case Passes:
		return "Still passes without the change"
	case Broken:
		if path.Ext(r.File) == ".go" {
			return "Does not compile without the change"
		}
		return "Does not load without the change"
	}
	if r.Why == "" {
		return "Could not tell whether it fails without the change"
	}
	return "Could not tell whether it fails without the change: " + r.Why
}

func unknown(r Result, why string) Result {
	r.Verdict, r.Why = Unknown, line(redact.Secrets(why), MaxWhy)
	return r
}

// line is s on one line of at most n characters, nothing in it hidden.
func line(s string, n int) string {
	return cutRunes(strings.Join(strings.Fields(textsafe.Plain(s)), " "), n)
}

func shownName(s string) string { return line(s, MaxName) }
func shownPath(s string) string { return line(s, maxPath) }

// clean is a failure's output as a result keeps it: without credentials and
// the copy's own path, the start and the end of a long one (where the runners
// say what failed).
func clean(output, tree string) string {
	s := textsafe.Plain(redact.Secrets(output))
	s = strings.TrimSpace(strings.NewReplacer(tree+"/", "", tree, ".").Replace(s))
	if len(s) <= MaxOutput {
		return s
	}
	half := (MaxOutput - len("\n…\n")) / 2
	head, tail := s[:half], s[len(s)-half:]
	return strings.ToValidUTF8(head, "") + "\n…\n" + strings.ToValidUTF8(tail, "")
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// Shown is a result as the window and the command line show it.
type Shown struct {
	Test    string `json:"test"`
	File    string `json:"file"`
	Verdict string `json:"verdict"`
	// Text is the verdict in words, Detail what was taken out for it.
	Text   string `json:"text"`
	Detail string `json:"detail"`
	Output string `json:"output"`
	// Stale says why the result may no longer hold; "" while the code is the
	// one that was checked.
	Stale string `json:"stale"`
}

// Show words the result; stale is Shown.Stale.
func (r Result) Show(stale string) Shown {
	s := Shown{Test: r.Test, File: r.File, Verdict: r.Verdict, Text: r.Text(), Output: r.Output, Stale: stale}
	if r.BackCount > 0 {
		s.Detail = "In a copy of the worktree, back as before the task: " + strings.Join(r.Back, ", ")
		if more := r.BackCount - len(r.Back); more > 0 {
			s.Detail += fmt.Sprintf(" and %d more", more)
		}
	}
	return s
}

// Valid reports whether r is one Check could have made: a stored result is
// read back.
func (r Result) Valid() bool {
	is := func(s string, max int) bool { return line(s, max) == s }
	return slices.Contains(Verdicts, r.Verdict) && r.Test != "" && is(r.Test, MaxName) && is(r.File, maxPath) && is(r.Why, MaxWhy) &&
		len(r.Output) <= MaxOutput && textsafe.Plain(r.Output) == r.Output && len(r.Back) <= MaxBack && r.BackCount >= len(r.Back) &&
		!slices.ContainsFunc(r.Back, func(p string) bool { return !is(p, maxPath) })
}
