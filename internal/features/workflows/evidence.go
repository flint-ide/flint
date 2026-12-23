package workflows

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"flint/internal/agenttask"
	"flint/internal/cli"
	"flint/internal/preview"
	"flint/internal/testcheck"
	"flint/internal/testrun"
	"flint/internal/textsafe"
)

// Evidence (docs/design/evidence.md): what the agents of a run point at for
// each acceptance criterion, and what Flint makes of it at a gate. What an
// agent writes only chooses which of Flint's records a row looks at; the
// row's state is computed from those records and the code as it is now, so
// no text an agent writes makes a claim look checked.

// The kinds of evidence: a script step, a file one leaves, a test one runs, a
// check a gate declares, the agent's word.
const (
	evidenceStep  = "step"
	evidenceTest  = "test"
	evidenceFile  = "file"
	evidenceCheck = "check"
	evidenceClaim = "claim"
)

var evidenceKinds = []string{evidenceStep, evidenceFile, evidenceTest, evidenceCheck, evidenceClaim}

// The states of a criterion at a gate, the first to look at first.
const (
	EvidenceMissing = "missing"
	EvidenceStale   = "stale"
	EvidenceClaimed = "claimed"
	EvidenceChecked = "checked"
)

var evidenceStates = []string{EvidenceMissing, EvidenceStale, EvidenceClaimed, EvidenceChecked}

// maxEvidence bounds the text of one piece of evidence, in characters.
const maxEvidence = 300

// Evidence is what an agent step said about one criterion.
type Evidence struct {
	// Criterion is its number in Run.Criteria, from 1.
	Criterion int    `json:"criterion"`
	Kind      string `json:"kind"`
	// Text is the step's id, the file's path, the test's name, the check's id
	// or the claim.
	Text string `json:"text"`
	// TestCheck is Flint's own check of a named test (testcheck.go). No
	// answer of an agent sets it; a new report of the step starts without.
	TestCheck *TestCheck `json:"testCheck,omitempty"`
}

// evidenceLine is a line of the block above the result line, without the
// bullets and marks an agent may put around it.
var evidenceLine = regexp.MustCompile(`(?i)^EVIDENCE\s+#?(\d{1,3})\s*:[*\s]*(.*)$`)

// parseEvidence reads the lines "EVIDENCE <n>: …" directly above the result
// line of output (ParseResult's), for criteria 1 to n: the last one of a
// number counts. Any other text ends the block, so a line quoted earlier in
// the answer or printed by a tool is not read.
func parseEvidence(output string, n int) []Evidence {
	if n == 0 {
		return nil
	}
	lines := outputLinesOf(output)
	at, _ := resultAt(lines)
	var out []Evidence
	for i := at - 1; i >= 0; i-- {
		line := strings.Trim(lines[i], "*` \t")
		if line == "" {
			continue
		}
		m := evidenceLine.FindStringSubmatch(strings.TrimLeft(line, "-+*` \t"))
		if m == nil {
			break
		}
		c, _ := strconv.Atoi(m[1])
		ev, ok := readEvidence(m[2])
		if !ok || c < 1 || c > n || slices.ContainsFunc(out, func(e Evidence) bool { return e.Criterion == c }) {
			continue
		}
		ev.Criterion = c
		out = append(out, ev)
	}
	slices.SortFunc(out, func(a, b Evidence) int { return cmp.Compare(a.Criterion, b.Criterion) })
	return out
}

// readEvidence reads what stands after the number. A line that does not
// start with one of the words is a claim.
func readEvidence(s string) (Evidence, bool) {
	s = cli.Cut(oneLine(textsafe.Plain(s)), maxEvidence)
	word, rest, _ := strings.Cut(s, " ")
	switch kind := strings.ToLower(strings.TrimSuffix(word, ":")); kind {
	case evidenceStep, evidenceFile, evidenceTest, evidenceCheck:
		if rest = strings.Trim(rest, "\"'*` "); rest != "" {
			return Evidence{Kind: kind, Text: rest}, true
		}
	case evidenceClaim:
		s = strings.TrimSpace(rest)
	}
	return Evidence{Kind: evidenceClaim, Text: s}, s != ""
}

