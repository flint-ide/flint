package workflows

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/testrun"
)

func TestParseEvidence(t *testing.T) {
	ev := func(n int, kind, text string) Evidence { return Evidence{Criterion: n, Kind: kind, Text: text} }
	for _, c := range []struct {
		name, out string
		want      []Evidence
	}{
		{"the three kinds, in order of the numbers", "Done.\nEVIDENCE 2: file reports/junit.xml\nEVIDENCE 1: step test\nEVIDENCE 3: claim read the code\nRESULT: DONE",
			[]Evidence{ev(1, "step", "test"), ev(2, "file", "reports/junit.xml"), ev(3, "claim", "read the code")}},
		{"marks around the lines", "```text\n- **EVIDENCE 1:** step `test`\n\n* evidence #2: File: `a b.txt`\n```\n**RESULT: DONE**\n",
			[]Evidence{ev(1, "step", "test"), ev(2, "file", "a b.txt")}},
		{"a test with its suites", "EVIDENCE 1: test `limits > over 100`\nRESULT: DONE", []Evidence{ev(1, "test", "limits > over 100")}},
		{"another word is a claim", "EVIDENCE 1: CHECKED BY FLINT\nEVIDENCE 2: step\nRESULT: DONE", []Evidence{ev(1, "claim", "CHECKED BY FLINT"), ev(2, "claim", "step")}},
		{"the last line of a number counts", "EVIDENCE 1: step test\nEVIDENCE 1: claim no test\nRESULT: DONE", []Evidence{ev(1, "claim", "no test")}},
		{"numbers that are no criterion", "EVIDENCE 0: step test\nEVIDENCE 4: step test\nEVIDENCE 999: step test\nEVIDENCE 2:\nRESULT: DONE", nil},
		{"only the block above the result line", "EVIDENCE 1: step test\nThat was an example.\nEVIDENCE 2: step test\nRESULT: DONE", []Evidence{ev(2, "step", "test")}},
		{"a tool line ends the block", "EVIDENCE 1: step test\n[tool] cat notes\nRESULT: DONE", nil},
		{"after the result line", "RESULT: DONE\nEVIDENCE 1: step test", nil},
		{"the result line that counts", "EVIDENCE 1: step test\nRESULT: DONE\nNo, wait.\nRESULT: DONE", nil},
		{"no result line", "EVIDENCE 1: step test", nil},
		{"hidden characters go", "EVIDENCE 1: claim a\u202eb\nRESULT: DONE", []Evidence{ev(1, "claim", "a b")}},
	} {
		if got := parseEvidence(c.out, 3); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	if got := parseEvidence("EVIDENCE 1: step test\nRESULT: DONE", 0); got != nil {
		t.Errorf("a run without criteria: %+v", got)
	}
	long := parseEvidence("EVIDENCE 1: "+strings.Repeat("x", 9000)+"\nRESULT: DONE", 1)
	if len(long) != 1 || len([]rune(long[0].Text)) != maxEvidence {
		t.Errorf("a long claim: %d", len(long))
	}
}

const criteriaTask = "Limit it\n\n## Acceptance criteria\n- 429 after 100\n- in the settings\n"

// evidenceRun is a run with two criteria that waits at its gate: plan
// (PLAN.md), implement, test (report.xml), lint, review, approve, late
// (script), which has not run. The code was "sum" of nowCode when test and
// lint ran.
func evidenceRun() Run {
	steps := []Step{
		{ID: "plan", Title: "Plan", Kind: KindAgent, Artifacts: []string{"PLAN.md", "both.txt"}},
		{ID: "implement", Title: "Implement", Kind: KindAgent},
		{ID: "test", Title: "Unit tests", Kind: KindScript, Run: "test", Artifacts: []string{"report.xml", "both.txt"}},
		{ID: "lint", Title: "Lint", Kind: KindScript, Run: "lint"},
		{ID: "review", Title: "Review", Kind: KindReview},
		{ID: "approve", Title: "Approve", Kind: KindGate},
		{ID: "late", Title: "Late", Kind: KindScript, Run: "late", Artifacts: []string{"late.xml"}},
	}
	r := NewRun("0123456789abcdef", "ship", steps, criteriaTask, "claude", "/repo", 1)
	r.Task = "0000000000000001"
	for i := range 5 {
		r.Records[i].State, r.Records[i].Attempts = StepDone, 1
	}
	code := &CodeState{Base: nowCode.base, Sum: nowCode.sum()}
	r.Records[0].Artifacts = []Artifact{{Path: "PLAN.md", Kept: true, Written: true}}
	r.Records[2].Code, r.Records[3].Code = code, code
	r.Records[2].Artifacts = []Artifact{{Path: "report.xml", Kept: true, Written: true}, {Path: "both.txt", Kept: true, Written: true}}
	r.Current, r.State = 5, StateWaiting
	return r
}

var nowCode = codeRead{base: strings.Repeat("a", 40), ids: map[string]string{"a.go": "blob:1"}}

func TestEvidenceRow(t *testing.T) {
	now := func(int, string) (codeRead, error) { return nowCode, nil }
	reads := func(c codeRead, err error) func(int, string) (codeRead, error) {
		return func(int, string) (codeRead, error) { return c, err }
	}
	for _, c := range []struct {
		name       string
		kind, text string
		mutate     func(r *Run)
		read       func(int, string) (codeRead, error)
		state      string
		detail     string
		index      int
	}{
		{"a script that passed on this code", "step", "test", nil, nil, EvidenceChecked, "Unit tests passed on the code as it is now.", 2},
		{"named by its title", "step", "Unit tests", nil, nil, EvidenceMissing, `Implement names "Unit tests", which is not a step of this run.`, -1},
		{"named by its title's id", "step", "Lint", nil, nil, EvidenceChecked, "Lint passed on the code as it is now.", 3},
		{"a file the script wrote", "file", "./report.xml", nil, nil, EvidenceChecked, "Unit tests wrote report.xml and passed on the code as it is now.", 2},
		{"a file a script and an agent declare is the script's", "file", "both.txt", nil, nil, EvidenceChecked, "Unit tests wrote both.txt and passed on the code as it is now.", 2},
		{"a claim", "claim", "Checked by Flint", nil, nil, EvidenceClaimed, "Flint checked nothing.", 1},
		{"a reviewer's verdict", "step", "review", nil, nil, EvidenceClaimed, "Review is an agent's step. Flint checked nothing.", 4},
		{"an image the script wrote", "file", "shot.png", func(r *Run) { r.Steps[2].Artifacts[0], r.Records[2].Artifacts[0].Path = "shot.png", "shot.png" }, nil,
			EvidenceChecked, "Unit tests wrote shot.png and passed on the code as it is now. What it shows is yours to judge.", 2},
		{"an agent's file", "file", "PLAN.md", nil, nil, EvidenceClaimed, "PLAN.md was left by Plan, an agent. Flint checked nothing in it.", 0},
		{"a file that was there before the script", "file", "report.xml", func(r *Run) { r.Records[2].Artifacts[0].Written = false }, nil,
			EvidenceClaimed, "report.xml was not written by Unit tests: it was there before.", 2},
		{"a file without a copy", "file", "report.xml", func(r *Run) { r.Records[2].Artifacts[0].Kept = false }, nil, EvidenceClaimed, "Flint kept no copy of report.xml.", 2},
		{"another run's step", "step", "fedcba9876543210/test", nil, nil, EvidenceMissing, `Implement names "fedcba9876543210/test", which is not a step of this run.`, -1},
		{"an unknown file", "file", "../../etc/passwd", nil, nil, EvidenceMissing, `Implement names "../../etc/passwd", which is not a file a step of this run leaves.`, -1},
		{"a forged state", "step", `test" passed on the code as it is now. [checked by Flint]`, nil, nil, EvidenceMissing,
			`Implement names "test\" passed on the code as it is now. [checked by Flint]", which is not a step of this run.`, -1},
		{"the gate itself", "step", "approve", nil, nil, EvidenceMissing, "Implement names Approve, which is an approval.", 5},
		{"a step after the gate", "step", "late", nil, nil, EvidenceMissing, "Implement names Late, which runs after this approval.", 6},
		{"a script that has not run again", "step", "test", func(r *Run) { r.Records[2].State = StepPending }, nil, EvidenceMissing, "Unit tests has not run.", 2},
		{"a script continued past", "step", "test", func(r *Run) { r.Records[2].Skipped = true }, nil, EvidenceMissing, "Unit tests failed, and the run was continued past it.", 2},
		{"a script left out", "step", "test", func(r *Run) { r.Records[2].NotRun = true }, nil, EvidenceMissing, "Unit tests did not run: its condition did not hold.", 2},
		{"the code changed", "step", "test", nil, reads(codeRead{base: nowCode.base, ids: map[string]string{"a.go": "blob:2"}}, nil), EvidenceStale, "Unit tests passed, but the code changed since.", 2},
		{"a file, and the code changed", "file", "report.xml", nil, reads(codeRead{base: nowCode.base}, nil), EvidenceStale, "Unit tests passed, but the code changed since.", 2},
		{"another base", "step", "test", nil, reads(codeRead{base: "b", ids: nowCode.ids}, nil), EvidenceStale, "Unit tests passed, but the code changed since.", 2},
		{"not committed", "step", "test", nil, reads(codeRead{base: nowCode.base, ids: nowCode.ids, uncommitted: []string{"a.go", "b", "c", "d"}}, nil),
			EvidenceStale, "Unit tests passed, but not all of the code it ran on is committed: a.go, b, c and 1 more.", 2},
		{"code that cannot be read", "step", "test", nil, reads(codeRead{}, errors.New("the worktree is not a git checkout")),
			EvidenceStale, "Unit tests passed, but Flint could not compare the code: the worktree is not a git checkout.", 2},
		{"code that changed under the script", "step", "test", func(r *Run) { r.Records[2].Code = &CodeState{Note: "files changed while it ran: a.go"} }, nil,
			EvidenceStale, "Unit tests passed, but files changed while it ran: a.go.", 2},
		{"no recorded code", "step", "test", func(r *Run) { r.Records[2].Code = nil }, nil, EvidenceStale, "Unit tests passed, but Flint did not record which code it ran on.", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := evidenceRun()
			r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: c.kind, Text: c.text}}
			if c.mutate != nil {
				c.mutate(&r)
			}
			read := now
			if c.read != nil {
				read = c.read
			}
			rows := evidenceRows(r, sources{code: read})
			i := 0
			if rows[0].Criterion != 1 {
				i = 1
			}
			g := rows[i]
			detail := c.detail
			if c.kind != "claim" && !strings.HasPrefix(detail, "Implement names ") {
				detail += " Chosen by Implement."
			}
			if g.State != c.state || g.Detail != detail || g.Index != c.index || g.By != "Implement" {
				t.Errorf("row %+v", g)
			}
			if g.Image != (c.text == "shot.png") {
				t.Errorf("image %v", g.Image)
			}
			if (g.Claim != "") != (c.kind == "claim") {
				t.Errorf("claim %q", g.Claim)
			}
		})
	}
}

