// Package prtext writes the part of a pull request's description that says
// what Flint knows about an agent task (docs/design/pull-request-evidence.md):
// the acceptance criteria with the state of each, what the workflow's scripts
// and checks gave, what the tests ran, and the files to look at first.
//
// The text is published and most of its names come from the agent or its code.
// So there is one rule: Flint's own words are plain text, and everything else
// is quoted in a code span (quote), where GitHub makes no mention, link,
// reference, image or HTML of it and nothing can end the span early.
package prtext

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"flint/internal/risk"
	"flint/internal/testcheck"
)

// Bounds of the part. Lists count what they leave out.
const (
	maxText  = 200 // characters of a criterion, a claim or a path
	maxName  = 120 // characters of any other quoted name
	maxRows  = 20  // criteria, or scripts and checks
	maxFiles = 10  // files to look at first
	// maxPart bounds the whole part, in bytes. A description may have 65,536
	// characters, and the task's text takes at most 8,000 of them.
	maxPart = 24 << 10
)

// States of a criterion, as at a gate (docs/design/evidence.md).
const (
	Missing = "missing"
	Stale   = "stale"
	Claimed = "claimed"
	Checked = "checked"
)

// Kinds of what a criterion points at.
const (
	KindScript    = "script"
	KindTest      = "test"
	KindFile      = "file"
	KindCheck     = "check"
	KindQuery     = "query" // a check that asks a database
	KindAgentStep = "agent"
	KindGate      = "gate"
	KindUnknown   = "unknown" // nothing this run has
)

// Results of a script step or a check.
const (
	Passed    = "passed"    // on the code of the pull request
	Outdated  = "outdated"  // passed, but not known to be on this code
	Failed    = "failed"    // failed, or not as expected
	Continued = "continued" // failed, and a person let the run go on
	NotRun    = "notRun"
)

// Facts are what the part is written from. Texts are as they were recorded:
// writing redacts and quotes them.
type Facts struct {
	// Commit is the full hash of the commit that is pushed.
	Commit string
	// Run is the workflow run that took the task, nil when none did.
	Run *Run
	// Files are the changed files in risk.Order's order, Changed how many
	// there are in all. NoFiles: they could not be read.
	Files   []risk.File
	Changed int
	NoFiles bool
	// Folders are the local folders of the task: paths in quoted text are
	// written relative to them.
	Folders []string
}

// Run is what a workflow run recorded about the task.
type Run struct {
	Workflow string
	// Over: the run ended.
	Over bool
	// Criteria are the acceptance criteria; Cut counts those past the ones
	// a run follows.
	Criteria []Criterion
	Cut      int
	// Results are the script steps and checks in the task's repository, in
	// the workflow's order; Elsewhere counts those in the run's others.
	Results   []Result
	Elsewhere int
}

// Criterion is one acceptance criterion and what shows it.
type Criterion struct {
	Text, State string
	// Kind and Name are what the agent pointed at ("": nothing); Claim is
	// what it said instead, in its words.
	Kind, Name, Claim string
	// Repo is the run's repository Name is in, when it is another one.
	Repo string
	// Why says in Flint's words why a result is out of date ("the code changed
	// since").
	Why string
	// Without is what the named test does without the task's change
	// (testcheck.Fails, Passes or Broken), "" when nobody checked it on this
	// code.
	Without string
}

// Result is what one script step or check gave.
type Result struct {
	Title, State string
	// Kind is KindScript, KindCheck or KindQuery.
	Kind string
	// Why says in Flint's words why it is Outdated or NotRun ("": nothing to
	// add).
	Why string
	// TestsPassed, TestsFailed and TestsSkipped count what a script's output lists.
	TestsPassed, TestsFailed, TestsSkipped int
}

// heading starts the part.
const heading = "### What Flint recorded"

// Write returns the part, and its content in a few plain lines for the
// question Flint asks before it publishes.
func Write(f Facts) (text string, summary []string) {
	w := &writer{folders: slices.Clone(f.Folders)}
	// A folder inside another one goes first.
	slices.SortFunc(w.folders, func(a, b string) int { return len(b) - len(a) })
	short := f.Commit[:min(len(f.Commit), 12)]
	w.line(heading + "\n")
	w.line("Written by Flint, the IDE this task ran in, for commit " + short + " when the pull request was created. Later commits do not change it. " +
		"The text above is the task's own. " + w.quote("Text like this", maxName) + " is quoted from the task, the agent or the code; the rest is Flint's.\n")
	if f.Run != nil {
		w.criteria(*f.Run)
	}
	w.results(f.Run)
	w.tests(f)
	w.files(f)
	return strings.TrimSpace(w.b.String()), w.summary
}

type writer struct {
	b       strings.Builder
	folders []string
	summary []string
}

func (w *writer) line(s string) { w.b.WriteString(s + "\n") }

// rows writes the first limit of n rows, fewer when the part gets too long,
// and says how many more there are.
func (w *writer) rows(n, limit int, more string, row func(i int) string) {
	for i := range n {
		r := ""
		if i < limit {
			r = row(i)
		}
		if r == "" || w.b.Len()+len(r) > maxPart {
			w.line(fmt.Sprintf("- and %d more %s", n-i, more))
			break
		}
		w.line("- " + r)
	}
	w.line("")
}