// ---- asking for it ----

// lastGate is the index of the run's last gate, -1 when it has none.
func (r Run) lastGate() int {
	for i := len(r.Steps) - 1; i >= 0; i-- {
		if r.Steps[i].Kind == KindGate {
			return i
		}
	}
	return -1
}

// asksEvidence reports whether step m is asked for evidence: an agent step
// of a run with criteria, before a gate that shows it.
func (r Run) asksEvidence(m int) bool {
	return len(r.Criteria) > 0 && m >= 0 && m < r.lastGate() && r.Steps[m].Kind == KindAgent
}

// evidenceReminder is added to the messages that ask a chat to end its step
// properly (nudgeText, continueMessage).
func evidenceReminder(r Run, m int) string {
	if !r.asksEvidence(m) {
		return ""
	}
	return " Directly above that line, write your EVIDENCE lines, one for each acceptance criterion you worked on."
}

// criteriaBlock tells the agent of step m the criteria, what can be evidence
// and how to report it; "" when the step is not asked.
func criteriaBlock(r Run, m int) string {
	if !r.asksEvidence(m) {
		return ""
	}
	var b strings.Builder
	b.WriteString(promptCriteria + "\n")
	b.WriteString("A person approves this work against these criteria:\n")
	for i, c := range r.Criteria {
		fmt.Fprintf(&b, "%d. %s\n", i+1, textsafe.FenceSafe(c))
	}
	b.WriteString("For each criterion you worked on in this step, write one line directly above the RESULT line, with no other text in between, that says what shows it is met:\n")
	var scripts, files, checks []string
	for i, s := range r.Steps[:r.lastGate()+1] {
		if s.Kind == KindScript {
			scripts = append(scripts, s.ID)
			files = append(files, s.Artifacts...)
		}
		for _, c := range s.Checks {
			if i > m {
				checks = append(checks, "  - "+c.ID+": "+c.String())
			}
		}
	}
	if len(scripts) > 0 {
		b.WriteString("- \"EVIDENCE <number>: step <id>\" names a script step of this workflow that fails when the criterion is not met. It may run after your step. The script steps: " + strings.Join(scripts, ", ") + "\n")
	}
	if len(files) > 0 {
		b.WriteString("- \"EVIDENCE <number>: file <path>\" names a file such a step writes that shows it. The files: " + textsafe.FenceSafe(strings.Join(files, ", ")) + "\n")
	}
	if len(scripts) > 0 {
		b.WriteString("- \"EVIDENCE <number>: test <name>\" names one test that shows it, by its full name, such as TestLimit/over or limits > over 100. Only when such a step prints the name of each test it runs, as go test -v does; else name the step.\n")
	}
	if len(checks) > 0 {
		b.WriteString("- \"EVIDENCE <number>: check <id>\" names a check Flint makes when the work waits for approval. You cannot add or change one. The checks:\n" + textsafe.FenceSafe(strings.Join(checks, "\n")) + "\n")
	}
	b.WriteString("- \"EVIDENCE <number>: claim <one line>\" is anything else, in your own words. It is shown to the person as your claim, not as proof.\n")
	if len(scripts)+len(checks) > 0 {
		b.WriteString("Flint checks these itself. Name one only when it really shows the criterion, else write a claim. ")
	}
	b.WriteString("Leave out the criteria you did not work on.\n")
	return b.String()
}

// ---- what it is worth ----

