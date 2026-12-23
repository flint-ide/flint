package progress

import (
	"fmt"
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
)

func run(cmd, out string) Call {
	return Call{Kind: as.ToolExecute, Title: "Run: " + cmd, Input: cmd, Output: out}
}

func fails(cmd, out string) Call {
	c := run(cmd, out)
	c.Failed = true
	return c
}

func read(name string) Call {
	return Call{Kind: as.ToolRead, Title: "Read " + name, Input: name, Output: "x"}
}

var edit = Call{Kind: as.ToolEdit, Title: "Edit a.go", Input: "a.go", Output: "ok"}

func goFail(test, detail string, seconds float64) string {
	return fmt.Sprintf("ok  \tx/ok\t%.3fs\n--- FAIL: %s (%.2fs)\n    a_test.go:%d: %s\nFAIL\nFAIL\tx/a\t%.3fs\nFAIL", seconds, test, seconds, int(seconds*100), detail, seconds)
}

// times is n calls of f, each followed by the calls of between.
func times(n int, f func(i int) Call, between ...Call) []Call {
	var out []Call
	for i := range n {
		out = append(append(out, f(i)), between...)
	}
	return out
}

func always(c Call) func(int) Call { return func(int) Call { return c } }

func TestRepeats(t *testing.T) {
	for _, tc := range []struct {
		name  string
		calls []Call
		want  string
	}{
		{"four times is not enough", times(4, always(run("go vet ./x", "ok"))), ""},
		{"the same command, the same result", times(6, always(run("go vet ./x", "ok"))), "ran `go vet ./x` 6 times with the same result"},
		{"a different result each time", times(9, func(i int) Call { return run("go vet ./x", fmt.Sprint(i)) }), ""},
		{"the last result is another one", append(times(6, always(run("go vet ./x", "a"))), run("go vet ./x", "b")), ""},
		{"with an edit in between it is checking", times(9, always(run("go vet ./x", "ok")), edit), ""},
		{"with another command in between", times(9, always(run("cat log.txt", "ok")), run("make", "built")), ""},
		{"only the times and the tail differ", times(5, func(i int) Call {
			return run([]string{"npm run lint 2>&1 | tail -20", "npm run lint | head -n 5", "npm run lint"}[i%3], fmt.Sprintf("\x1b[32mdone\x1b[0m in %d.2s at 2026-11-0%dT10:00:00Z", i, i+1))
		}), "ran `npm run lint` 5 times with the same result"},
		{"a test that keeps failing, after every edit", times(5, func(i int) Call {
			return fails("cd /w && go test ./a", goFail("TestLimit", "got 1, want 2", float64(i)/10))
		}, edit, read("a.go")),
			"ran `go test ./a` 5 times: TestLimit failed the same way each time"},
		{"a test that fails in another way", times(9, func(i int) Call {
			return fails("go test ./a", goFail("TestLimit", fmt.Sprintf("got %d, want 2", i), 0.1))
		}, edit), ""},
		{"a time that is the result", times(9, func(i int) Call {
			return fails("go test ./a", goFail("TestFast", fmt.Sprintf("took %dms, want 20ms", 90-i), 0.1))
		}, edit), ""},
		{"fewer failures each time", times(9, func(i int) Call { return fails("cargo test", fmt.Sprintf("result (%d failed) in 0.%ds", 20-i, i)) }, edit), ""},
		{"two tests", times(5, always(fails("npm test", "not ok 1 - a\nnot ok 2 - b\n")), edit), "ran `npm test` 5 times: a and 1 more failed the same way each time"},
		{"a build that keeps failing", times(5, always(fails("make", "a.c:3: error: x")), edit), "ran `make` 5 times: it failed the same way each time"},
		{"a failure without a word", times(9, always(fails("grep -rn TODO src", "")), edit), ""},
		{"fixed", append(times(6, always(fails("make", "error")), edit), run("make", "ok")), ""},
		{"left alone since", append(times(6, always(fails("make", "error"))), times(forget+1, func(i int) Call { return read(fmt.Sprint(i)) })...), ""},
		{"waiting for CI", times(20, always(run("sleep 30; gh run view 12", "in progress"))), ""},
		{"asking a server until it is up", times(20, always(fails("curl -s localhost:80", "connection refused"))), ""},
		{"polling a background job", times(20, always(Call{Kind: as.ToolExecute, Title: "BashOutput", Input: `{"id":1}`, Output: ""})), ""},
		{"polling with a tool", times(20, always(Call{Kind: as.ToolOther, Title: "flint.wait_for_agent", Input: "{}", Output: "running"})), ""},
		{"the same file", times(5, always(read("a.go"))), "did “Read a.go” 5 times with the same result"},
		{"many files", times(60, func(i int) Call { return read(fmt.Sprint(i, ".go")) }), ""},
		{"an edit that does not apply", times(5, always(Call{Kind: as.ToolEdit, Title: "Edit a.go", Input: "x", Output: "string not found", Failed: true})), "did “Edit a.go” 5 times: it failed the same way each time"},
		{"credentials stay out", times(5, always(run("deploy --token ghp_0123456789abcdefghijklmnopqrstuvwxyzAB", "ok"))), "ran `deploy --token [github token]` 5 times with the same result"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var w Watch
			now := time.Unix(0, 0)
			for _, c := range tc.calls {
				now = now.Add(time.Second)
				w.Ended(c, now)
			}
			if s, _ := w.Signal(); s.Text != tc.want {
				t.Errorf("got  %q\nwant %q", s.Text, tc.want)
			}
		})
	}
}

