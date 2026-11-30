//go:build unix

package remotecode

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"flint/internal/remoteproto"
)

// events are the dap.event notifications so far, in order.
func (r *rig) events() []remoteproto.DebugEvent {
	var out []remoteproto.DebugEvent
	for _, raw := range r.notesOf(remoteproto.NotifyDapEvent) {
		var ev remoteproto.DebugEvent
		_ = json.Unmarshal(raw, &ev)
		out = append(out, ev)
	}
	return out
}

func (r *rig) waitEvent(name string) remoteproto.DebugEvent {
	r.t.Helper()
	var found remoteproto.DebugEvent
	eventually(r.t, "the "+name+" event", func() bool {
		for _, ev := range r.events() {
			if ev.Name == name {
				found = ev
				return true
			}
		}
		return false
	})
	return found
}

func (r *rig) startDebug(session string, bps map[string][]remoteproto.BreakpointLine) error {
	r.t.Helper()
	var res remoteproto.DebugStartResult
	err := r.call(remoteproto.MethodDapStart, remoteproto.DebugStartParams{Folder: r.folder, Session: session, Config: "py", Breakpoints: bps}, &res)
	if err == nil && res.Adapter != "debugpy" {
		r.t.Errorf("adapter = %q", res.Adapter)
	}
	return err
}

func TestDebugSessionEndToEnd(t *testing.T) {
	r := newRig(t, options{trusted: true})
	var cfgs remoteproto.RunConfigsResult
	if err := r.call(remoteproto.MethodRunConfigs, remoteproto.DocRef{Folder: r.folder}, &cfgs); err != nil || len(cfgs.Configs) != 1 || cfgs.Configs[0].Debug != "debugpy" {
		t.Fatalf("run.configs = %+v, %v", cfgs, err)
	}
	if err := r.startDebug("s1", map[string][]remoteproto.BreakpointLine{"app.py": {{Line: 3}}}); err != nil {
		t.Fatal(err)
	}
	// The adapter got the absolute path of the folder's file, not the relative one.
	if !r.logHas("dap setBreakpoints " + r.folder + "/app.py 3") {
		t.Errorf("the adapter's log: %v", r.logLines())
	}
	stop := r.waitEvent("stopped")
	var sb remoteproto.StoppedBody
	_ = json.Unmarshal(stop.Body, &sb)
	if sb.Reason != "breakpoint" || sb.ThreadID != 1 || !sb.AllThreadsStopped {
		t.Errorf("stopped = %+v", sb)
	}
	// Only the typed fields cross: no "secret", no hit ids, no source of an output event.
	for _, ev := range r.events() {
		if strings.Contains(string(ev.Body), "secret") || strings.Contains(string(ev.Body), "hitBreakpointIds") || strings.Contains(string(ev.Body), "/etc/passwd") {
			t.Errorf("an untyped field crossed: %s %s", ev.Name, ev.Body)
		}
		if ev.Name == "telemetry" || ev.Name == "weird" {
			t.Errorf("event %q was relayed", ev.Name)
		}
	}
	// The first events are the daemon's own console line, then the program's output.
	var out []string
	for _, ev := range r.events() {
		if ev.Name == "output" {
			var o remoteproto.OutputBody
			_ = json.Unmarshal(ev.Body, &o)
			out = append(out, o.Output)
		}
	}
	if len(out) < 2 || out[0] != "Starting py\n" || out[1] != "hello from the program\n" {
		t.Errorf("output = %q", out)
	}
	for i, ev := range r.events() {
		if ev.Seq != uint64(i+1) || ev.Session != "s1" {
			t.Errorf("event %d = %+v (numbered in order, for the session)", i, ev)
		}
	}

	var stack remoteproto.StackResult
	if err := r.call(remoteproto.MethodDapStack, remoteproto.ThreadParams{Session: "s1", Thread: 1}, &stack); err != nil || len(stack.Frames) != 3 {
		t.Fatalf("stack = %+v, %v", stack, err)
	}
	if f := stack.Frames[0]; f.Path != "app.py" || f.Line != 3 || f.Name != "main" {
		t.Errorf("frame 0 = %+v", f)
	}
	for _, f := range stack.Frames[1:] {
		if f.Path != "" || f.Name == "" {
			t.Errorf("a frame outside the folder keeps its name and loses its path: %+v", f)
		}
	}
	var scopes remoteproto.ScopesResult
	if err := r.call(remoteproto.MethodDapScopes, remoteproto.FrameParams{Session: "s1", Frame: 1}, &scopes); err != nil || len(scopes.Scopes) != 1 || scopes.Scopes[0].Ref != 10 {
		t.Fatalf("scopes = %+v, %v", scopes, err)
	}
	var vars remoteproto.VariablesResult
	if err := r.call(remoteproto.MethodDapVariables, remoteproto.RefParams{Session: "s1", Ref: 10}, &vars); err != nil || len(vars.Variables) != 1 || vars.Variables[0].Value != "42" {
		t.Fatalf("variables = %+v, %v", vars, err)
	}
	var ev remoteproto.EvaluateResult
	if err := r.call(remoteproto.MethodDapEvaluate, remoteproto.EvaluateParams{Session: "s1", Expression: "x+1", Frame: 1}, &ev); err != nil || ev.Result != "evaluated: x+1" {
		t.Fatalf("evaluate = %+v, %v", ev, err)
	}
	var threads remoteproto.ThreadsResult
	if err := r.call(remoteproto.MethodDapThreads, remoteproto.SessionParams{Session: "s1"}, &threads); err != nil || len(threads.Threads) != 1 {
		t.Fatalf("threads = %+v, %v", threads, err)
	}
	var bps remoteproto.BreakpointsResult
	if err := r.call(remoteproto.MethodDapBreakpoint, remoteproto.BreakpointsParams{Session: "s1", Folder: r.folder, Path: "app.py", Breakpoints: []remoteproto.BreakpointLine{{Line: 7}}}, &bps); err != nil || len(bps.Breakpoints) != 1 || bps.Breakpoints[0].Line != 7 {
		t.Fatalf("setBreakpoints = %+v, %v", bps, err)
	}

	// The adapter asked to run a program in a terminal: refused, and nothing ran.
	eventually(t, "the adapter's runInTerminal to be answered", func() bool { return r.logHas("dap runInTerminal") })
	if !r.logHas("dap runInTerminal success=false") {
		t.Errorf("runInTerminal was not refused: %v", r.logLines())
	}
	if _, err := os.Stat("/tmp/pwned"); err == nil {
		t.Error("runInTerminal ran a program")
	}

	if err := r.call(remoteproto.MethodDapStep, remoteproto.StepParams{Session: "s1", Action: "continue", Thread: 1}, nil); err != nil {
		t.Fatal(err)
	}
	r.waitEvent("terminated")
	end := r.waitEvent("ended")
	var eb remoteproto.EndedBody
	_ = json.Unmarshal(end.Body, &eb)
	if eb.Reason != "" {
		t.Errorf("ended = %+v", eb)
	}
	r.expectGone("debug adapter", r.pids("dap start"))
	if err := r.call(remoteproto.MethodDapThreads, remoteproto.SessionParams{Session: "s1"}, nil); code(err) != remoteproto.CodeRefused {
		t.Errorf("a session that ended: %v", err)
	}
}

