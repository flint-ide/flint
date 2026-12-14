//go:build gio && !headless

package main

import (
	"encoding/json"
	"testing"

	"flint/internal/profiling"
	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/testrun"
	"flint/nativeui/run"
	"flint/nativeui/shell/shelltest"
)

func init() {
	exit := runner.Result{Code: 1, ElapsedMs: 12}
	nodes := []testrun.Node{{ID: "p", Name: "pkg", Kind: testrun.KindPackage, Status: testrun.Running}}
	req := testrun.Request{Lang: testrun.LangGo, Dirs: []string{"/p"}}
	cfg := runconfig.Config{ID: "srv", Name: "Server", Type: runconfig.TypeGo, Package: "."}
	body := json.RawMessage(`{"reason":"breakpoint","threadId":1}`)
	gioEventCases = append(gioEventCases,
		gioEventCase{eventRun, []any{RunEvent{ID: "r1", Seq: 1, Data: []byte("out")}}, run.Event{ID: "r1", Data: []byte("out")}},
		gioEventCase{eventRun, []any{&RunEvent{ID: "r1", Seq: 2, Tests: nodes, Exit: &exit}}, run.Event{ID: "r1", Tests: nodes, Exit: &exit}},
		gioEventCase{eventRunAdopt, []any{RunAdopt{ID: "r2", Kind: "tests", Title: "go test ./...", Root: "/p", Request: &req}},
			run.Adopt{ID: "r2", Kind: "tests", Title: "go test ./...", Root: "/p", Request: &req}},
		gioEventCase{eventRunAdopt, []any{RunAdopt{ID: "r3", Kind: "config", Title: "Server", Root: "/p", Config: &cfg}},
			run.Adopt{ID: "r3", Kind: "config", Title: "Server", Root: "/p", Config: &cfg}},
		gioEventCase{eventDebug, []any{DebugEvent{ID: "d1", Seq: 4, Name: "stopped", Body: body}}, run.DebugEvent{ID: "d1", Name: "stopped", Body: body}},
	)
	gioWantAreas = append(gioWantAreas, "run")
}

func TestGioRunReportMirrorsProfiling(t *testing.T) {
	r := profiling.Report{
		Path: "/t/cpu.pprof", SampleTypes: []string{"samples", "cpu"}, SampleType: "cpu", Unit: "nanoseconds",
		Total: 30, DurationNs: 1e9, Frames: 3, Trimmed: 1,
		Root: profiling.Frame{Name: "root", Total: 30, Children: []profiling.Frame{
			{Name: "main.a", File: "/p/a.go", Line: 3, Self: 10, Total: 20, Children: []profiling.Frame{{Name: "main.b", Self: 10, Total: 10}}},
		}},
		Top: []profiling.TopEntry{{Name: "main.a", File: "/p/a.go", Line: 3, Flat: 10, Cum: 20}},
	}
	got := gioReport(r)
	if got.Path != r.Path || got.SampleType != "cpu" || got.Unit != "nanoseconds" || got.Total != 30 || got.DurationNs != 1e9 || got.Trimmed != 1 {
		t.Fatalf("report %+v", got)
	}
	if c := got.Root.Children[0]; c.Name != "main.a" || c.File != "/p/a.go" || c.Line != 3 || c.Self != 10 || c.Children[0].Name != "main.b" {
		t.Fatalf("frames %+v", got.Root)
	}
	if got.Top[0] != (run.TopEntry{Name: "main.a", File: "/p/a.go", Line: 3, Flat: 10, Cum: 20}) {
		t.Fatalf("top %+v", got.Top)
	}
}

// The area installs on the bound APIs and lists a folder's configurations
// through RunAPI (a real folder with a saved configuration).
func TestGioRunAreaOnTheAPIs(t *testing.T) {
	dir := t.TempDir()
	app := &App{}
	r := &RunAPI{app: app}
	if _, err := r.SaveConfigs(dir, []runconfig.Config{{Name: "Echo", Type: runconfig.TypeCommand, Command: "echo hi"}}); err != nil {
		t.Fatal(err)
	}
	g := gioRun{run: r, app: app}
	c, err := g.Configs(dir)
	if err != nil || len(c.Saved) != 1 || c.Saved[0].Name != "Echo" {
		t.Fatalf("configs %+v, %v", c, err)
	}
	if err := g.DebugStartTest("x", dir, nil, nil); err != errGioRunModuleOff {
		t.Fatalf("debug without DebugAPI: %v", err)
	}
	s, h := shelltest.New(t, false)
	var a *run.Area
	h.Do(func() { a = run.Install(s, g) })
	if a == nil {
		t.Fatal("not installed")
	}
}