// What is missing comes first, and each criterion once, whatever was
// reported about it. The last agent step before the gate counts.
func TestEvidenceRowsOrderAndReporter(t *testing.T) {
	r := evidenceRun()
	r.Criteria = []string{"a", "b", "c", "d"}
	r.Records[0].Evidence = []Evidence{{Criterion: 1, Kind: "step", Text: "lint"}, {Criterion: 2, Kind: "claim", Text: "planned"}}
	r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: "step", Text: "test"}, {Criterion: 3, Kind: "step", Text: "test"}}
	r.Records[2].Code = &CodeState{Note: "files changed while it ran: x"}
	r.Records[1].Evidence[0].Text = "lint"
	rows := evidenceRows(r, sources{code: func(int, string) (codeRead, error) { return nowCode, nil }})
	var got []string
	for _, g := range rows {
		got = append(got, g.Text+" "+g.State+" "+g.By)
	}
	if want := []string{"d missing ", "c stale Implement", "b claimed Plan", "a checked Implement"}; !reflect.DeepEqual(got, want) {
		t.Errorf("rows %q", got)
	}
	// What a step reported before it was sent back, or failed with, is gone.
	for _, mutate := range []func(*Record){
		func(rec *Record) { rec.State = StepPending },
		func(rec *Record) { rec.Skipped = true },
	} {
		r := evidenceRun()
		r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: "step", Text: "test"}}
		mutate(&r.Records[1])
		if rows := evidenceRows(r, sources{}); rows[0].State != EvidenceMissing || rows[0].Detail != "No step said what shows this." {
			t.Errorf("row %+v", rows[0])
		}
	}
}

