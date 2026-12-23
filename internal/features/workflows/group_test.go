package workflows

import (
	"slices"
	"strings"
	"testing"
)

// groupSteps: plan, code (agents), then test, lint and review at the same
// time (each on-fail code), then approve.
func groupSteps() []Step {
	return []Step{
		{ID: "plan", Title: "Plan", Kind: KindAgent, Text: "plan it"},
		{ID: "code", Title: "Code", Kind: KindAgent, Text: "code it"},
		{ID: "test", Title: "Test", Kind: KindScript, Run: "test", OnFail: "code", Parallel: "checks"},
		{ID: "lint", Title: "Lint", Kind: KindScript, Run: "lint", OnFail: "code", Parallel: "checks"},
		{ID: "review", Title: "Review", Kind: KindReview, OnFail: "code", Parallel: "checks"},
		{ID: "approve", Title: "Approve", Kind: KindGate},
	}
}

var testPolicy = policy{maxAttempts: 3}

// atChecks takes a run through plan and code to its started group.
func atChecks(t *testing.T) Run {
	t.Helper()
	r := NewRun("r1", "full", groupSteps(), "Fix it", "claude", "/repo", 100)
	for range 2 {
		r = start(t, r, 101).Passed("RESULT: DONE", 102)
	}
	return start(t, r, 103)
}

func TestGroupStartsTogether(t *testing.T) {
	r := atChecks(t)
	if r.Current != 2 || !slices.Equal(states(r)[2:5], []string{StepRunning, StepRunning, StepRunning}) {
		t.Fatalf("records %v at %d", states(r), r.Current)
	}
	if r.Exec != 5 || r.Records[2].Exec != 3 || r.Records[3].Exec != 4 || r.Records[4].Exec != 5 {
		t.Errorf("execs: run %d, records %d %d %d", r.Exec, r.Records[2].Exec, r.Records[3].Exec, r.Records[4].Exec)
	}
	if _, ok := r.Next(); ok {
		t.Error("Next offers a step while the group runs")
	}
	if !r.live(stepStart{3, 4}) || r.live(stepStart{3, 5}) || r.live(stepStart{1, 2}) {
		t.Error("live")
	}
	// Members end in any order; nothing moves until the last one.
	r = r.memberPassed(4, "RESULT: PASS", testPolicy, 104)
	r = r.memberPassed(2, "ok", testPolicy, 105)
	if r.Current != 2 || r.State != StateRunning || r.live(stepStart{2, 3}) {
		t.Fatalf("after two: %s at %d", r.State, r.Current)
	}
	r = r.memberPassed(3, "ok", testPolicy, 106)
	if r.Current != 5 || r.State != StateRunning {
		t.Fatalf("after the group: %s at %d", r.State, r.Current)
	}
	r = start(t, r, 107)
	if r.State != StateWaiting {
		t.Errorf("at the gate: %s", r.State)
	}
}

func TestGroupReworkGoesToEarliestTarget(t *testing.T) {
	r := atChecks(t)
	r = r.memberFailed(2, "it exited with code 1", "FAIL TestX", true, testPolicy, 104)
	if r.State != StateRunning || r.Current != 2 {
		t.Fatalf("one failed, others run: %s at %d", r.State, r.Current)
	}
	r = r.memberFailed(4, reasonReview, "the error is ignored\nRESULT: FAIL", true, testPolicy, 105)
	r = r.memberPassed(3, "ok", testPolicy, 106)
	if r.State != StateRunning || r.Current != 1 || r.Records[1].State != StepPending {
		t.Fatalf("sent back: %s at %d %v", r.State, r.Current, states(r))
	}
	for _, want := range []string{`The step "Test" failed: it exited with code 1`, "FAIL TestX", `The step "Review" failed: the review found problems`, "the error is ignored"} {
		if !strings.Contains(r.Feedback, want) {
			t.Errorf("feedback lacks %q: %q", want, r.Feedback)
		}
	}
	if slices.ContainsFunc(r.Records[2:5], func(rec Record) bool { return rec.State != StepPending || rec.Reason != "" }) {
		t.Errorf("the group is not pending again: %+v", r.Records[2:5])
	}
	// The second round: attempts count per member.
	r = start(t, r, 107).Passed("RESULT: DONE", 108)
	r = start(t, r, 109)
	if r.Records[2].Attempts != 2 || r.Records[4].Attempts != 2 {
		t.Errorf("attempts %d %d", r.Records[2].Attempts, r.Records[4].Attempts)
	}
}

