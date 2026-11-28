package workflows

import (
	"reflect"
	"strings"
	"testing"
)

// guideExample is the example of docs/design/workflows.md, "Parallel steps,
// artifacts and conditions", and of the guide.
const guideExample = `## Plan
artifacts: PLAN.md

Write the plan to PLAN.md. Do not change code.

## Implement

Implement PLAN.md. Commit your work.

## Test
type: script
run: test
parallel: checks
artifacts: reports/junit.xml
on-fail: Implement

## Lint
type: script
run: lint
parallel: checks
on-fail: Implement

## Review
type: review
parallel: checks
on-fail: Implement

## Docs review
type: review
if: changed docs/**, *.md
on-fail: Implement

## Second look
type: review
if: Test continued

## Approve
type: gate
`

func TestParseNewKeys(t *testing.T) {
	w, err := Parse("checks", []byte(guideExample))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Step{
		"plan":        {ID: "plan", Title: "Plan", Kind: KindAgent, Artifacts: []string{"PLAN.md"}, Text: "Write the plan to PLAN.md. Do not change code."},
		"test":        {ID: "test", Title: "Test", Kind: KindScript, Run: "test", Parallel: "checks", Artifacts: []string{"reports/junit.xml"}, OnFail: "implement"},
		"review":      {ID: "review", Title: "Review", Kind: KindReview, Parallel: "checks", OnFail: "implement"},
		"docs-review": {ID: "docs-review", Title: "Docs review", Kind: KindReview, If: &Condition{Changed: []string{"docs/**", "*.md"}}, OnFail: "implement"},
		"second-look": {ID: "second-look", Title: "Second look", Kind: KindReview, If: &Condition{Step: "test", Outcome: OutcomeContinued}},
	}
	for _, s := range w.Steps {
		if exp, ok := want[s.ID]; ok && !reflect.DeepEqual(s, exp) {
			t.Errorf("%s = %+v, want %+v", s.ID, s, exp)
		}
	}
	if lo, hi := group(w.Steps, 3); lo != 2 || hi != 5 {
		t.Errorf("group of Lint = %d, %d", lo, hi)
	}
	if lo, hi := group(w.Steps, 5); lo != 5 || hi != 6 {
		t.Errorf("group of Docs review = %d, %d", lo, hi)
	}
}

func TestParseConditions(t *testing.T) {
	cases := []struct {
		in   string
		want Condition
		err  bool
	}{
		{"changed docs/**", Condition{Changed: []string{"docs/**"}}, false},
		{"CHANGED a, b ,c", Condition{Changed: []string{"a", "b", "c"}}, false},
		{"not changed *.md", Condition{Changed: []string{"*.md"}, Not: true}, false},
		{"Test passed", Condition{Step: "test", Outcome: OutcomePassed}, false},
		{"not Unit tests skipped", Condition{Step: "unit-tests", Outcome: OutcomeSkipped, Not: true}, false},
		{"Review Continued", Condition{Step: "review", Outcome: OutcomeContinued}, false},
		{"Test failed", Condition{}, true},
		{"passed", Condition{}, true},
		{"changed !docs", Condition{}, true},
		{"changed [ab].md", Condition{}, true},
		{`changed a\b`, Condition{}, true},
		{"changed a,,b", Condition{}, true},
		{"changed " + strings.Repeat("a,", MaxPatterns) + "a", Condition{}, true},
		{"changed " + strings.Repeat("x", MaxPattern+1), Condition{}, true},
	}
	for _, c := range cases {
		got, err := parseCondition(c.in)
		if (err != nil) != c.err {
			t.Errorf("%q: err %v", c.in, err)
			continue
		}
		if err == nil && !reflect.DeepEqual(*got, c.want) {
			t.Errorf("%q = %+v, want %+v", c.in, *got, c.want)
		}
	}
}

func TestParseArtifacts(t *testing.T) {
	cases := []struct {
		in   string
		want []string
		err  string
	}{
		{"PLAN.md", []string{"PLAN.md"}, ""},
		{"PLAN.md, reports/junit.xml", []string{"PLAN.md", "reports/junit.xml"}, ""},
		{".github/notes.md", []string{".github/notes.md"}, ""},
		{"", nil, "file paths"},
		{"a,,b", nil, "file paths"},
		{"/etc/passwd", nil, "relative"},
		{`docs\a.md`, nil, "relative"},
		{"../x", nil, ".."},
		{"a/./b", nil, ".."},
		{"a//b", nil, ".."},
		{".git/config", nil, ".git"},
		{"sub/.git", nil, ".git"},
		{"a, a", nil, "twice"},
		{"a1,a2,a3,a4,a5,a6,a7,a8,a9", nil, "more than"},
		{strings.Repeat("x", MaxArtifactPath+1), nil, "longer"},
	}
	for _, c := range cases {
		got, err := parseArtifacts(c.in)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q: err %v, want %q", c.in, err, c.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q = %q, %v", c.in, got, err)
		}
	}
}