func TestDebugRefusals(t *testing.T) {
	r := newRig(t, options{trusted: true})
	for _, tc := range []struct {
		name string
		bps  map[string][]remoteproto.BreakpointLine
	}{
		{"a breakpoint outside the folder", map[string][]remoteproto.BreakpointLine{"../x.py": {{Line: 1}}}},
		{"a breakpoint in .git", map[string][]remoteproto.BreakpointLine{".git/config": {{Line: 1}}}},
		{"an absolute breakpoint", map[string][]remoteproto.BreakpointLine{"/etc/passwd": {{Line: 1}}}},
		{"a breakpoint on line 0", map[string][]remoteproto.BreakpointLine{"app.py": {{Line: 0}}}},
	} {
		r.clock.Advance(time.Second)
		if err := r.startDebug("s1", tc.bps); err == nil {
			t.Errorf("%s: started", tc.name)
		}
	}
	if len(r.pids("dap start")) != 0 {
		t.Error("an adapter started for a refused request")
	}
	// A session that is not the running one is unknown.
	if err := r.call(remoteproto.MethodDapThreads, remoteproto.SessionParams{Session: "nope"}, nil); code(err) != remoteproto.CodeRefused {
		t.Errorf("unknown session: %v", err)
	}
	// The debugger's refusal (Restricted Mode, an unknown configuration) is the reply, with its sentence.
	d := newRig(t, options{trusted: true, debug: errors.New("Debugging app is off in Restricted Mode, because debugpy runs this folder's code")})
	err := d.startDebug("s1", nil)
	if code(err) != remoteproto.CodeRefused || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Errorf("err = %v", err)
	}
	if len(d.events()) != 0 {
		t.Errorf("a refused start sent events: %v", d.events())
	}
	// Breakpoints can only be set in the session's own folder, for the running session.
	if err := d.call(remoteproto.MethodDapBreakpoint, remoteproto.BreakpointsParams{Session: "s1", Folder: d.folder, Path: "app.py"}, nil); code(err) != remoteproto.CodeRefused {
		t.Errorf("setBreakpoints without a session: %v", err)
	}
}

func TestDebugOutputIsRateLimited(t *testing.T) {
	t.Setenv("FLINT_FAKE_FLOOD", "3145728") // 3 MiB
	r := newRig(t, options{trusted: true})
	if err := r.startDebug("s1", nil); err != nil {
		t.Fatal(err)
	}
	r.waitEvent("stopped")
	total, notes := 0, 0
	for _, ev := range r.events() {
		if ev.Name != "output" {
			continue
		}
		var o remoteproto.OutputBody
		_ = json.Unmarshal(ev.Body, &o)
		if len(o.Output) > remoteproto.MaxOutputChunk {
			t.Errorf("a chunk of %d bytes", len(o.Output))
		}
		if strings.HasPrefix(o.Output, "[Flint: output cut") {
			notes++
			continue
		}
		if o.Category == "stdout" {
			total += len(o.Output)
		}
	}
	if total > remoteproto.MaxOutputRate || total == 0 {
		t.Errorf("%d bytes of output relayed in one second, the limit is %d", total, remoteproto.MaxOutputRate)
	}
	if notes != 1 {
		t.Errorf("%d notes, want 1", notes)
	}
}