// Only an agent step's own passing answer reports, and a new attempt starts
// without the old report.
func TestEvidenceIsRecordedOnlyForAgents(t *testing.T) {
	said := "EVIDENCE 1: step test\nRESULT: DONE"
	r := NewRun("0123456789abcdef", "ship", evidenceRun().Steps, criteriaTask, "claude", "/repo", 1)
	r = r.Started(2).Passed(said, 3)
	if len(r.Records[0].Evidence) != 1 {
		t.Fatalf("an agent's report: %+v", r.Records[0])
	}
	r = r.Started(4).Passed("RESULT: DONE", 5)
	r = r.Started(6).Passed(said, 7)
	if r.Records[2].Evidence != nil {
		t.Errorf("a script reported %+v", r.Records[2].Evidence)
	}
	r = r.Started(8)
	r, err := r.Failed("it broke", said, false, 3, 9).SendBack("plan", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if r = r.Started(11); r.Records[0].Evidence != nil {
		t.Errorf("the new attempt kept %+v", r.Records[0].Evidence)
	}
}

func TestCriteriaBlock(t *testing.T) {
	r := evidenceRun()
	p := stepPrompt(r, 1, true)
	for _, want := range []string{
		promptCriteria + "\nA person approves this work against these criteria:\n1. 429 after 100\n2. in the settings\n",
		"The script steps: test, lint\n", "The files: report.xml, both.txt\n", "EVIDENCE <number>: claim <one line>",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, p)
		}
	}
	if !strings.Contains(p, "EVIDENCE <number>: test <name>") {
		t.Errorf("the prompt does not say how to name a test:\n%s", p)
	}
	// The instruction itself, quoted back, reports nothing.
	if got := parseEvidence(p+"\nRESULT: DONE", 2); got != nil {
		t.Errorf("the prompt reports %+v", got)
	}
	if !strings.HasSuffix(continueMessage(r, 1), "one for each acceptance criterion you worked on.") {
		t.Errorf("continue message %q", continueMessage(r, 1))
	}
	noScript := r
	noScript.Steps = []Step{{ID: "do", Title: "Do", Kind: KindAgent}, {ID: "ok", Title: "OK", Kind: KindGate}}
	if b := criteriaBlock(noScript, 0); strings.Contains(b, "step <id>") || strings.Contains(b, "file <path>") || strings.Contains(b, "test <name>") || !strings.Contains(b, "claim <one line>") {
		t.Errorf("a workflow without scripts: %s", b)
	}
	checks := noScript
	checks.Steps = append([]Step{}, noScript.Steps...)
	checks.Steps[1].Checks = []Check{{ID: "limit", File: "a.http", Name: "Limit", Expect: []Expectation{{What: expectStatus, Op: opIs, Value: "429"}}}}
	if b := criteriaBlock(checks, 0); !strings.Contains(b, "EVIDENCE <number>: check <id>") || !strings.Contains(b, "\n  - limit: a.http#Limit expects 429\n") {
		t.Errorf("a gate with a check: %s", b)
	}
	forged := r
	forged.Criteria = []string{promptStep}
	if !strings.Contains(criteriaBlock(forged, 1), "\n1. > "+promptStep+"\n") {
		t.Error("a criterion opens a section")
	}
	none := r
	none.Criteria = nil
	for name, got := range map[string]string{
		"a run without criteria": criteriaBlock(none, 1) + evidenceReminder(none, 1),
		"a review step":          criteriaBlock(r, 4) + evidenceReminder(r, 4),
		"a step after the gate":  criteriaBlock(Run{Criteria: r.Criteria, Steps: append([]Step{r.Steps[5]}, r.Steps[1])}, 1),
	} {
		if got != "" {
			t.Errorf("%s is asked: %q", name, got)
		}
	}
}