// GateEvidence is one criterion at a gate.
type GateEvidence struct {
	// Criterion is its number, from 1, and Text what it says.
	Criterion int    `json:"criterion"`
	Text      string `json:"text"`
	// State is missing, stale (out of date), claimed or checked, and Detail
	// why, in Flint's words.
	State  string `json:"state"`
	Detail string `json:"detail"`
	// Claim is what the agent said, in its words ("" when it named something
	// Flint has a record of), and By the title of the step that reported ("": none).
	Claim string `json:"claim"`
	By    string `json:"by"`
	// Index is the step the evidence is in (-1: none), Path the file.
	Index int    `json:"index"`
	Step  string `json:"step"`
	Path  string `json:"path"`
	// Image: Path is an image Flint keeps a copy of (API.ArtifactImage).
	Image bool `json:"image"`
	// Check is the id of the check it names, Answer the start of what that
	// check got.
	Check  string `json:"check"`
	Answer string `json:"answer"`
	// Task is the agent task whose changes to read instead.
	Task string `json:"task"`
	// Test is the test it names, "" for other evidence. The user can ask Flint
	// whether it fails without the change (API.CheckTest): Testing says that
	// Flint is finding out, TestCheck what the last check gave (nil: none).
	// It is a fact beside the state, never a part of it.
	Test      string           `json:"test"`
	Testing   bool             `json:"testing"`
	TestCheck *testcheck.Shown `json:"testCheck"`
}

// sources is what the rows of a gate are judged by, besides the run.
type sources struct {
	// making: the gate's checks are being made now.
	making bool
	// testing is the criterion whose test is being checked now, 0: none.
	testing int
	// code reads the code of step m's worktree against a commit.
	code func(m int, base string) (codeRead, error)
	// tests reads the tests in the output of script step m.
	tests func(m int) testsRead
}

// evidenceRows is every criterion of a run that waits at a gate, those that
// need the person first.
func evidenceRows(r Run, src sources) []GateEvidence {
	out := make([]GateEvidence, 0, len(r.Criteria))
	for i, text := range r.Criteria {
		g := GateEvidence{Criterion: i + 1, Text: text, Index: -1, Task: r.Task}
		by, ev, ok := r.reported(i + 1)
		if !ok {
			g.State, g.Detail = EvidenceMissing, "No step said what shows this."
			out = append(out, g)
			continue
		}
		g.By = cli.Cut(r.title(by), gateName)
		if ev.Kind == evidenceClaim {
			g.State, g.Claim, g.Detail = EvidenceClaimed, ev.Text, "Flint checked nothing."
			g.show(r, by)
		} else {
			g.judge(r, ev, src)
			g.tested(r, by, ev, src)
		}
		out = append(out, g)
	}
	slices.SortStableFunc(out, func(a, b GateEvidence) int {
		return cmp.Compare(slices.Index(evidenceStates, a.State), slices.Index(evidenceStates, b.State))
	})
	return out
}

// reported is the evidence of the last agent step before the gate that
// passed by itself and reported on criterion n, and that step's index.
func (r Run) reported(n int) (int, Evidence, bool) {
	for i := min(r.Current, len(r.Steps)) - 1; i >= 0; i-- {
		if r.Steps[i].Kind != KindAgent || r.stepOutcome(r.Steps[i].ID) != OutcomePassed {
			continue
		}
		for _, ev := range r.Records[i].Evidence {
			if ev.Criterion == n {
				return i, ev, true
			}
		}
	}
	return -1, Evidence{}, false
}

// show makes step m the one the row leads to.
func (g *GateEvidence) show(r Run, m int) { g.Index, g.Step = m, r.Steps[m].ID }

// file makes g about the file at path, one of rec's, and says which (-1: not
// one of them).
func (g *GateEvidence) file(rec Record, path string) int {
	i := slices.IndexFunc(rec.Artifacts, func(a Artifact) bool { return a.Path == path })
	g.Path, g.Image = path, i >= 0 && rec.Artifacts[i].Kept && preview.IsImage(path)
	return i
}

