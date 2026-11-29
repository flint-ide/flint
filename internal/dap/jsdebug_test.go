//go:build integration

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

// TestJSDebugStopsAtBreakpoint debugs a real Node program with js-debug when
// it is installed (FLINT_JS_DEBUG: the path of dapDebugServer.js, else
// js-debug-adapter on PATH or Mason's): breakpoint in a child session, stack,
// variables, evaluate, step, exit.
func TestJSDebugStopsAtBreakpoint(t *testing.T) {
	home, _ := os.UserHomeDir()
	node, nodeErr := FindNode("", home)
	argv, err := FindJSDebug(os.Getenv("FLINT_JS_DEBUG"), node, nodeErr, home)
	if err != nil {
		t.Skip("js-debug not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	program := filepath.Join(dir, "app.js")
	must(t, os.WriteFile(program, []byte("const greeting = 'hello'\nconst count = 3\nconsole.log(greeting, count)\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts": {"start": "node app.js"}}`), 0o644))
	launches := map[string]NodeLaunch{
		"program":      {Program: program, RuntimeExecutable: node, Cwd: dir},
		"runtime args": {RuntimeExecutable: node, RuntimeArgs: []string{"--no-warnings", program}, Cwd: dir}, // a node command configuration
	}
	if npm, err := exec.LookPath("npm"); err == nil {
		launches["npm script"] = NodeLaunch{RuntimeExecutable: npm, RuntimeArgs: []string{"run", "start"}, Cwd: dir}
	}
	for name, launch := range launches {
		t.Run(name, func(t *testing.T) {
			events := make(chan Event, 256)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			s, err := StartServer(ctx, JSDebugAdapter(argv, dir, os.Environ()), launch.JSON(), map[string][]SourceBreakpoint{program: {{Line: 3}}}, func(e Event) { events <- e })
			must(t, err)
			defer s.Stop()
			exerciseStop(t, ctx, s, events, program, 3, "greeting", "count", "3")
		})
	}
}

// exerciseStop waits for the stop at path:line, checks the stack, that a
// variable is listed, evaluates expr, steps and continues to the end.
func exerciseStop(t *testing.T, ctx context.Context, s *Session, events chan Event, path string, line int, variable, expr, want string) {
	t.Helper()
	stop := waitEvent[StoppedEvent](t, events, "stopped")
	frames, err := s.StackTrace(ctx, stop.ThreadID, 20)
	must(t, err)
	if len(frames) == 0 || frames[0].Line != line || frames[0].Source == nil || frames[0].Source.Path != path {
		t.Fatalf("top frame = %+v, want %s:%d", frames, path, line)
	}
	scopes, err := s.Scopes(ctx, frames[0].ID)
	must(t, err)
	found := false
	for _, sc := range scopes {
		vars, _ := s.Variables(ctx, sc.VariablesReference)
		for _, v := range vars {
			found = found || v.Name == variable
		}
	}
	if !found {
		t.Errorf("no variable %s in %+v", variable, scopes)
	}
	res, err := s.Evaluate(ctx, expr, frames[0].ID)
	must(t, err)
	if !strings.Contains(res.Result, want) {
		t.Errorf("%s = %q, want %q", expr, res.Result, want)
	}
	must(t, s.Next(ctx, stop.ThreadID))
	must(t, s.Continue(ctx, stop.ThreadID))
	for {
		select {
		case e := <-events:
			if e.Name == "terminated" {
				return
			}
			if e.Name == "stopped" {
				var b StoppedEvent
				_ = json.Unmarshal(e.Body, &b)
				_ = s.Continue(ctx, b.ThreadID)
			}
		case <-s.Done():
			return
		case <-time.After(30 * time.Second):
			t.Fatal("the program did not end")
		}
	}
}