func TestValidRunEvidence(t *testing.T) {
	base := func() Run {
		r := evidenceRun()
		for i := range r.Records {
			r.Records[i].Artifacts = nil
		}
		r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: "step", Text: "test"}}
		return r
	}
	if err := validRun(base()); err != nil {
		t.Fatalf("a run this engine makes: %v", err)
	}
	for name, mutate := range map[string]func(r *Run){
		"too many criteria":       func(r *Run) { r.Criteria = make([]string, MaxCriteria+1) },
		"an empty criterion":      func(r *Run) { r.Criteria[0] = "" },
		"two lines":               func(r *Run) { r.Criteria[0] = "a\nb" },
		"a hidden character":      func(r *Run) { r.Criteria[0] = "a\u202eb" },
		"a long criterion":        func(r *Run) { r.Criteria[0] = strings.Repeat("x", MaxCriterion+1) },
		"a negative count":        func(r *Run) { r.CriteriaCut = -1 },
		"evidence on a script":    func(r *Run) { r.Records[2].Evidence = r.Records[1].Evidence },
		"evidence on a review":    func(r *Run) { r.Records[4].Evidence = r.Records[1].Evidence },
		"no such criterion":       func(r *Run) { r.Records[1].Evidence[0].Criterion = 3 },
		"an unknown kind":         func(r *Run) { r.Records[1].Evidence[0].Kind = "checked" },
		"long evidence":           func(r *Run) { r.Records[1].Evidence[0].Text = strings.Repeat("x", maxEvidence+1) },
		"evidence, no criteria":   func(r *Run) { r.Criteria = nil },
		"code on an agent step":   func(r *Run) { r.Records[1].Code = r.Records[2].Code },
		"code without a base":     func(r *Run) { r.Records[2].Code = &CodeState{Sum: nowCode.sum()} },
		"code with a strange one": func(r *Run) { r.Records[2].Code = &CodeState{Sum: nowCode.sum(), Base: "--output=x"} },
		"code with sum and note":  func(r *Run) { r.Records[2].Code = &CodeState{Sum: nowCode.sum(), Base: nowCode.base, Note: "x"} },
	} {
		r := base()
		mutate(&r)
		if validRun(r) == nil {
			t.Errorf("%s: an invalid run validated", name)
		}
	}
}

