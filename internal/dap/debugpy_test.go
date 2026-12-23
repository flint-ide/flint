//go:build integration

package dap

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDebugpyStopsAtBreakpoint debugs a real script with debugpy when it is
// installed (go test -tags integration): breakpoint, stack, variables,
// evaluate, step, exit.
func TestDebugpyStopsAtBreakpoint(t *testing.T) {
	python, err := FindPython(t.TempDir(), "", "")
	if err != nil || exec.Command(python, "-c", "import debugpy").Run() != nil {
		t.Skip("python with debugpy not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	script := filepath.Join(dir, "app.py")
	must(t, os.WriteFile(script, []byte("greeting = 'hello'\ncount = 3\nprint(greeting, count)\n"), 0o644))
	events := make(chan Event, 256)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	launch := PythonLaunch{Python: python, Program: script, Cwd: dir}.JSON()
	s, err := StartAdapter(ctx, DebugpyAdapter(python, dir, os.Environ()), launch, map[string][]SourceBreakpoint{script: {{Line: 3}}}, func(e Event) { events <- e })
	must(t, err)
	defer s.Stop()
	exerciseStop(t, ctx, s, events, script, 3, "greeting", "count", "3")
}

// TestDebugpyConditions: a condition, a hit count and a logpoint in real debugpy.
func TestDebugpyConditions(t *testing.T) {
	python, err := FindPython(t.TempDir(), "", "")
	if err != nil || exec.Command(python, "-c", "import debugpy").Run() != nil {
		t.Skip("python with debugpy not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	script := filepath.Join(dir, "app.py")
	must(t, os.WriteFile(script, []byte("for i in range(6):\n    a = i\n    b = i\n    c = i\n"), 0o644))
	events := make(chan Event, 256)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	launch := PythonLaunch{Python: python, Program: script, Cwd: dir}.JSON()
	s, err := StartAdapter(ctx, DebugpyAdapter(python, dir, os.Environ()), launch, map[string][]SourceBreakpoint{script: {
		{Line: 2, Condition: "i == 2"}, {Line: 3, HitCondition: "5"}, {Line: 4, LogMessage: "seen {i}"},
	}}, func(e Event) { events <- e })
	must(t, err)
	defer s.Stop()
	stop := waitEvent[StoppedEvent](t, events, "stopped")
	for _, want := range []struct {
		line int
		i    string
	}{{2, "2"}, {3, "4"}} {
		frames, err := s.StackTrace(ctx, stop.ThreadID, 1)
		must(t, err)
		v, err := s.Evaluate(ctx, "i", frames[0].ID)
		must(t, err)
		if frames[0].Line != want.line || v.Result != want.i {
			t.Errorf("stopped at line %d with i = %s, want %+v", frames[0].Line, v.Result, want)
		}
		must(t, s.Continue(ctx, stop.ThreadID))
		if want.line == 2 {
			stop = waitEvent[StoppedEvent](t, events, "stopped")
		}
	}
	rejected, console := rejectedAfter(t, events, "terminated")
	if len(rejected.Rejected) != 0 || !strings.Contains(console, "seen 5") {
		t.Errorf("rejected %+v, console %q", rejected, console)
	}
}

// TestDebugpyMissingSaysHowToInstall starts debugpy's adapter with an
// interpreter that lacks it: the error says how to install it.
func TestDebugpyMissingSaysHowToInstall(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil || exec.Command(python, "-c", "import debugpy").Run() == nil {
		t.Skip("needs a python3 without debugpy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	_, err = StartAdapter(ctx, DebugpyAdapter(python, dir, os.Environ()), PythonLaunch{Python: python, Program: "x.py", Cwd: dir}.JSON(), nil, func(Event) {})
	if err = DebugpyError(python, err); err == nil || !strings.Contains(err.Error(), python+" -m pip install debugpy") {
		t.Fatalf("err = %v", err)
	}
}