var criterionStates = []struct{ state, label, count string }{
	{Missing, "Missing", "missing"},
	{Stale, "Out of date", "out of date"},
	{Claimed, "Claimed by the agent, not checked", "claimed by the agent"},
	{Checked, "Checked by Flint", "checked by Flint"},
}

func (w *writer) criteria(r Run) {
	if len(r.Criteria) == 0 {
		return
	}
	var list []Criterion
	var labels, counts []string
	results := false
	for _, s := range criterionStates {
		n := 0
		for _, c := range r.Criteria {
			if c.State == s.state {
				n++
				list, labels = append(list, c), append(labels, s.label)
			}
		}
		if n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", n, s.count))
			results = results || s.state == Stale || s.state == Checked
		}
	}
	w.summary = append(w.summary, "Acceptance criteria: "+strings.Join(counts, ", "))
	w.line("**Acceptance criteria:** " + strings.Join(counts, ", ") + "\n")
	w.rows(len(list), maxRows, "criteria", func(i int) string {
		return "**" + labels[i] + ":** " + w.quote(list[i].Text, maxText) + w.shownBy(list[i]) + without[list[i].Without]
	})
	if r.Cut > 0 {
		w.line(fmt.Sprintf("The task has %d more criteria, which the run did not follow.\n", r.Cut))
	}
	if results {
		w.line("Which result shows which criterion is the agent's choice. Flint checked the result, not that it fits.\n")
	}
}

// without are the words for Criterion.Without.
var without = map[string]string{
	testcheck.Fails:  " Without this change the test fails, as Flint checked.",
	testcheck.Passes: " The test also passes without this change, as Flint checked.",
	testcheck.Broken: " Without this change the test does not compile or load, as Flint checked.",
}

// shownBy is what follows a criterion's text.
func (w *writer) shownBy(c Criterion) string {
	if c.Kind == "" && c.Claim == "" {
		return ". No agent said what shows it."
	}
	at := w.what(c.Kind, c.Name)
	code, in := "this code", ""
	if c.Repo != "" {
		in = " in " + w.quote(c.Repo, maxName)
		code = "the code" + in
	}
	switch {
	case c.State == Checked && c.Kind == KindQuery:
		return ", by " + at + ". That is what the database holds, not what put it there."
	case c.State == Checked:
		return ", by " + at + " on " + code + "."
	case c.State == Stale:
		if c.Kind == KindFile {
			at += " of a script step"
		}
		return ". The agent points at " + at + ", which passed" + in + ", but " + w.since(c.Why) + "."
	case c.State == Claimed && c.Claim != "":
		return ". Its words: " + w.quote(c.Claim, maxText)
	case c.State == Claimed:
		return ". It points at " + at + ", where Flint checked nothing."
	case c.Kind == KindUnknown:
		return ". The agent points at " + at + ", which the run does not have."
	}
	return ". The agent points at " + at + ", which has no passing result."
}

func (w *writer) what(kind, name string) string {
	kinds := map[string]string{
		KindScript: "the script step ", KindTest: "the test ", KindFile: "the file ", KindCheck: "the check ",
		KindQuery: "the database check ", KindAgentStep: "the agent's step ", KindGate: "the approval ",
	}
	return kinds[kind] + w.quote(name, maxName)
}

// since is why a result that was good counts no more, after a "but".
func (w *writer) since(why string) string {
	return w.words(cmp.Or(why, "Flint cannot tell whether on this code"))
}

func (w *writer) results(r *Run) {
	const title = "**Script steps and checks:** "
	switch {
	case r == nil:
		w.line(title + "none, because no workflow run took this task.\n")
		w.summary = append(w.summary, "Script steps and checks: none")
		return
	case len(r.Results) == 0:
		w.line(title + "the workflow " + w.quote(r.Workflow, maxName) + " has none in this repository.\n")
		w.summary = append(w.summary, "Script steps and checks: none")
		return
	}
	passed := 0
	for _, s := range r.Results {
		if s.State == Passed {
			passed++
		}
	}
	count := fmt.Sprintf("%d of %d passed on this code", passed, len(r.Results))
	w.summary = append(w.summary, "Script steps and checks: "+count)
	over := ""
	if !r.Over {
		over = ". The run is not over"
	}
	w.line(title + count + ", in the workflow " + w.quote(r.Workflow, maxName) + over + ".\n")
	w.rows(len(r.Results), maxRows, "script steps and checks", func(i int) string { return w.result(r.Results[i]) })
	if r.Elsewhere > 0 {
		w.line(fmt.Sprintf("%d more ran in the run's other repositories.\n", r.Elsewhere))
	}
}