// judge decides the row of a step or a file an agent named, from what Flint
// recorded of it. Only its last line says checked.
func (g *GateEvidence) judge(r Run, ev Evidence, src sources) {
	// Every reason names the step that chose the evidence: whether it fits
	// the criterion is that step's word, whatever its state.
	set := func(state, format string, a ...any) {
		g.State, g.Detail = state, cli.Cut(fmt.Sprintf(format, a...), gateNote+gateName)+" Chosen by "+g.By+"."
	}
	unknown := func(format string, a ...any) {
		g.State, g.Detail = EvidenceMissing, cli.Cut(g.By+" names "+fmt.Sprintf(format, a...), gateNote+gateName)
	}
	if ev.Kind == evidenceCheck {
		m, k := r.namedCheck(ev.Text)
		switch {
		case m < 0:
			unknown("%q, which is not a check of this run.", ev.Text)
		case m > r.Current:
			g.show(r, m)
			unknown("%s, which Flint checks at a later approval.", r.Steps[m].Checks[k].Name)
		default:
			g.show(r, m)
			g.Task, g.Check = r.workTask(m), r.Steps[m].Checks[k].ID
			var why string
			g.State, why, g.Answer = r.checkState(m, k, src)
			set(g.State, "%s", why)
		}
		return
	}
	var m int
	var tests []testrun.Result
	if ev.Kind == evidenceTest {
		var why string
		if m, tests, why = r.namedTest(ev.Text, src.tests); m < 0 {
			unknown("the test %q, %s.", ev.Text, why)
			return
		}
	} else {
		m = r.namedStep(ev)
	}
	if m < 0 {
		what := "a step of this run"
		if ev.Kind == evidenceFile {
			what = "a file a step of this run leaves"
		}
		unknown("%q, which is not %s.", ev.Text, what)
		return
	}
	g.show(r, m)
	g.Task = r.workTask(m)
	step, rec := r.Steps[m], r.Records[m]
	title := cli.Cut(step.Title, gateName)
	switch outcome := r.stepOutcome(step.ID); {
	case step.Kind == KindGate:
		unknown("%s, which is an approval.", title)
		return
	case m >= r.Current:
		unknown("%s, which runs after this approval.", title)
		return
	case outcome == OutcomeContinued:
		set(EvidenceMissing, "%s failed, and the run was continued past it.", title)
		return
	case outcome == OutcomeSkipped:
		set(EvidenceMissing, "%s did not run: its condition did not hold.", title)
		return
	case outcome != OutcomePassed:
		set(EvidenceMissing, "%s has not run.", title)
		return
	case step.Kind != KindScript && ev.Kind == evidenceFile:
		g.file(rec, namedFile(ev.Text))
		set(EvidenceClaimed, "%s was left by %s, an agent. Flint checked nothing in it.", g.Path, title)
		return
	case step.Kind != KindScript:
		set(EvidenceClaimed, "%s is an agent's step. Flint checked nothing.", title)
		return
	}
	if ev.Kind == evidenceFile {
		i := g.file(rec, namedFile(ev.Text))
		if i < 0 || !rec.Artifacts[i].Written {
			set(EvidenceClaimed, "%s was not written by %s: it was there before.", g.Path, title)
			return
		}
		if !rec.Artifacts[i].Kept {
			set(EvidenceClaimed, "Flint kept no copy of %s.", g.Path)
			return
		}
	}
	for _, t := range tests {
		if t.Status != testrun.Passed {
			set(EvidenceMissing, "The output of %s says that %s %s.", title, testName(t), map[bool]string{true: "was skipped", false: "failed"}[t.Status == testrun.Skipped])
			return
		}
	}
	if why := staleCode(rec.Code, func(base string) (codeRead, error) { return src.code(m, base) }); why != "" {
		set(EvidenceStale, "%s passed, but %s.", title, why)
		return
	}
	in := ""
	if repo := r.workRepo(m); repo != "" {
		in = " in " + repo
	}
	if g.Path != "" {
		look := ""
		if g.Image {
			look = " What it shows is yours to judge."
		}
		set(EvidenceChecked, "%s wrote %s and passed on the code as it is now%s.%s", title, g.Path, in, look)
		return
	}
	if len(tests) > 0 {
		more := ""
		if len(tests) > 1 {
			more = fmt.Sprintf(" (%d tests of that name)", len(tests))
		}
		set(EvidenceChecked, "%s passed on the code as it is now%s, and its output says that %s passed%s.", title, in, testName(tests[0]), more)
		return
	}
	set(EvidenceChecked, "%s passed on the code as it is now%s.", title, in)
}