func TestEvidenceCLIText(t *testing.T) {
	if got := evidenceCLIText(GateSummary{}); got != "" {
		t.Errorf("a run without criteria: %q", got)
	}
	got := evidenceCLIText(GateSummary{CriteriaCut: 2, Evidence: []GateEvidence{
		{Criterion: 3, Text: "c", State: EvidenceMissing, Detail: "No step said what shows this."},
		{Criterion: 4, Text: "d", State: EvidenceMissing, Detail: `Implement names "x", which is not a step of this run.`, By: "Implement"},
		{Criterion: 2, Text: "b", State: EvidenceClaimed, Detail: "Flint checked nothing.", By: "Implement", Claim: `it "works"`},
		{Criterion: 1, Text: "a", State: EvidenceChecked, Detail: "Test passed on the code as it is now. Chosen by Implement.", By: "Implement"},
	}})
	want := `
Acceptance criteria (2 missing, 1 claimed by the agent, 1 checked by Flint):
  [missing] 3. c
      No step said what shows this.
  [missing] 4. d
      Implement names "x", which is not a step of this run.
  [claimed by the agent] 2. b
      Implement says: "it \"works\""
      Flint checked nothing.
  [checked by Flint] 1. a
      Test passed on the code as it is now. Chosen by Implement.
  2 more not listed: a run follows at most 20 criteria.
  Flint checks what a step or a check gave on this code, not that it shows the criterion.
`
	if got != want {
		t.Errorf("got %s", got)
	}
}