// One episode keeps its start while its count goes on; a new one has a new.
func TestEpisodes(t *testing.T) {
	var w Watch
	now := time.Unix(0, 0)
	step := func(c Call, n int) time.Time {
		for range n {
			now = now.Add(time.Second)
			w.Ended(c, now)
		}
		s, _ := w.Signal()
		return s.Since
	}
	first := step(run("make", "ok"), 5)
	if first.IsZero() || step(run("make", "ok"), 3) != first {
		t.Error("the episode should go on")
	}
	if !step(edit, 1).IsZero() {
		t.Error("an edit ends it")
	}
	if again := step(run("make", "ok"), 5); again.IsZero() || again == first {
		t.Error("a new episode")
	}
}

func TestNothingChanged(t *testing.T) {
	type step struct {
		calls int
		every time.Duration
		c     Call // zero: reads of different files
		state string
	}
	reads := func(n int, state string) step { return step{n, 30 * time.Second, Call{}, state} }
	for _, tc := range []struct {
		name  string
		role  bool
		steps []step
		want  string
	}{
		{"reading a lot at the start", true, []step{reads(70, "a")}, ""},
		{"for long", true, []step{reads(85, "a")}, "changed no file in 20 minutes and 40 tool calls"},
		{"and longer", true, []step{reads(125, "a")}, "changed no file in 40 minutes and 80 tool calls"},
		{"a chat that is asked questions", false, []step{reads(200, "a")}, ""},
		{"an edit", true, []step{reads(85, "a"), {1, time.Second, edit, "b"}, reads(70, "b")}, ""},
		{"changed by a command", true, []step{reads(45, "a"), reads(60, "b")}, ""},
		{"and nothing after that", true, []step{reads(45, "a"), reads(100, "b")}, "changed no file in 20 minutes and 40 tool calls"},
		{"many calls in a short time", true, []step{{300, time.Second, Call{}, "a"}}, ""},
		{"few calls over a long time", true, []step{{35, time.Hour, Call{}, "a"}}, ""},
		{"waiting for a long build", true, []step{{200, time.Minute, run("sleep 60", ""), "a"}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := Watch{ChangesCode: tc.role}
			now, seen, n := time.Unix(0, 0), "", 0
			for _, s := range tc.steps {
				for range s.calls {
					now = now.Add(s.every)
					n++
					c := s.c
					if c.Title == "" {
						c = read(fmt.Sprint(n))
					}
					if look := w.Ended(c, now); look > 0 {
						w.Looked(look, seen == s.state, now)
						seen = s.state
					}
				}
			}
			if s, _ := w.Signal(); s.Text != tc.want {
				t.Errorf("got  %q\nwant %q", s.Text, tc.want)
			}
		})
	}
}