// testName is a test's name in a reason, quoted: the code under test chose it.
func testName(t testrun.Result) string {
	return strconv.Quote(cli.Cut(oneLine(strings.Join(t.Parts, " > ")), gateName))
}

// namedTest is the script step before the gate whose output lists the test
// an agent named, the last one first, and its results there. m is -1 when no
// step does; why says so.
func (r Run) namedTest(name string, read func(int) testsRead) (m int, tests []testrun.Result, why string) {
	listed, notes := false, ""
	for i := min(r.Current, len(r.Steps)) - 1; i >= 0; i-- {
		s := r.Steps[i]
		if out := r.stepOutcome(s.ID); s.Kind != KindScript || out != OutcomePassed && out != OutcomeContinued {
			continue
		}
		t := read(i)
		if named := testrun.Named(t.results, name); len(named) > 0 {
			return i, named, ""
		}
		listed = listed || len(t.results) > 0
		if t.note != "" {
			notes += fmt.Sprintf(" (%s: %s)", cli.Cut(s.Title, gateName), t.note)
		}
	}
	if !listed {
		return -1, nil, "but no script step before this approval lists its tests in its output, as go test -v does" + notes
	}
	return -1, nil, "which no script step before this approval lists in its output" + notes
}

// namedCheck is the gate and the place in it of the check an agent named: the
// one this run waits at before an earlier or a later one. -1 when there is none.
func (r Run) namedCheck(name string) (m, k int) {
	order := []int{r.Current}
	for i := range r.Steps {
		if i != r.Current {
			order = append(order, i)
		}
	}
	for _, i := range order {
		if i >= len(r.Steps) {
			continue
		}
		for _, id := range []string{name, agenttask.Slug(name)} {
			if k := slices.IndexFunc(r.Steps[i].Checks, func(c Check) bool { return c.ID == id }); k >= 0 {
				return i, k
			}
		}
	}
	return -1, -1
}

// asExpectedBut starts checkState's reason of a check that is out of date.
const asExpectedBut = "It was as expected, but "

// checkState is what check k of the gate m is worth now, and why. Only
// a query's line and the last one say checked.
func (r Run) checkState(m, k int, src sources) (state, why, answer string) {
	c := r.Steps[m].Checks[k]
	i := slices.IndexFunc(r.Records[m].Checks, func(o CheckResult) bool { return o.ID == c.ID })
	switch {
	case src.making && m == r.Current:
		return EvidenceMissing, "Flint is making this check.", ""
	case i < 0:
		return EvidenceMissing, "Flint has not made this check.", ""
	}
	res := r.Records[m].Checks[i]
	switch {
	case res.Asks:
		return EvidenceMissing, "Not made: this run added or changed it, so Flint asks you first.", ""
	case res.Why != "" && res.Answer == "":
		return EvidenceMissing, "Not checked: " + res.Why + ".", ""
	case res.Why != "":
		return EvidenceMissing, "Not as expected: " + res.Why + ".", res.Answer
	}
	if stale := staleCode(res.Code, func(base string) (codeRead, error) { return src.code(m, base) }); stale != "" {
		return EvidenceStale, asExpectedBut + stale + ".", res.Answer
	}
	if c.Kind == checkQuery {
		return EvidenceChecked, c.On + " answered as expected. That is what it holds, not what put it there.", res.Answer
	}
	if !res.Served {
		return EvidenceStale, asExpectedBut + "Flint did not start what answered, so it cannot tell which code that runs.", res.Answer
	}
	return EvidenceChecked, r.Steps[m].Server + " answered as expected on the code as it is now.", res.Answer
}

