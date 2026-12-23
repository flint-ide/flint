package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as a fake debug adapter on stdio when
// FLINT_FAKE_DAP is set: it answers launch only after configurationDone (as
// debugpy does), stops at the first breakpoint and ends on continue. It
// checks the DAP order: configurationDone before launch fails. Modes: "ok";
// "eager" sends initialized before the initialize response; "fail" refuses
// launch; "conditions" supports conditions but no hit counts or logpoints,
// refuses the condition "bad(" and prints the lines it was sent.
func TestMain(m *testing.M) {
	if mode := os.Getenv("FLINT_FAKE_DAP"); mode != "" {
		fakeStdioAdapter(mode)
		os.Exit(0)
	}
	if mode := os.Getenv("FLINT_FAKE_DAP_SERVER"); mode != "" {
		fakeServer(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeStdioAdapter(mode string) {
	r := bufio.NewReader(os.Stdin)
	seq := 0
	send := func(m message) {
		seq++
		m.Seq = seq
		b, _ := json.Marshal(m)
		fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(b), b)
	}
	ok := true
	reply := func(req message, body any) {
		send(message{Type: "response", RequestSeq: req.Seq, Command: req.Command, Success: &ok, Body: mustJSON(body)})
	}
	var launch message
	launched := false
	line := 0
	var handshake []string // mode "record": the requests, sent back as output
	for {
		body, err := readMessage(r)
		if err != nil {
			return
		}
		var m message
		_ = json.Unmarshal(body, &m)
		entry := m.Command
		switch m.Command {
		case "setBreakpoints":
			var a struct {
				Source Source `json:"source"`
			}
			_ = json.Unmarshal(m.Arguments, &a)
			entry += ":" + a.Source.Path
		case "setExceptionBreakpoints":
			var a struct {
				Filters []string `json:"filters"`
			}
			_ = json.Unmarshal(m.Arguments, &a)
			entry += ":" + strings.Join(a.Filters, ",")
		}
		handshake = append(handshake, entry)
		switch m.Command {
		case "initialize":
			if mode == "eager" {
				send(message{Type: "event", Event: "initialized"})
			}
			reply(m, map[string]any{"supportsConfigurationDoneRequest": true, "supportsConditionalBreakpoints": mode == "conditions"})
			if mode != "eager" {
				send(message{Type: "event", Event: "initialized"})
			}
		case "launch":
			launched = true
			if mode == "fail" {
				f := false
				fmt.Fprintln(os.Stderr, "rdbg: cannot load script")
				send(message{Type: "response", RequestSeq: m.Seq, Command: m.Command, Success: &f, Message: "no such file"})
				continue
			}
			launch = m // answered after configurationDone
			send(message{Type: "event", Event: "output", Body: mustJSON(OutputEvent{Category: "console", Output: string(m.Arguments)})})
		case "setBreakpoints":
			var args struct {
				Breakpoints []SourceBreakpoint `json:"breakpoints"`
			}
			_ = json.Unmarshal(m.Arguments, &args)
			out := []Breakpoint{}
			sent := "sent:"
			for _, b := range args.Breakpoints {
				sent += fmt.Sprintf(" %d", b.Line)
				if b.Condition == "bad(" {
					out = append(out, Breakpoint{Message: "syntax error"})
					continue
				}
				out = append(out, Breakpoint{Verified: true, Line: b.Line})
				line = b.Line
			}
			if mode == "conditions" {
				send(message{Type: "event", Event: "output", Body: mustJSON(OutputEvent{Category: "console", Output: sent + "\n"})})
			}
			reply(m, map[string]any{"breakpoints": out})
		case "setExceptionBreakpoints":
			reply(m, nil)
		case "configurationDone":
			if !launched {
				f := false
				send(message{Type: "response", RequestSeq: m.Seq, Command: m.Command, Success: &f, Message: "configurationDone before launch"})
				continue
			}
			reply(m, nil)
			reply(launch, nil)
			if mode == "record" {
				send(message{Type: "event", Event: "output", Body: mustJSON(OutputEvent{Category: "console", Output: strings.Join(handshake, " ")})})
			}
			send(message{Type: "event", Event: "stopped", Body: mustJSON(StoppedEvent{Reason: "breakpoint", ThreadID: 1})})
		case "threads":
			reply(m, map[string]any{"threads": []Thread{{ID: 1, Name: "main"}}})
		case "stackTrace":
			reply(m, map[string]any{"stackFrames": []StackFrame{{ID: 7, Name: "main", Line: line, Source: &Source{Path: "/p/app.rb"}}}})
		case "continue":
			reply(m, nil)
			send(message{Type: "event", Event: "terminated"})
		case "disconnect":
			reply(m, nil)
			return
		default:
			f := false
			send(message{Type: "response", RequestSeq: m.Seq, Command: m.Command, Success: &f, Message: "unsupported"})
		}
	}
}

func fakeAdapterSpec(t *testing.T, mode string) Adapter {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	return Adapter{Argv: []string{exe}, Env: append(os.Environ(), "FLINT_FAKE_DAP="+mode), Dir: t.TempDir(), ID: "fake"}
}

func TestStartAdapterOverStdio(t *testing.T) { testStartAdapter(t, "ok") }

// An adapter that sends initialized before it answers initialize still gets
// launch before its configuration (Session.launch writes it first).
func TestStartAdapterWithEagerInitialized(t *testing.T) { testStartAdapter(t, "eager") }

func testStartAdapter(t *testing.T, mode string) {
	events := make(chan Event, 64)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := json.RawMessage(`{"script":"/p/app.rb","n":12345678901234567}`)
	s, err := StartAdapter(ctx, fakeAdapterSpec(t, mode), args, map[string][]SourceBreakpoint{"/p/app.rb": {{Line: 3}}}, func(e Event) { events <- e })
	must(t, err)
	defer s.Stop()

	out := waitEvent[OutputEvent](t, events, "output")
	if out.Output != string(args) {
		t.Errorf("launch arguments = %s, want %s", out.Output, args)
	}
	stop := waitEvent[StoppedEvent](t, events, "stopped")
	frames, err := s.StackTrace(ctx, stop.ThreadID, 20)
	must(t, err)
	if len(frames) != 1 || frames[0].Line != 3 {
		t.Fatalf("frames = %+v", frames)
	}
	must(t, s.Continue(ctx, stop.ThreadID))
	select {
	case <-s.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("adapter still running after terminated")
	}
}

func TestStartAdapterReportsLaunchFailureWithStderr(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := StartAdapter(ctx, fakeAdapterSpec(t, "fail"), nil, nil, func(Event) {})
	if err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("err = %v", err)
	}
}

func TestExtensionDebuggersSkipGoAndFirstWins(t *testing.T) {
	SetExtensionDebuggers([]ExtensionDebugger{
		{Type: "a", Languages: []string{"ruby", "go"}, Source: "me.a"},
		{Type: "b", Languages: []string{"ruby", "python"}, Source: "me.b"},
	})
	t.Cleanup(func() { SetExtensionDebuggers(nil) })
	if d, ok := ExtensionDebuggerFor("ruby"); !ok || d.Type != "a" {
		t.Errorf("ruby = %+v, %v", d, ok)
	}
	if d, ok := ExtensionDebuggerFor("python"); !ok || d.Type != "b" {
		t.Errorf("python = %+v, %v", d, ok)
	}
	if _, ok := ExtensionDebuggerFor("go"); ok {
		t.Error("an extension took over Go debugging")
	}
}

func TestHandshakeExceptionFiltersAndFileTypes(t *testing.T) {
	bps := map[string][]SourceBreakpoint{"/p/app.py": {{Line: 3}}, "/p/main.go": {{Line: 5}}}
	for _, tc := range []struct {
		name        string
		filters     []string
		files       []string
		want, never []string
	}{
		{
			name: "extension adapter: unchanged",
			want: []string{"launch", "setBreakpoints:/p/app.py", "setBreakpoints:/p/main.go"}, never: []string{"setExceptionBreakpoints"},
		},
		{
			name: "debugpy", filters: []string{"uncaught"}, files: PythonFiles,
			want: []string{"setBreakpoints:/p/app.py", "setExceptionBreakpoints:uncaught configurationDone"}, never: []string{"/p/main.go"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := make(chan Event, 64)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			a := fakeAdapterSpec(t, "record")
			a.ExceptionFilters, a.Files = tc.filters, tc.files
			s, err := StartAdapter(ctx, a, nil, bps, func(e Event) { events <- e })
			must(t, err)
			defer s.Stop()
			waitEvent[OutputEvent](t, events, "output") // the launch arguments
			log := waitEvent[OutputEvent](t, events, "output").Output
			for _, w := range tc.want {
				if !strings.Contains(log, w) {
					t.Errorf("handshake %q lacks %q", log, w)
				}
			}
			for _, n := range tc.never {
				if strings.Contains(log, n) {
					t.Errorf("handshake %q has %q", log, n)
				}
			}
			// launch goes out alongside the breakpoints (the fake sends
			// initialized at once), so only the ends have a fixed place.
			if !strings.HasPrefix(log, "initialize ") || !strings.HasSuffix(log, " configurationDone") {
				t.Errorf("handshake %q is out of order", log)
			}
		})
	}
}

func TestForFiles(t *testing.T) {
	bps := map[string][]SourceBreakpoint{"/a.py": {{Line: 1}}, "/b.TS": {{Line: 2}}, "/c.go": {{Line: 3}}}
	for _, tc := range []struct {
		exts []string
		want []string
	}{
		{nil, []string{"/a.py", "/b.TS", "/c.go"}},
		{PythonFiles, []string{"/a.py"}},
		{JSFiles, []string{"/b.TS"}},
	} {
		got := ForFiles(bps, tc.exts)
		if len(got) != len(tc.want) {
			t.Errorf("ForFiles(%v) = %v", tc.exts, got)
		}
		for _, p := range tc.want {
			if _, ok := got[p]; !ok {
				t.Errorf("ForFiles(%v) lacks %s", tc.exts, p)
			}
		}
	}
}