func TestParseRefusesNewKeys(t *testing.T) {
	const head = "## Plan\n\nplan\n\n"
	cases := []struct {
		name, body, err string
	}{
		{"parallel agent", "## A\nparallel: x\n\na\n\n## B\nparallel: x\n\nb\n", "agent steps run one at a time"},
		{"parallel gate", "## T\ntype: script\nrun: t\nparallel: x\n\n## G\ntype: gate\nparallel: x\n", "a gate waits for you alone"},
		{"parallel workflow", "## T\ntype: script\nrun: t\nparallel: x\n\n## W\ntype: workflow\nworkflow: other\nparallel: x\n", "a workflow step has no parallel"},
		{"lone member", "## T\ntype: script\nrun: t\nparallel: checks\n", `the group "checks" needs at least two steps`},
		{"apart", "## T\ntype: script\nrun: t\nparallel: x\n\n## L\ntype: script\nrun: l\nparallel: x\n\n## C\n\nc\n\n## R\ntype: review\nparallel: x\n", "must stand next to each other"},
		{"same run", "## T\ntype: script\nrun: t\nparallel: x\n\n## T2\ntype: script\nrun: t\nparallel: x\n", `two steps of the group "x" run t`},
		{"too many", strings.Repeat("", 0) + func() string {
			var b strings.Builder
			for i := range MaxGroup + 1 {
				b.WriteString("## S" + string(rune('a'+i)) + "\ntype: script\nrun: r" + string(rune('a'+i)) + "\nparallel: x\n\n")
			}
			return b.String()
		}(), "more than 6 steps"},
		{"artifacts on review", "## R\ntype: review\nartifacts: a.md\n", "a review step has no artifacts"},
		{"artifacts on gate", "## G\ntype: gate\nartifacts: a.md\n", "a gate step has no artifacts"},
		{"if on gate", "## G\ntype: gate\nif: Plan passed\n", "a gate always waits for you"},
		{"if on workflow", "## W\ntype: workflow\nworkflow: x\nif: Plan passed\n", "a workflow step has no if"},
		{"if later step", "## R\ntype: review\nif: Later passed\n\n## Later\n\nl\n", "if must name an earlier step"},
		{"if unknown step", "## R\ntype: review\nif: Nope passed\n", "if names no step"},
		{"if own group", "## T\ntype: script\nrun: t\nparallel: x\n\n## R\ntype: review\nparallel: x\nif: T passed\n", "its own group"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse("w", []byte(head+c.body))
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("err = %v, want %q", err, c.err)
			}
		})
	}
	if _, err := Parse("w", []byte("## Plan\nif: changed a\n\nplan\n")); err == nil || !strings.Contains(err.Error(), "the first step has no if") {
		t.Errorf("if on the first step: %v", err)
	}
}

func TestResolvePrefixesGroupsAndConditions(t *testing.T) {
	checks, err := Parse("checks", []byte("## Test\ntype: script\nrun: test\nparallel: all\n\n## Lint\ntype: script\nrun: lint\nparallel: all\n\n## Again\ntype: review\nif: Test passed\n"))
	if err != nil {
		t.Fatal(err)
	}
	main, err := Parse("main", []byte("## Code\n\ncode\n\n## Verify\ntype: workflow\nworkflow: checks\n\n## Docs\ntype: review\nif: not changed docs/**\n"))
	if err != nil {
		t.Fatal(err)
	}
	steps, err := Resolve(main, Find([]Workflow{checks, main}))
	if err != nil {
		t.Fatal(err)
	}
	if steps[1].Parallel != "verify-all" || steps[2].Parallel != "verify-all" || steps[3].If.Step != "verify-test" || steps[4].If.Changed[0] != "docs/**" {
		t.Errorf("resolved %+v", steps)
	}
	if checks.Steps[2].If.Step != "test" {
		t.Error("Resolve changed the named workflow's condition")
	}
	// A workflow put in twice keeps two groups of their own names.
	twice, _ := Parse("twice", []byte("## Code\n\ncode\n\n## A\ntype: workflow\nworkflow: checks\n\n## B\ntype: workflow\nworkflow: checks\n"))
	if _, err := Resolve(twice, Find([]Workflow{checks, twice})); err != nil {
		t.Errorf("twice: %v", err)
	}
}

func TestConditionText(t *testing.T) {
	steps := []Step{{ID: "test", Title: "Unit tests"}}
	cases := map[string]Condition{
		"changed docs/**, *.md":  {Changed: []string{"docs/**", "*.md"}},
		"not changed *.go":       {Changed: []string{"*.go"}, Not: true},
		"Unit tests continued":   {Step: "test", Outcome: OutcomeContinued},
		"not Unit tests skipped": {Step: "test", Outcome: OutcomeSkipped, Not: true},
	}
	for want, c := range cases {
		if got := conditionText(c, steps); got != want {
			t.Errorf("conditionText = %q, want %q", got, want)
		}
	}
}