func TestGroupHardFailureWaits(t *testing.T) {
	r := atChecks(t)
	r = r.memberFailed(2, "it exited with code 1", "", true, testPolicy, 104)
	r = r.memberFailed(4, reasonNoVerdict, "hmm", false, testPolicy, 105)
	r = r.memberPassed(3, "ok", testPolicy, 106)
	if r.State != StateFailed || r.Current != 2 {
		t.Fatalf("%s at %d", r.State, r.Current)
	}
	if want := "2 of 3 steps failed: Test: it exited with code 1 · Review: The reviewer gave no verdict."; r.Error != want {
		t.Errorf("error %q", r.Error)
	}
	if got := Actions(r); !slices.Equal(got, []string{ActionSendBack, ActionRetry, ActionSkip, ActionStop}) {
		t.Errorf("actions %v (a review without a chat is not checked again)", got)
	}
	// Retry: only the members that did not pass start again.
	retried, err := r.Retry(107)
	if err != nil {
		t.Fatal(err)
	}
	retried = start(t, retried, 108)
	if got := states(retried)[2:5]; !slices.Equal(got, []string{StepRunning, StepDone, StepRunning}) {
		t.Errorf("retry: %v", got)
	}
	// Continue anyway passes every failed member, marked continued.
	skipped, err := r.Skip(107)
	if err != nil {
		t.Fatal(err)
	}
	if skipped.Current != 5 || !skipped.Records[2].Skipped || !skipped.Records[4].Skipped || skipped.Records[3].Skipped {
		t.Errorf("skip: at %d %+v", skipped.Current, skipped.Records[2:5])
	}
	// Send back to a member: the group's first step.
	back, err := r.SendBack("review", "look again", 107)
	if err != nil || back.Current != 2 || back.Feedback != "look again" {
		t.Errorf("send back: %v at %d", err, back.Current)
	}
	// Attempts used up turn a rework failure into a hard one.
	r = atChecks(t)
	r.Records[3].Attempts = 3
	r = r.memberFailed(3, "lint", "", true, testPolicy, 104)
	r = r.memberPassed(2, "", testPolicy, 104)
	r = r.memberPassed(4, "", testPolicy, 104)
	if r.State != StateFailed || !strings.HasPrefix(r.Error, "1 of 3 steps failed: Lint") {
		t.Errorf("max attempts: %s %q", r.State, r.Error)
	}
}

func TestGroupLimitHolds(t *testing.T) {
	r := atChecks(t)
	r = r.memberLimited(4, LimitAgent, "usage limit reached", policy{maxAttempts: 3, resumeAfter: 600}, 104)
	if r.State != StateRunning || r.Records[4].State != StepPending || r.Records[4].Attempts != 0 {
		t.Fatalf("limit while others run: %s %+v", r.State, r.Records[4])
	}
	if _, ok := r.Next(); ok {
		t.Fatal("a member a limit stopped was offered again")
	}
	r = r.memberPassed(2, "", testPolicy, 105)
	r = r.memberPassed(3, "", policy{maxAttempts: 3, resumeAfter: 600}, 106)
	if r.State != StatePaused || r.Hold == nil || r.Hold.Kind != LimitAgent || r.Hold.Until != 706 || r.Hold.Count != 1 {
		t.Fatalf("held: %s %+v", r.State, r.Hold)
	}
	r, err := r.Resume(107)
	if err != nil {
		t.Fatal(err)
	}
	r = start(t, r, 108)
	if got := states(r)[2:5]; !slices.Equal(got, []string{StepDone, StepDone, StepRunning}) {
		t.Errorf("resume starts only the held member: %v", got)
	}
	// A failure wins over a limit.
	f := atChecks(t)
	f = f.memberLimited(4, LimitBudget, "budget", testPolicy, 104)
	f = f.memberFailed(2, "boom", "", false, testPolicy, 105)
	f = f.memberPassed(3, "", testPolicy, 106)
	if f.State != StateFailed || f.Hold != nil || f.Records[4].Limit != "" {
		t.Errorf("failure and limit: %s %+v", f.State, f.Records[4])
	}
}

func TestGroupFallbackRestartsTheMember(t *testing.T) {
	r := atChecks(t)
	p := policy{maxAttempts: 3, fallback: "codex", available: []string{"claude", "codex"}}
	r = r.memberLimited(4, LimitAgent, "usage limit reached", p, 104)
	if _, ok := r.Next(); !ok || r.Records[4].Agent != "codex" {
		t.Fatalf("fallback: %+v", r.Records[4])
	}
	r = r.Started(105)
	if r.Records[4].State != StepRunning || r.Records[4].Exec != 6 || r.Records[2].Exec != 3 || r.memberAgent(4) != "codex" {
		t.Errorf("restarted: %+v", r.Records[2:5])
	}
	// A pause asked for meanwhile: the member waits and the group settles paused.
	r = atChecks(t)
	r, _ = r.Pause(104)
	r = r.memberLimited(4, LimitAgent, "usage limit reached", p, 105)
	if _, ok := r.Next(); ok {
		t.Fatal("started while a pause was asked for")
	}
	r = r.memberPassed(2, "", p, 106)
	r = r.memberPassed(3, "", p, 107)
	if r.State != StatePaused || r.Hold != nil {
		t.Errorf("paused: %s %+v", r.State, r.Hold)
	}
}

