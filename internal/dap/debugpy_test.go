//go:build integration

package dap

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