func TestTooManyDebugEventsStopTheSession(t *testing.T) {
	t.Setenv("FLINT_FAKE_EVENTS", "400")
	r := newRig(t, options{trusted: true})
	if err := r.startDebug("s1", nil); err != nil {
		t.Fatal(err)
	}
	end := r.waitEvent("ended")
	var eb remoteproto.EndedBody
	_ = json.Unmarshal(end.Body, &eb)
	if !strings.Contains(eb.Reason, "too many events") {
		t.Errorf("ended = %+v", eb)
	}
	r.expectGone("debug adapter", r.pids("dap start"))
	n := 0
	for _, ev := range r.events() {
		if ev.Name == "continued" {
			n++
		}
	}
	if n > remoteproto.MaxDebugEvents {
		t.Errorf("%d events relayed in one second, the limit is %d", n, remoteproto.MaxDebugEvents)
	}
}

// An adapter that floods while it is still starting, before the manager
// tracks it, is stopped once the start finished.
func TestTooManyDebugEventsWhileStartingStopTheSession(t *testing.T) {
	r := newRig(t, options{trusted: true, flood: true})
	if err := r.startDebug("s1", nil); err != nil {
		t.Fatal(err)
	}
	end := r.waitEvent("ended")
	var eb remoteproto.EndedBody
	_ = json.Unmarshal(end.Body, &eb)
	if !strings.Contains(eb.Reason, "too many events") {
		t.Errorf("ended = %+v", eb)
	}
	r.expectGone("debug adapter", r.pids("dap start"))
	for _, ev := range r.events() {
		if ev.Name == "stopped" {
			t.Error("an event was relayed after the limit")
		}
	}
}

func TestASecondDebugStartStopsTheFirst(t *testing.T) {
	r := newRig(t, options{trusted: true})
	if err := r.startDebug("s1", nil); err != nil {
		t.Fatal(err)
	}
	r.waitEvent("stopped")
	first := r.pids("dap start")
	if err := r.startDebug("s2", nil); err != nil {
		t.Fatal(err)
	}
	var ended []string
	eventually(t, "the first session to end", func() bool {
		ended = nil
		for _, ev := range r.events() {
			if ev.Name == "ended" {
				ended = append(ended, ev.Session)
			}
		}
		return len(ended) == 1
	})
	if ended[0] != "s1" {
		t.Errorf("ended = %v", ended)
	}
	r.expectGone("the first debug adapter", first)
	if err := r.call(remoteproto.MethodDapThreads, remoteproto.SessionParams{Session: "s1"}, nil); err == nil {
		t.Error("the first session still answers")
	}
	if err := r.call(remoteproto.MethodDapThreads, remoteproto.SessionParams{Session: "s2"}, nil); err != nil {
		t.Errorf("the second session: %v", err)
	}
}

func TestCloseStopsTheDebugSession(t *testing.T) {
	r := newRig(t, options{trusted: true})
	if err := r.startDebug("s1", nil); err != nil {
		t.Fatal(err)
	}
	r.waitEvent("stopped")
	pids := r.pids("dap start")
	r.svc.Close()
	r.expectGone("debug adapter", pids)
}

func TestStartFinishingAfterCloseStopsTheAdapter(t *testing.T) {
	gate := make(chan struct{})
	r := newRig(t, options{trusted: true, gate: gate})
	done := make(chan error, 1)
	go func() { done <- r.startDebug("s1", nil) }()
	time.Sleep(100 * time.Millisecond)
	r.svc.Close()
	close(gate)
	if err := <-done; err == nil {
		t.Error("a start that finished after the session closed was accepted")
	}
	eventually(t, "the adapter to start", func() bool { return len(r.pids("dap start")) > 0 })
	r.expectGone("debug adapter", r.pids("dap start"))
}

func TestDapStopEndsTheSession(t *testing.T) {
	r := newRig(t, options{trusted: true})
	if err := r.startDebug("s1", nil); err != nil {
		t.Fatal(err)
	}
	r.waitEvent("stopped")
	if err := r.call(remoteproto.MethodDapStop, remoteproto.SessionParams{Session: "s1"}, nil); err != nil {
		t.Fatal(err)
	}
	r.waitEvent("ended")
	r.expectGone("debug adapter", r.pids("dap start"))
	// Stopping what is not there is not an error.
	if err := r.call(remoteproto.MethodDapStop, remoteproto.SessionParams{Session: "s1"}, nil); err != nil {
		t.Error(err)
	}
}
