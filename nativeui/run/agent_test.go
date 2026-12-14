package run

import (
	"strings"
	"testing"

	"flint/internal/runconfig"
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

func TestOutputLines(t *testing.T) {
	in := "\r\n\x1b[32mok\x1b[0m  \r\n\x1b]0;title\x07 10%\r 50%\r100%\r\n\rlast\t\x01\n\n"
	if got := OutputLines(in); strings.Join(got, "|") != "ok|100%|last" {
		t.Errorf("%q", got)
	}
	if got := OutputTail(strings.Repeat("a\n", 5)+strings.Repeat("y", 600), 2); got != "a\n"+strings.Repeat("y", 500)+"…" {
		t.Errorf("%q", got)
	}
}

func TestRunExitPrompt(t *testing.T) {
	c := runconfig.Config{Type: runconfig.TypeGo, Package: "./cmd/srv", BuildFlags: []string{"-race"}, Args: []string{"--port", "8080", "a b"}, Before: "make gen"}
	if got := DescribeRunCommand(c); got != "make gen && go run -race ./cmd/srv --port 8080 'a b'" {
		t.Errorf("%q", got)
	}
	if got := DescribeRunCommand(runconfig.Config{Type: runconfig.TypeNpm, Script: "dev", Args: []string{"x"}}); got != "npm run dev -- x" {
		t.Errorf("%q", got)
	}
	if got := DescribeRunCommand(runconfig.Config{Type: runconfig.TypeCommand, Command: "ls -l | wc"}); got != "ls -l | wc" {
		t.Errorf("%q", got)
	}
	r := testrun.Request{Lang: "go", Dirs: []string{"/r/internal/db", "/r"}, Tests: []string{"TestA"}}
	if got := DescribeTestRequest(r, "/r"); got != "Go tests in internal/db, /r (TestA)" {
		t.Errorf("%q", got)
	}
	got := RunExitPrompt(RunExitInfo{Title: "Server", Kind: "config", Command: "go run .", Cwd: "/r/cmd", EnvNames: []string{"A", "B"},
		Exit: runner.Result{Code: 2}, Output: "boom\n"}, "/r")
	want := "`Server` failed (it exited with code 2). Find out why and fix it:\n\nCommand (in cmd):\n\n```sh\ngo run .\n```\n\n" +
		"The configuration sets these environment variables (values not shown): A, B\n\nOutput:\n\n```\nboom\n```"
	if got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	got = RunExitPrompt(RunExitInfo{Title: "Tests", Kind: "tests", Command: "Go tests in p", Exit: runner.Result{Signal: "SIGSEGV"},
		Output: strings.Repeat("l\n", 81)}, "/r")
	if !strings.HasPrefix(got, "The test run (Go tests in p) was killed by SIGSEGV before any test reported a failure.") ||
		!strings.Contains(got, "Output (last 80 lines):") {
		t.Error(got)
	}
	if got := RunExitPrompt(RunExitInfo{Title: "X", Kind: "config", Cwd: "/r/", Exit: runner.Result{Code: -1, Error: "no such file"}}, "/r"); got !=
		"`X` failed (it failed to start: no such file). Find out why and fix it:\n\nCommand:\n\n```sh\n\n```\n\nIt printed nothing." {
		t.Errorf("%q", got)
	}
}

func TestFixRunExitWithAgent(t *testing.T) {
	s, h, a, f := setup(t)
	var asks []agentreq.AskRequest
	h.Do(func() { shell.Subscribe(s.Bus, func(r agentreq.AskRequest) { asks = append(asks, r) }) })
	key := ConfigKey("/r", "srv")
	h.Do(func() { s.Commands.Run("run.selected") })
	h.Eventually(t, func() bool { return len(f.called("Start ")) == 1 })
	h.Do(func() {
		if s.Commands.Run("run.fixExitWithAgent") {
			t.Error("offered while running")
		}
		s.Bus.Publish(Event{ID: "id1", Data: []byte("\x1b[31mpanic: boom\x1b[0m\r\n")})
		s.Bus.Publish(Event{ID: "id1", Exit: &runner.Result{Code: 2}})
	})
	h.Eventually(t, func() bool { return a.sessions[key] != nil && !a.sessions[key].running })
	h.Do(func() {
		if !s.Commands.Run("run.fixExitWithAgent") {
			t.Error("run.fixExitWithAgent did not run")
		}
	})
	h.Eventually(t, func() bool { return len(asks) == 1 })
	r := asks[0]
	if r.Root != "/r" || r.Send || !strings.HasPrefix(r.Prompt, "`Server` failed (it exited with code 2).") ||
		!strings.Contains(r.Prompt, "go run ./cmd/srv") || !strings.HasSuffix(r.Prompt, "Output:\n\n```\npanic: boom\n```") {
		t.Errorf("%+v", r)
	}
	// ⌥-click on the toolbar's button sends it right away.
	h.Do(func() { a.FixRunExitWithAgent(key, true) })
	h.Eventually(t, func() bool { return len(asks) == 2 && asks[1].Send })
	// Stopped by the user: nothing to fix.
	h.Do(func() {
		a.sessions[key].exit = &runner.Result{Code: -1, Stopped: true}
		if s.Commands.Run("run.fixExitWithAgent") {
			t.Error("offered for a stopped run")
		}
		a.FixRunExitWithAgent(key, false)
		if !strings.Contains(strings.Join(s.Toasts(), "|"), "The last run did not fail") {
			t.Error(s.Toasts())
		}
	})
}