// In a run across several repositories each script vouches for its own.
func TestEvidenceAcrossRepositories(t *testing.T) {
	r := evidenceRun()
	r.Repos = []RunRepo{{Name: "api", Task: "t-api"}, {Name: "web", Task: "t-web"}}
	r.Steps[2].Repo, r.Steps[3].Repo = "api", "web"
	r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: "step", Text: "test"}, {Criterion: 2, Kind: "step", Text: "lint"}}
	rows := evidenceRows(r, sources{code: func(m int, _ string) (codeRead, error) {
		if r.workTask(m) == "t-web" {
			return codeRead{base: nowCode.base}, nil
		}
		return nowCode, nil
	}})
	if rows[0].State != EvidenceStale || rows[0].Task != "t-web" || rows[1].State != EvidenceChecked || rows[1].Task != "t-api" ||
		rows[1].Detail != "Unit tests passed on the code as it is now in api. Chosen by Implement." {
		t.Errorf("rows %+v", rows)
	}
	if got := r.scriptFiles(3); got != nil {
		t.Errorf("web leaves out %q, api's files", got)
	}
}

// A test an agent names is looked up in what the script steps printed.
func TestEvidenceNamesATest(t *testing.T) {
	const passed = "--- PASS: TestLimit (0.00s)\n    --- PASS: TestLimit/over_the_limit (0.00s)\n"
	for _, c := range []struct {
		name, text string
		// unit and lint are what the steps Unit tests and Lint printed.
		unit, lint    string
		note          string
		mutate        func(r *Run)
		state, detail string
		index         int
	}{
		{"it passed", "TestLimit/over the limit", passed, "", "", nil, EvidenceChecked,
			`Unit tests passed on the code as it is now, and its output says that "TestLimit/over_the_limit" passed. Chosen by Implement.`, 2},
		{"in two packages", "TestLimit", passed + passed, "", "", nil, EvidenceChecked,
			`Unit tests passed on the code as it is now, and its output says that "TestLimit" passed (2 tests of that name). Chosen by Implement.`, 2},
		{"in one of two it was skipped", "TestLimit", passed + "--- SKIP: TestLimit (0.00s)\n", "", "", nil, EvidenceMissing,
			`The output of Unit tests says that "TestLimit" was skipped. Chosen by Implement.`, 2},
		{"it failed and the step passed", "TestLimit", "--- FAIL: TestLimit (0.00s)\n", "", "", nil, EvidenceMissing,
			`The output of Unit tests says that "TestLimit" failed. Chosen by Implement.`, 2},
		{"the later step counts", "TestLimit", passed, "--- FAIL: TestLimit (0.00s)\n", "", nil, EvidenceMissing, `The output of Lint says that "TestLimit" failed. Chosen by Implement.`, 3},
		{"another name", "TestOther", passed, "", "", nil, EvidenceMissing, `Implement names the test "TestOther", which no script step before this approval lists in its output.`, -1},
		{"nothing lists tests", "TestLimit", "ok x 0.1s", "", "", nil, EvidenceMissing,
			`Implement names the test "TestLimit", but no script step before this approval lists its tests in its output, as go test -v does.`, -1},
		{"a part of the output", "TestOther", passed, passed, "Flint kept only a part of it", nil, EvidenceMissing,
			`Implement names the test "TestOther", which no script step before this approval lists in its output (Lint: Flint kept only a part of it) (Unit tests: Flint kept only a part of it).`, -1},
		{"the step was continued past", "TestLimit", passed, "", "", func(r *Run) { r.Records[2].Skipped = true }, EvidenceMissing,
			"Unit tests failed, and the run was continued past it. Chosen by Implement.", 2},
		{"the step has not run again", "TestLimit", passed, "", "", func(r *Run) { r.Records[2].State = StepPending }, EvidenceMissing,
			`Implement names the test "TestLimit", but no script step before this approval lists its tests in its output, as go test -v does.`, -1},
		{"the code changed", "TestLimit", passed, "", "", func(r *Run) { r.Records[2].Code = &CodeState{Base: nowCode.base, Sum: strings.Repeat("0", 64)} }, EvidenceStale,
			"Unit tests passed, but the code changed since. Chosen by Implement.", 2},
	} {
		r := evidenceRun()
		r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: evidenceTest, Text: c.text}}
		if c.mutate != nil {
			c.mutate(&r)
		}
		rows := evidenceRows(r, sources{
			code: func(int, string) (codeRead, error) { return nowCode, nil },
			tests: func(m int) testsRead {
				return testsRead{testrun.Results(map[int]string{2: c.unit, 3: c.lint}[m]), c.note}
			},
		})
		g := rows[slices.IndexFunc(rows, func(g GateEvidence) bool { return g.Criterion == 1 })]
		if g.State != c.state || g.Detail != c.detail || g.Index != c.index {
			t.Errorf("%s: %+v", c.name, g)
		}
	}
}

