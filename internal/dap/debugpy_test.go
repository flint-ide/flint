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
