package run

import (
	"reflect"
	"testing"

	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/testrun"
)

func node(id, parent, kind string, st testrun.Status, test, dir string) testrun.Node {
	return testrun.Node{ID: id, Parent: parent, Name: id, Kind: kind, Status: st, Test: test, Dir: dir}
}

func sampleTree() *Tree {
	return ApplyNodes(EmptyTree(), []testrun.Node{
		node("p", "", testrun.KindPackage, testrun.Failed, "", "/r/p"),
		node("A", "p", testrun.KindTest, testrun.Failed, "TestA", "/r/p"),
		node("A/x", "A", testrun.KindTest, testrun.Failed, "TestA/x", "/r/p"),
		node("A/y", "A", testrun.KindTest, testrun.Passed, "TestA/y", "/r/p"),
		node("B", "p", testrun.KindTest, testrun.Passed, "TestB", "/r/p"),
		node("C", "p", testrun.KindTest, testrun.Skipped, "TestC", "/r/p"),
	})
}

func TestTreeApplyCountAndFailures(t *testing.T) {
	tr := sampleTree()
	if got := tr.Children["p"]; !reflect.DeepEqual(got, []string{"A", "B", "C"}) {
		t.Fatalf("children %v", got)
	}
	// An update replaces a node in place and keeps the order.
	before := tr
	tr = ApplyNodes(tr, []testrun.Node{node("B", "p", testrun.KindTest, testrun.Failed, "TestB", "/r/p")})
	if before.Nodes["B"].Status != testrun.Passed {
		t.Fatal("ApplyNodes changed the old tree")
	}
	if got := tr.Children["p"]; !reflect.DeepEqual(got, []string{"A", "B", "C"}) {
		t.Fatalf("children after update %v", got)
	}
	c := CountTests(tr)
	if c != (Counts{Passed: 1, Failed: 2, Skipped: 1, Total: 4}) {
		t.Fatalf("counts %+v", c)
	}
	var ids []string
	for _, n := range FailedNodes(tr) {
		ids = append(ids, n.ID)
	}
	if !reflect.DeepEqual(ids, []string{"A/x", "B"}) {
		t.Fatalf("failed %v", ids)
	}
}

func TestRerunFailedAndNodeRequests(t *testing.T) {
	tr := sampleTree()
	req, ok := RerunFailedRequest(tr, testrun.Request{Lang: "go", Dirs: []string{"/r/q"}})
	if !ok || !reflect.DeepEqual(req, testrun.Request{Lang: "go", Dirs: []string{"/r/p"}, Tests: []string{"TestA/x"}}) {
		t.Fatalf("rerun %+v %v", req, ok)
	}
	// A build error (no test name) reruns the whole package.
	build := ApplyNodes(EmptyTree(), []testrun.Node{node("p", "", testrun.KindPackage, testrun.Failed, "", "")})
	req, _ = RerunFailedRequest(build, testrun.Request{Lang: "go", Dirs: []string{"/r/q"}})
	if !reflect.DeepEqual(req, testrun.Request{Lang: "go", Dirs: []string{"/r/q"}}) {
		t.Fatalf("build error %+v", req)
	}
	js, _ := RerunFailedRequest(tr, testrun.Request{Lang: "js", Dirs: []string{"/r"}, File: "/r/a.test.ts"})
	if !reflect.DeepEqual(js, testrun.Request{Lang: "js", Dirs: []string{"/r"}, File: "/r/a.test.ts", Tests: []string{"TestA/x"}}) {
		t.Fatalf("js %+v", js)
	}
	if _, ok := RerunFailedRequest(EmptyTree(), req); ok {
		t.Fatal("nothing failed but a request")
	}
	if got := NodeRequest(tr.Nodes["A"], testrun.Request{Lang: "go", Dirs: []string{"/x"}}); !reflect.DeepEqual(got, testrun.Request{Lang: "go", Dirs: []string{"/r/p"}, Tests: []string{"TestA"}}) {
		t.Fatalf("node %+v", got)
	}
}

func TestVisibleRows(t *testing.T) {
	tr := sampleTree()
	names := func(rows []Row) (out []string) {
		for _, r := range rows {
			out = append(out, r.Node.ID)
		}
		return out
	}
	if got := names(VisibleRows(tr, nil, false)); !reflect.DeepEqual(got, []string{"p", "A", "A/x", "A/y", "B", "C"}) {
		t.Fatalf("all %v", got)
	}
	if got := names(VisibleRows(tr, map[string]bool{"A": true}, true)); !reflect.DeepEqual(got, []string{"p", "A", "C"}) {
		t.Fatalf("collapsed, hide passed %v", got)
	}
	if r := VisibleRows(tr, nil, false)[1]; r.Depth != 1 || !r.HasChildren {
		t.Fatalf("row %+v", r)
	}
}