// staleCode says why the code a script ran on is not known to be the code
// that would be merged now; "" when it is.
func staleCode(ran *CodeState, read func(base string) (codeRead, error)) string {
	switch {
	case ran == nil:
		return "Flint did not record which code it ran on"
	case ran.Sum == "":
		return cmp.Or(ran.Note, "Flint did not record which code it ran on")
	}
	now, err := read(ran.Base)
	switch {
	case err != nil:
		return codeNote("Flint could not compare the code: " + err.Error())
	case now.base != ran.Base || now.sum() != ran.Sum:
		return "the code changed since"
	case len(now.uncommitted) > 0:
		return "not all of the code it ran on is committed: " + someNames(now.uncommitted)
	}
	return ""
}

// namedStep is the index of the step ev names, by id or title, or of the
// step that leaves the file it names: a script step before an agent's, a
// later one before an earlier one, one before the gate before any other.
// -1 when there is none.
func (r Run) namedStep(ev Evidence) int {
	if ev.Kind == evidenceStep {
		for _, id := range []string{ev.Text, agenttask.Slug(ev.Text)} {
			if i := slices.IndexFunc(r.Steps, func(s Step) bool { return s.ID == id }); i >= 0 {
				return i
			}
		}
		return -1
	}
	best, rank := -1, -1
	for i, s := range r.Steps {
		if !slices.Contains(s.Artifacts, namedFile(ev.Text)) {
			continue
		}
		k := 0
		if i < r.Current {
			k += 2
		}
		if s.Kind == KindScript {
			k++
		}
		if k >= rank {
			best, rank = i, k
		}
	}
	return best
}

// namedFile is the path an agent named, as artifacts are written.
func namedFile(p string) string { return path.Clean(strings.TrimPrefix(p, "./")) }

// evidence is the criteria of a run that waits at a gate, and the gate's
// checks.
func (a *API) evidence(ctx context.Context, r Run) ([]GateEvidence, []GateCheck) {
	src := a.engine.sources(ctx, r)
	return evidenceRows(r, src), checkRows(r, src)
}

// sources reads what the results of r are judged by: each repository's code
// once per commit the scripts and the checks ran on.
func (e *engine) sources(ctx context.Context, r Run) sources {
	type key struct{ task, base string }
	type result struct {
		code codeRead
		err  error
	}
	reads := map[key]result{}
	read := func(m int, base string) (codeRead, error) {
		k := key{r.workTask(m), base}
		got, ok := reads[k]
		if !ok {
			got.code, got.err = e.readCode(ctx, r, m, base)
			reads[k] = got
		}
		return got.code, got.err
	}
	return sources{making: e.checkingNow(r.ID), testing: e.testing(r.ID), code: read, tests: func(m int) testsRead { return e.stepTests(r, m) }}
}

// GateCheck is one check of the gate a run waits at.
type GateCheck struct {
	ID string `json:"id"`
	// Title is the request's or the query's name, Expects what its answer
	// must hold and File where it is, with a query's connection.
	Title   string `json:"title"`
	Expects string `json:"expects"`
	File    string `json:"file"`
	// State, Detail and Answer are a criterion's (GateEvidence).
	State  string `json:"state"`
	Detail string `json:"detail"`
	Answer string `json:"answer"`
	// Asks: Flint makes it only after the user's yes (CheckGate).
	Asks bool `json:"asks"`
}

// checkRows is every check of the gate r waits at, in the file's order.
func checkRows(r Run, src sources) []GateCheck {
	out := []GateCheck{}
	for k, c := range r.Steps[r.Current].Checks {
		g := GateCheck{ID: c.ID, Title: c.Name, Expects: c.expects(), File: c.File}
		if c.On != "" {
			g.File += " on " + c.On
		}
		g.State, g.Detail, g.Answer = r.checkState(r.Current, k, src)
		g.Asks = !src.making && slices.ContainsFunc(r.Records[r.Current].Checks, func(o CheckResult) bool { return o.ID == c.ID && o.Asks })
		out = append(out, g)
	}
	return out
}