func (w *writer) result(s Result) string {
	check := s.Kind != KindScript
	ok, bad := "passed", "failed"
	if check {
		ok, bad = "as expected", "not as expected"
	}
	row := w.quote(s.Title, maxName) + ": "
	if check {
		row = "Check " + row
	}
	switch s.State {
	case Passed:
		row += ok + " on this code"
		if s.Kind == KindQuery {
			row = strings.TrimSuffix(row, " on this code") + ", which says what the database holds, not what put it there"
		}
	case Outdated:
		row += ok + ", but " + w.since(s.Why)
	case Continued:
		row += bad + ", and a person let the run go on"
	case Failed:
		row += bad
	default:
		row += "not run"
		if s.Why != "" {
			row += ": " + w.words(s.Why)
		}
	}
	var tests []string
	for _, t := range []struct {
		n    int
		what string
	}{{s.TestsPassed, "passed"}, {s.TestsFailed, "failed"}, {s.TestsSkipped, "skipped"}} {
		if t.n > 0 {
			tests = append(tests, fmt.Sprintf("%d %s", t.n, t.what))
		}
	}
	if len(tests) > 0 {
		row += ". Tests its output lists: " + strings.Join(tests, ", ")
	}
	return row + "."
}

// tests says how many changed lines the tests ran, and what nobody measured.
func (w *writer) tests(f Facts) {
	const title = "**Changed lines the tests ran:** "
	if f.NoFiles {
		w.line(title + "not known, because Flint could not read the changed files.\n")
		w.summary = append(w.summary, "Changed files: could not be read")
		return
	}
	var lines, ran, unknown, partial int
	for _, x := range f.Files {
		switch x.Tests.State {
		case risk.TestsMeasured:
			lines, ran = lines+x.Tests.Lines, ran+x.Tests.Ran
		case risk.TestsPartial:
			partial++
		case risk.TestsUnknown:
			unknown++
		}
	}
	unknown += f.Changed - len(f.Files)
	var say []string
	if lines > 0 {
		say = append(say, fmt.Sprintf("%d of %d", ran, lines))
	}
	if partial > 0 {
		say = append(say, files(partial)+" measured with only some of the tests")
	}
	if unknown > 0 {
		say = append(say, files(unknown)+" not measured")
	}
	if len(say) == 0 {
		say = append(say, "nothing to measure, no code that Flint knows tests for changed")
	}
	text := strings.Join(say, "; ")
	w.line(title + text + ".\n")
	w.summary = append(w.summary, "Changed lines the tests ran: "+text)
}

func files(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

func (w *writer) files(f Facts) {
	if f.NoFiles {
		return
	}
	var look []risk.File
	mechanical := 0
	for _, x := range f.Files {
		switch x.Group {
		case risk.Look:
			look = append(look, x)
		case risk.Mechanical:
			mechanical++
		}
	}
	count := fmt.Sprintf("%d of %s", len(look), files(f.Changed))
	w.summary = append(w.summary, "To look at first: "+count)
	w.line("**To look at first:** " + count + ", by fixed rules.\n")
	if len(look) > 0 {
		w.rows(len(look), maxFiles, "to look at", func(i int) string {
			reasons := make([]string, len(look[i].Reasons))
			for k, r := range look[i].Reasons {
				reasons[k] = w.reason(r.Text)
			}
			return w.quote(look[i].Path, maxText) + ": " + strings.Join(reasons, "; ")
		})
	}
	if mechanical > 0 {
		w.line(fmt.Sprintf("Only renamed, reformatted or generated: %s.\n", files(mechanical)))
	}
	if left := f.Changed - len(f.Files); left > 0 {
		w.line(fmt.Sprintf("Not looked at, because so many changed: %s.\n", files(left)))
	}
}

// Join puts part after the task's text. When the text leaves something open
// that would take the part in (a code fence, an HTML comment, <details>), the
// text is published as it was written, in a code block.
func Join(task, part string) string {
	if body := task + "\n\n---\n\n" + part; standsAlone(body, len(task)) {
		return body
	}
	fence := strings.Repeat("`", max(3, longestRun(task)+1))
	return fence + "text\n" + task + "\n" + fence + "\n\n---\n\n" + part
}

// longestRun is the length of the longest run of backticks in s.
func longestRun(s string) int {
	longest, n := 0, 0
	for _, c := range s {
		if c != '`' {
			n = 0
			continue
		}
		n++
		longest = max(longest, n)
	}
	return longest
}

// named are risk's reasons that end in names from the code.
var named = []string{"changes exported ", "removes exported ", "removes or renames tests: "}

// ownPath is risk's reason for a path of the user's settings.
var ownPath = regexp.MustCompile(`a path of your settings \(.*\)$`)

// reason is one of risk's reasons, with the names in it quoted.
func (w *writer) reason(s string) string {
	s = ownPath.ReplaceAllString(s, "a path the author marked as sensitive")
	i := slices.IndexFunc(named, func(p string) bool { return strings.HasPrefix(s, p) })
	if i < 0 {
		return w.words(s)
	}
	return named[i] + w.quote(s[len(named[i]):], maxName)
}

// flintWords are characters that no Markdown and no reference is made of.
var flintWords = regexp.MustCompile(`^[A-Za-z0-9 ,;'’–()-]+$`)

// words is text that is Flint's own, quoted all the same when it has more in
// it than words.
func (w *writer) words(s string) string {
	if flintWords.MatchString(s) {
		return s
	}
	return w.quote(s, maxText)
}
