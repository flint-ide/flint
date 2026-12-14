package run

import (
	"strings"
	"testing"

	"flint/internal/runner"
	"flint/internal/testrun"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/shell"
)

func TestFailedTestsPrompt(t *testing.T) {
	one := testrun.Node{Name: "A", Test: "TestA", Output: "got 1\nwant 2\n\n", Location: &testrun.Location{Path: "/r/p/x_test.go", Line: 7}}
	want := "Make this failing test pass (fix the code, or the test if it is wrong):\n\n- TestA (p/x_test.go:7)\n\n```\ngot 1\nwant 2\n```"
	if got := FailedTestsPrompt([]testrun.Node{one}, "/r"); got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	long := testrun.Node{Name: "B", Output: strings.Repeat("x\n", 50)}
	many := []testrun.Node{long}
	for range 11 {
		many = append(many, testrun.Node{Name: "C"})
	}
	got := FailedTestsPrompt(many, "")
	if !strings.HasPrefix(got, "Make these 12 failing tests pass") || !strings.Contains(got, "- B\n\n(last 40 lines)\n```") ||
		!strings.HasSuffix(got, "- C\n\n…and 2 more failed.") {
		t.Error(got)
	}
}

func TestFixFailedTestsWithAgent(t *testing.T) {
	s, h, a, f := setup(t)
	var asks []agentreq.AskRequest
	h.Do(func() { shell.Subscribe(s.Bus, func(r agentreq.AskRequest) { asks = append(asks, r) }) })
	h.Do(func() {
		if s.Commands.Run("test.fixWithAgent") {
			t.Error("ran without failures")
		}
		a.RunTestsInFile("/r/p/x_test.go")
	})
	h.Eventually(t, func() bool { return len(f.called("StartTests")) == 1 })
	failed := node("A", "p", testrun.KindTest, testrun.Failed, "TestA", "/r/p")
	failed.Output, failed.Location = "boom", &testrun.Location{Path: "/r/p/x_test.go", Line: 9}
	h.Do(func() {
		s.Bus.Publish(Event{ID: "id1", Tests: []testrun.Node{node("p", "", testrun.KindPackage, testrun.Failed, "", "/r/p"), failed}})
		s.Bus.Publish(Event{ID: "id1", Exit: &runner.Result{Code: 1}})
	})
	h.Eventually(t, func() bool { return a.hasFailures() })
	h.Do(func() {
		if !s.Commands.Run("test.fixWithAgent") {
			t.Error("test.fixWithAgent did not run")
		}
	})
	h.Eventually(t, func() bool { return len(asks) == 1 })
	r := asks[0]
	if r.Prompt != FailedTestsPrompt([]testrun.Node{failed}, "/r") || r.Root != "/r" || r.Send ||
		len(r.Attachments) != 1 || r.Attachments[0].Path != "/r/p/x_test.go" || r.Attachments[0].StartLine != 9 || r.Attachments[0].EndLine != 9 {
		t.Errorf("%+v", r)
	}
}