func TestGroupPauseStopInterrupt(t *testing.T) {
	r := atChecks(t)
	p, err := r.Pause(104)
	if err != nil || p.State != StateRunning || !p.Paused {
		t.Fatalf("pause while running: %s %v", p.State, err)
	}
	for _, m := range []int{2, 3, 4} {
		p = p.memberPassed(m, "", testPolicy, 105)
	}
	if p.State != StatePaused || p.Current != 5 {
		t.Errorf("after the group: %s at %d", p.State, p.Current)
	}
	s, err := r.memberPassed(3, "", testPolicy, 104).Stop("", 105)
	if err != nil || !slices.Equal(states(s)[2:5], []string{StepFailed, StepDone, StepFailed}) {
		t.Errorf("stop: %v %v", states(s), err)
	}
	i := r.memberPassed(3, "", testPolicy, 104).Interrupted(105)
	if i.State != StateFailed || !slices.Equal(states(i)[2:5], []string{StepFailed, StepDone, StepFailed}) || !i.Recheckable() == true && i.Records[4].Chat != "" {
		t.Errorf("interrupted: %s %v", i.State, states(i))
	}
	if retried, _ := i.Retry(106); !slices.Equal(states(start(t, retried, 107))[2:5], []string{StepRunning, StepDone, StepRunning}) {
		t.Errorf("retry after interrupt: %v", states(retried))
	}
}

func TestGroupRecheck(t *testing.T) {
	r := atChecks(t).withChat(4, "c1")
	r = r.memberPassed(2, "", testPolicy, 104)
	r = r.memberPassed(3, "", testPolicy, 104)
	r = r.memberFailed(4, reasonNoVerdict, "thinking", false, testPolicy, 105)
	if !r.Recheckable() || !slices.Contains(Actions(r), ActionRecheck) {
		t.Fatal("not recheckable")
	}
	if _, err := r.Rechecked("RESULT: PASS", 3, 106); err == nil {
		t.Error("Rechecked took a group")
	}
	again := r.RecheckedGroup(map[int]string{4: "still thinking"}, testPolicy, 106)
	if again.State != StateFailed || again.Records[4].State != StepFailed {
		t.Errorf("no verdict: %s", again.State)
	}
	passed := r.RecheckedGroup(map[int]string{4: "fine\nRESULT: PASS"}, testPolicy, 106)
	if passed.Current != 5 || passed.Records[4].State != StepDone || passed.Records[4].Skipped {
		t.Errorf("pass: at %d %+v", passed.Current, passed.Records[4])
	}
	back := r.RecheckedGroup(map[int]string{4: "bad\nRESULT: FAIL"}, testPolicy, 106)
	if back.Current != 1 || !strings.Contains(back.Feedback, "the review found problems") {
		t.Errorf("fail: at %d %q", back.Current, back.Feedback)
	}
}

func TestNotRun(t *testing.T) {
	// Outside a group: the run goes on, the start is not counted.
	steps := []Step{
		{ID: "code", Title: "Code", Kind: KindAgent, Text: "c"},
		{ID: "docs", Title: "Docs", Kind: KindReview, If: &Condition{Changed: []string{"docs/**"}}},
		{ID: "approve", Title: "Approve", Kind: KindGate},
	}
	r := NewRun("r1", "w", steps, "x", "claude", "/repo", 100)
	r = start(t, r, 101).Passed("RESULT: DONE", 102)
	r = start(t, r, 103).notRun(1, "no changed file matches docs/**", testPolicy, 104)
	if r.Current != 2 || !r.Records[1].NotRun || r.Records[1].Attempts != 0 || r.Records[1].State != StepDone || r.stepOutcome("docs") != OutcomeSkipped {
		t.Errorf("not run: at %d %+v", r.Current, r.Records[1])
	}
	if last := r.Log[len(r.Log)-1].Text; last != "Skipped Docs: no changed file matches docs/**" {
		t.Errorf("log %q", last)
	}
	// In a group it counts as passed.
	g := atChecks(t)
	g = g.notRun(4, "if Test continued: Test passed", testPolicy, 104)
	g = g.memberPassed(2, "", testPolicy, 105)
	g = g.memberPassed(3, "", testPolicy, 106)
	if g.Current != 5 {
		t.Errorf("group with a step not run: at %d", g.Current)
	}
	// A send-back clears it.
	back, err := start(t, r, 105).SendBack("code", "", 107)
	if err != nil {
		t.Fatal(err)
	}
	if back.Records[1].NotRun {
		t.Error("send-back kept NotRun")
	}
}

