package dap

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCapabilitiesRefusal(t *testing.T) {
	all := capabilities{Conditional: true, HitConditional: true, LogPoints: true}
	for _, tc := range []struct {
		name string
		caps capabilities
		bp   SourceBreakpoint
		want string // part of the reason; "" when it is sent
	}{
		{"plain needs nothing", capabilities{}, SourceBreakpoint{Line: 1}, ""},
		{"all supported", all, SourceBreakpoint{Line: 1, Condition: "x", HitCondition: "> 2", LogMessage: "{x}"}, ""},
		{"condition", capabilities{HitConditional: true, LogPoints: true}, SourceBreakpoint{Condition: "x"}, "conditions"},
		{"hit condition", capabilities{Conditional: true, LogPoints: true}, SourceBreakpoint{HitCondition: "2"}, "hit counts"},
		{"log message", capabilities{Conditional: true, HitConditional: true}, SourceBreakpoint{LogMessage: "hi"}, "logpoints"},
		{"a logpoint with a condition needs both", capabilities{LogPoints: true}, SourceBreakpoint{LogMessage: "hi", Condition: "x"}, "conditions"},
	} {
		got := tc.caps.refusal(tc.bp)
		if (got == "") != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: refusal = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// rejectedAfter collects events until one named stop: the last
// EventBreakpoints body and the console text.
func rejectedAfter(t *testing.T, events <-chan Event, stop string) (RejectedBreakpoints, string) {
	t.Helper()
	var last RejectedBreakpoints
	var console strings.Builder
	for {
		e := next(t, events)
		switch e.Name {
		case EventBreakpoints:
			last = RejectedBreakpoints{}
			must(t, json.Unmarshal(e.Body, &last))
		case "output":
			var o OutputEvent
			_ = json.Unmarshal(e.Body, &o)
			console.WriteString(o.Output)
		}
		if e.Name == stop {
			return last, console.String()
		}
	}
}

// What an adapter doesn't support isn't sent, what it refuses is reported, and
// the answers keep their places.
func TestBreakpointsTheAdapterDoesNotSet(t *testing.T) {
	events := make(chan Event, 64)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const file = "/p/app.rb"
	bps := []SourceBreakpoint{{Line: 2, LogMessage: "x is {x}"}, {Line: 3, Condition: "bad("}, {Line: 4, Condition: "x > 1", HitCondition: "2"}, {Line: 5}}
	s, err := StartAdapter(ctx, fakeAdapterSpec(t, "conditions"), nil, map[string][]SourceBreakpoint{file: bps}, func(e Event) { events <- e })
	must(t, err)
	defer s.Stop()

	got, console := rejectedAfter(t, events, "stopped")
	if got.Path != file || len(got.Rejected) != 3 {
		t.Fatalf("rejected = %+v", got)
	}
	for i, want := range []struct {
		line int
		text string
	}{{2, "logpoints"}, {3, "syntax error"}, {4, "hit counts"}} {
		if r := got.Rejected[i]; r.Line != want.line || !strings.Contains(r.Message, want.text) {
			t.Errorf("rejected[%d] = %+v, want line %d, %q", i, r, want.line, want.text)
		}
	}
	if !strings.Contains(console, "sent: 3 5\n") || !strings.Contains(console, "Breakpoint app.rb:3 isn't set: syntax error") {
		t.Errorf("console = %q", console)
	}

	// The same breakpoints one line down (an edit above them): the answers match
	// by index and the console isn't told again.
	for i := range bps {
		bps[i].Line++
	}
	answer, err := s.SetBreakpoints(ctx, file, bps)
	must(t, err)
	if len(answer) != 4 || answer[0].Verified || answer[1].Verified || answer[2].Verified || !answer[3].Verified {
		t.Errorf("answer = %+v", answer)
	}
	must(t, s.Continue(ctx, 1))
	got, console = rejectedAfter(t, events, "terminated")
	if len(got.Rejected) != 3 || got.Rejected[0].Line != 3 || strings.Contains(console, "isn't set") {
		t.Errorf("after the move: %+v, console %q", got, console)
	}
}

// js-debug answers "unbound" for every breakpoint until its script loads: that
// is no refusal.
func TestServerAdapterProvisionalAnswersAreNotRejections(t *testing.T) {
	s := newSession()
	s.lenient = true
	events := make(chan Event, 8)
	s.onEvent = func(e Event) { events <- e }
	c, _ := fakeAdapter(t, func(message) (any, string) {
		return map[string]any{"breakpoints": []Breakpoint{{ID: 1, Message: "Unbound breakpoint"}}}, ""
	})
	c.caps.Store(&capabilities{Conditional: true})
	out, err := s.setBreakpoints(context.Background(), c, "/p/a.js", []SourceBreakpoint{{Line: 1, Condition: "x"}})
	must(t, err)
	if len(out) != 1 || out[0].Verified || out[0].ID != 1 {
		t.Errorf("answer = %+v", out)
	}
	var body RejectedBreakpoints
	e := next(t, events)
	must(t, json.Unmarshal(e.Body, &body))
	if e.Name != EventBreakpoints || len(body.Rejected) != 0 {
		t.Errorf("event = %s %+v", e.Name, body)
	}
}

// TestDelveConditions checks real dlv: a condition, a hit count and a
// logpoint do what they say, and a condition it can't parse is reported.
func TestDelveConditions(t *testing.T) {
	dlv, err := exec.LookPath("dlv")
	if err != nil {
		t.Skip("dlv not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module demo\n\ngo 1.22\n"), 0o644))
	main := filepath.Join(dir, "main.go")
	source := strings.Replace(program, "count := 3", "count := 6", 1)
	source = strings.Replace(source, "\t\tfmt.Println(greeting, i)\n", "\t\tfmt.Println(greeting, i)\n\t\tfmt.Print()\n\t\tfmt.Print()\n\t\tfmt.Print()\n", 1)
	must(t, os.WriteFile(main, []byte(source), 0o644))
	events := make(chan Event, 256)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := StartDelve(ctx, dlv, os.Environ(), LaunchConfig{Mode: "debug", Program: dir, Cwd: dir}, map[string][]SourceBreakpoint{main: {
		{Line: 12, Condition: "i >"},
		{Line: 9, Condition: "i == 2"},
		{Line: 10, HitCondition: "== 5"},
		{Line: 11, LogMessage: "seen {i}"},
	}}, func(e Event) { events <- e })
	if err != nil && strings.Contains(err.Error(), "stub exited") {
		t.Skipf("dlv cannot debug on this machine: %v", err)
	}
	must(t, err)
	defer s.Stop()

	rejected, console := rejectedAfter(t, events, "stopped")
	if len(rejected.Rejected) != 1 || rejected.Rejected[0].Line != 12 || !strings.Contains(console, "main.go:12 isn't set: ") {
		t.Errorf("rejected = %+v, console %q", rejected, console)
	}
	at := func(wantLine int, wantI string) {
		t.Helper()
		frames, err := s.StackTrace(ctx, 1, 1)
		must(t, err)
		v, err := s.Evaluate(ctx, "i", frames[0].ID)
		must(t, err)
		if frames[0].Line != wantLine || v.Result != wantI {
			t.Errorf("stopped at line %d with i = %s, want line %d, i = %s", frames[0].Line, v.Result, wantLine, wantI)
		}
	}
	at(9, "2")
	corrected, err := s.SetBreakpoints(ctx, main, []SourceBreakpoint{
		{Line: 12, Condition: "i == 3"}, {Line: 10, HitCondition: "== 5"}, {Line: 11, LogMessage: "seen {i}"},
	})
	must(t, err)
	if !corrected[0].Verified {
		t.Errorf("corrected condition: %+v", corrected[0])
	}
	must(t, s.Continue(ctx, 1))
	_, corrections := rejectedAfter(t, events, "stopped")
	console += corrections
	at(12, "3")
	must(t, s.Continue(ctx, 1))
	_, more := rejectedAfter(t, events, "stopped")
	at(10, "4")
	must(t, s.Continue(ctx, 1))
	_, rest := rejectedAfter(t, events, "terminated")
	if all := console + more + rest; !strings.Contains(all, "seen 0") || !strings.Contains(all, "seen 5") {
		t.Errorf("logpoint output missing: %q", all)
	}
}