// A look that an edit overtook, or that failed, says nothing.
func TestLateLook(t *testing.T) {
	look := func(w *Watch, now time.Time) (int, time.Time) {
		for i := 0; ; i++ {
			now = now.Add(time.Minute)
			if l := w.Ended(read(fmt.Sprint(i)), now); l > 0 {
				return l, now
			}
		}
	}
	w := Watch{ChangesCode: true}
	l, now := look(&w, time.Unix(0, 0))
	w.Looked(l, false, now)
	l, now = look(&w, now)
	w.Ended(edit, now)
	w.Looked(l, true, now)
	if s, ok := w.Signal(); ok {
		t.Errorf("after an edit: %+v", s)
	}
	l, now = look(&w, now)
	w.LookFailed(l, now)
	l, now = look(&w, now)
	w.Looked(l, true, now)
	if s, ok := w.Signal(); ok {
		t.Errorf("nothing to compare with after a failed look: %+v", s)
	}
}

func TestCallsJoinUpdates(t *testing.T) {
	var c Calls
	if _, ok := c.Observe(&as.ToolCall{ID: "1", Kind: as.ToolExecute, Title: "Run: make", Input: "make", Status: as.StatusPending}); ok {
		t.Error("ended at its start")
	}
	if _, ok := c.Observe(&as.ToolCall{ID: "1", Output: "part"}); ok {
		t.Error("ended by output")
	}
	got, ok := c.Observe(&as.ToolCall{ID: "1", Status: as.StatusFailed, Output: "all"})
	if want := fails("make", "all"); !ok || got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if _, ok := c.Observe(&as.ToolCall{ID: "1", Status: as.StatusCompleted}); ok {
		t.Error("ended twice")
	}
	if got, ok := c.Observe(&as.ToolCall{ID: "2", Kind: as.ToolRead, Title: "Read a", Status: as.StatusCompleted}); !ok || got.Title != "Read a" {
		t.Error("a call that comes complete")
	}
	for i := range 3 * maxOpen {
		c.Observe(&as.ToolCall{ID: fmt.Sprint("x", i), Title: "t"})
	}
	if len(c.open) != maxOpen || len(c.order) != maxOpen {
		t.Errorf("%d open calls kept", len(c.open))
	}
}

func BenchmarkEnded(b *testing.B) {
	c := fails("go test ./...", strings.Repeat("ok  \tflint/internal/x\t0.412s\n", 500)+goFail("TestLimit", "got 1", 0.1))
	var w Watch
	for range b.N {
		w.Ended(c, time.Unix(0, 0))
	}
}

func TestTestRun(t *testing.T) {
	for _, tc := range []struct {
		call        Call
		ran, failed bool
		names       string
	}{
		{run("go test ./...", "ok  \tx\t0.1s"), true, false, ""},
		{run("cd web && CI=1 npm test 2>&1 | tail -5", "ok"), true, false, ""},
		{run("npm run test:unit", "ok"), true, false, ""},
		{run("go vet ./... && go test ./a", goFail("TestLimit", "x", 0.1)), true, true, "TestLimit"},
		{fails("python -m pytest -q", "boom"), true, true, ""},
		{run("./gradlew :app:test --info", "BUILD SUCCESSFUL"), false, false, ""},
		{run("./gradlew clean test", "BUILD SUCCESSFUL"), true, false, ""},
		{run("make check", ""), true, false, ""},
		{run("node --import tsx --test", ""), true, false, ""},
		{run("grep -rn 'go test' docs", ""), false, false, ""},
		{run("cat test/pytest.ini", ""), false, false, ""},
		{run("npm run testimonials", ""), false, false, ""},
		{run("npm install jest", ""), false, false, ""},
		{read("go test ./..."), false, false, ""},
	} {
		ran, failed, names := TestRun(tc.call)
		if ran != tc.ran || failed != tc.failed || strings.Join(names, ",") != tc.names {
			t.Errorf("%s: got %v %v %v", tc.call.Input, ran, failed, names)
		}
	}
}