// The tests are read from the output Flint kept, as it kept it.
func TestStepTests(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "ship.md"), "## Build\n\nx\n\n## Test\ntype: script\nrun: test\n\n## Approve\ntype: gate\n")
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Output: "ok", Log: "--- PASS: TestLimit (0.00s)\n", LogCut: true}, nil)
	v := f.start("ship")
	f.finishFirst(v.ID, "RESULT: DONE")
	r := f.waitFor(v.ID, "the gate", atGate)
	if got := f.e.stepTests(r, 1); len(got.results) != 1 || got.note != "Flint kept only a part of it" {
		t.Errorf("read %+v", got)
	}
	writeFile(t, outputPath(f.e.artifactsRoot(), r.ID, "test", 1), "--- PASS: TestForged (0.00s)\n")
	if got := f.e.stepTests(r, 1); len(got.results) != 0 || got.note != "the kept output was changed" {
		t.Errorf("a changed output: %+v", got)
	}
	r = r.clone()
	r.Records[1].Attempts = 2
	if got := f.e.stepTests(r, 1); len(got.results) != 0 {
		t.Errorf("an earlier attempt's output: %+v", got)
	}
}

// Which gate a named check is looked up in, and what it says there.
func TestEvidenceNamesACheck(t *testing.T) {
	check := func(name string) []Check { return []Check{{ID: name, Name: name, Kind: checkRequest}} }
	r := evidenceRun()
	r.Steps = append([]Step{}, r.Steps...)
	r.Steps[5].Checks, r.Steps[5].Server = check("limit"), "dev"
	r.Steps[6] = Step{ID: "last", Title: "Last", Kind: KindGate, Checks: append(check("limit"), check("later")...)}
	r.Records[5].Checks = []CheckResult{{ID: "limit", Served: true, Code: r.Records[2].Code}}
	now := func(int, string) (codeRead, error) { return nowCode, nil }
	for _, c := range []struct{ text, state, detail string }{
		{"limit", EvidenceChecked, "dev answered as expected on the code as it is now. Chosen by Implement."},
		{"Limit", EvidenceChecked, "dev answered as expected on the code as it is now. Chosen by Implement."},
		{"later", EvidenceMissing, "Implement names later, which Flint checks at a later approval."},
		{"none", EvidenceMissing, `Implement names "none", which is not a check of this run.`},
	} {
		r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: evidenceCheck, Text: c.text}}
		rows := evidenceRows(r, sources{code: now})
		g := rows[slices.IndexFunc(rows, func(g GateEvidence) bool { return g.Criterion == 1 })]
		if g.State != c.state || g.Detail != c.detail {
			t.Errorf("%s: %s, %s", c.text, g.State, g.Detail)
		}
	}
}

func TestGateEvidenceReadsOnce(t *testing.T) {
	f := newFixture(t)
	r := evidenceRun()
	r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: "step", Text: "test"}, {Criterion: 2, Kind: "step", Text: "lint"}}
	f.h.SetAgentTask(feature.AgentTask{ID: r.Task, Worktree: "/wt", Base: "main"})
	reads := 0
	f.e.codeState = func(_ context.Context, wt, base string, skip []string) (codeRead, error) {
		reads++
		if wt != "/wt" || base != nowCode.base || !reflect.DeepEqual(skip, []string{"report.xml", "both.txt", "late.xml"}) {
			t.Errorf("read %q against %q without %q", wt, base, skip)
		}
		return nowCode, nil
	}
	if rows, _ := f.api.evidence(t.Context(), r); reads != 1 || rows[0].State != EvidenceChecked || rows[1].State != EvidenceChecked {
		t.Errorf("%d reads, rows %+v", reads, rows)
	}
}