func TestStepOutcome(t *testing.T) {
	r := atChecks(t)
	r.Records[0].Skipped = true
	if r.stepOutcome("plan") != OutcomeContinued || r.stepOutcome("code") != OutcomePassed || r.stepOutcome("test") != "" {
		t.Errorf("outcomes %q %q %q", r.stepOutcome("plan"), r.stepOutcome("code"), r.stepOutcome("test"))
	}
}

func TestStepListJoinsGroups(t *testing.T) {
	r := atChecks(t)
	got := stepList(r, 4)
	if want := "1. Plan (done) · 2. Code (done) · 3. Test (script) + 4. Lint (script) + 5. Review (now) · 6. Approve (you)"; got != want {
		t.Errorf("stepList = %q", got)
	}
	p := stepPrompt(r, 4, true)
	if !strings.Contains(p, "Other steps run in this folder at the same time as this one (Test, Lint): files may change while you read.") ||
		!strings.Contains(p, `You are taking step 5 of 6, "Review"`) {
		t.Errorf("prompt %q", p)
	}
}

func TestPromptNamesFilesEarlierStepsLeft(t *testing.T) {
	steps := []Step{
		{ID: "plan", Title: "Plan", Kind: KindAgent, Text: "p", Artifacts: []string{"PLAN.md"}},
		{ID: "code", Title: "Code", Kind: KindAgent, Text: "c"},
	}
	r := NewRun("r1", "w", steps, "x", "claude", "/repo", 100)
	if p := StepPrompt(r, false); !strings.Contains(p, "leave these files in this folder (Flint checks them): PLAN.md.") || strings.Contains(p, promptFiles) {
		t.Errorf("first prompt %q", p)
	}
	r = start(t, r, 101)
	r.Records[0].Artifacts = []Artifact{{Path: "PLAN.md", Size: 3, SHA256: strings.Repeat("a", 64), Kept: true}}
	r = r.Passed("RESULT: DONE", 102)
	p := StepPrompt(r, true)
	if !strings.Contains(p, promptFiles+"\n- PLAN.md (from Plan)\n") {
		t.Errorf("second prompt %q", p)
	}
}

func TestTaskRunAtLastStepLooksAtTheGroup(t *testing.T) {
	steps := groupSteps()[:5] // the group ends the workflow
	r := NewRun("0123456789abcdef", "w", steps, "x", "claude", "/repo", 100)
	r.Task = "t1"
	for range 2 {
		r = start(t, r, 101).Passed("RESULT: DONE", 102)
	}
	e := &engine{runs: []Run{r}}
	if tr, _ := e.taskRun("t1"); !tr.AtLastStep {
		t.Error("a run at its last group is at its last step")
	}
}

func TestChatRunNamesTheStepAndItsApprovals(t *testing.T) {
	steps := []Step{
		{ID: "code", Title: "Code", Kind: KindAgent, Text: "c"},
		{ID: "ok", Title: "Your review", Kind: KindGate},
		{ID: "ship", Title: "Ship", Kind: KindAgent, Text: "s"},
	}
	r := start(t, NewRun("0123456789abcdef", "w", steps, "x", "claude", "/repo", 100), 101).WithChat("chat1").Passed("RESULT: DONE", 102)
	r, err := r.Started(103).Approve(104)
	if err != nil {
		t.Fatal(err)
	}
	e := &engine{runs: []Run{start(t, r, 105).WithChat("chat2")}}
	for chat, step := range map[string]string{"chat1": "Code", "chat2": "Ship"} {
		run, ok := e.chatRun(chat)
		if !ok || run.ID != "0123456789abcdef" || run.Workflow != "w" || run.Step != step {
			t.Errorf("chatRun(%s) = %+v, %v", chat, run, ok)
		}
		if len(run.Approvals) != 1 || run.Approvals[0].Step != "Your review" || run.Approvals[0].At != 104 {
			t.Errorf("approvals %+v", run.Approvals)
		}
	}
	for _, chat := range []string{"", "other"} {
		if run, ok := e.chatRun(chat); ok {
			t.Errorf("chatRun(%q) = %+v", chat, run)
		}
	}
}