func TestFileKinds(t *testing.T) {
	for p, want := range map[string]string{"/a/x_test.go": "go", "/a/x.go": "", "/a/b.test.ts": "js", "/a/b.spec.mjs": "js", "/a/b.ts": ""} {
		if got := TestLang(p); got != want {
			t.Errorf("TestLang(%s) = %q", p, got)
		}
	}
	for p, want := range map[string]string{"/a/x.go": "dlv", "/a/x.PY": "debugpy", "/a/x.tsx": "js-debug", "/a/x.rs": "", "/a/.go": ""} {
		if got := BuiltinDebugger(p); got != want {
			t.Errorf("BuiltinDebugger(%s) = %q", p, got)
		}
	}
	if CanDebugFile("/a/x.go") || !CanDebugFile("/a/x.py") || !CanSetBreakpoints("/a/x.go") || CanSetBreakpoints("/a/x.md") {
		t.Error("debug file kinds")
	}
	if StartLine("srv", "debugpy") != "Starting srv with debugpy…" || StartLine("srv", "dlv") != "Building and starting srv…" {
		t.Error("start line")
	}
	if FormDebugger(runconfig.TypeCommand, runconfig.TypeCommand, "js-debug") != "js-debug" || FormDebugger(runconfig.TypeCommand, runconfig.TypeGo, "dlv") != "" {
		t.Error("form debugger")
	}
}

func TestFormatting(t *testing.T) {
	for ms, want := range map[int64]string{5: "5 ms", 1500: "1.50 s", 61_000: "1m 1s"} {
		if got := FormatDuration(ms); got != want {
			t.Errorf("FormatDuration(%d) = %q", ms, got)
		}
	}
	if FormatElapsed(0.4) != "<1 ms" || FormatElapsed(12.6) != "13 ms" || FormatElapsed(2500) != "2.50 s" {
		t.Error("elapsed")
	}
	for _, c := range []struct {
		r    runner.Result
		want string
		ok   bool
	}{
		{runner.Result{Code: 0, ElapsedMs: 10}, "Exit code 0 · 10 ms", true},
		{runner.Result{Code: 2}, "Exit code 2 · 0 ms", false},
		{runner.Result{Stopped: true}, "Stopped · 0 ms", false},
		{runner.Result{Code: -1, Error: "no"}, "Failed to start · 0 ms", false},
		{runner.Result{Code: -1, Signal: "killed"}, "Killed (killed) · 0 ms", false},
	} {
		if got, ok := ExitLabel(c.r); got != c.want || ok != c.ok {
			t.Errorf("ExitLabel(%+v) = %q %v", c.r, got, ok)
		}
	}
	for c, want := range map[*runconfig.Config]string{
		{Type: runconfig.TypeGo, Package: "./cmd", Args: []string{"-v"}}:   "go ./cmd -v",
		{Type: runconfig.TypeNpm, Script: "dev", Cwd: "web"}:               "run dev · web",
		{Type: runconfig.TypeMake, Target: "all"}:                          "make all",
		{Type: runconfig.TypePython, Module: "pytest"}:                     "python -m pytest",
		{Type: runconfig.TypeCommand, Command: "ls", Args: []string{"-l"}}: "ls -l",
	} {
		if got := Describe(*c); got != want {
			t.Errorf("Describe = %q, want %q", got, want)
		}
	}
}

func TestShellArgs(t *testing.T) {
	got := SplitArgs(`a "b c" 'd e' f\ g ""`)
	if !reflect.DeepEqual(got, []string{"a", "b c", "d e", "f g", ""}) {
		t.Fatalf("split %q", got)
	}
	args := []string{"-port", "80", "a b", "it's", ""}
	if back := SplitArgs(JoinArgs(args)); !reflect.DeepEqual(back, args) {
		t.Fatalf("round trip %q via %q", back, JoinArgs(args))
	}
	env := ParseEnv("A=1\n# c\n\n B = x=y\nbad")
	if !reflect.DeepEqual(env, map[string]string{"A": "1", "B": " x=y"}) {
		t.Fatalf("env %q", env)
	}
	if FormatEnv(map[string]string{"B": "2", "A": "1"}) != "A=1\nB=2" {
		t.Fatal("format env")
	}
}

func TestPathLinks(t *testing.T) {
	links := FindPathLinks("    main_test.go:12: boom at ./pkg/a.go:3:4, see v1.2.3 and https://x.io/a.go")
	want := []PathLink{
		{Start: 4, End: 19, Path: "main_test.go", Line: 12},
		{Start: 29, End: 43, Path: "./pkg/a.go", Line: 3, Column: 4},
	}
	if !reflect.DeepEqual(links, want) {
		t.Fatalf("links %+v", links)
	}
	if ResolvePath("/r/p", "../q/./a.go") != "/r/q/a.go" || ResolvePath("/r", "/abs") != "/abs" {
		t.Fatal("resolve")
	}
}

func TestBreakpointMap(t *testing.T) {
	m := ToggleLine(BreakpointMap{}, "/a.go", 5)
	m = ToggleLine(m, "/a.go", 2)
	if !reflect.DeepEqual(m["/a.go"], []int{2, 5}) {
		t.Fatalf("toggle %v", m)
	}
	m = ToggleLine(ToggleLine(m, "/a.go", 2), "/a.go", 5)
	if _, ok := m["/a.go"]; ok {
		t.Fatal("empty file kept")
	}
	same := BreakpointMap{"/b.go": {3}}
	if got := WithLines(same, "/b.go", []int{3, 3, 0}); !reflect.DeepEqual(got, same) {
		t.Fatalf("with lines %v", got)
	}
}
