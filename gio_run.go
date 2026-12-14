//go:build gio && !headless

package main

import (
	"flint/internal/dap"
	"flint/internal/profiling"
	"flint/internal/runconfig"
	"flint/internal/testrun"
	"flint/internal/workspace"
	nativeremote "flint/nativeui/remote"
	"flint/nativeui/run"
)

// The run, debug and profile area (nativeui/run): run configurations and
// tabs, test runs, the debugger and breakpoints, profiles; on RunAPI,
// DebugAPI and ProfileAPI.

func init() {
	registerGioArea(gioArea{name: "run", order: 50, install: func(env *gioAreaEnv) func() {
		r, ok := gioService[*RunAPI](env)
		if !ok {
			return nil
		}
		d, _ := gioService[*DebugAPI](env)
		p, _ := gioService[*ProfileAPI](env)
		ws, _ := gioService[*WorkspaceAPI](env)
		rw, _ := gioService[*RemoteWorkspaceAPI](env)
		a := run.Install(env.shell, gioRun{run: r, debug: d, profile: p, ws: ws, remote: rw, app: env.host.app})
		return a.Start
	}})
	gioEvent(eventRun, func(e RunEvent) any {
		return run.Event{ID: e.ID, Data: e.Data, Tests: e.Tests, Exit: e.Exit}
	})
	gioEvent(eventRunAdopt, func(e RunAdopt) any {
		return run.Adopt{ID: e.ID, Kind: e.Kind, Title: e.Title, Root: e.Root, Request: e.Request, Config: e.Config}
	})
	gioEvent(eventDebug, func(e DebugEvent) any { return run.DebugEvent{ID: e.ID, Name: e.Name, Body: e.Body} })
}

// gioRun is run.Backend on the bound APIs. The debug and profile modules
// may be off: their calls then fail with errGioRunModuleOff.
type gioRun struct {
	run     *RunAPI
	debug   *DebugAPI
	profile *ProfileAPI
	ws      *WorkspaceAPI
	remote  *RemoteWorkspaceAPI // debugging on a machine; nil when off
	app     *App
}

type gioRunError string

func (e gioRunError) Error() string { return string(e) }

const errGioRunModuleOff = gioRunError("this feature is off in this build of Flint")

func (g gioRun) Configs(root string) (run.Configs, error) {
	c, err := g.run.Configs(root)
	return run.Configs{Saved: c.Saved, Detected: c.Detected, Capabilities: c.Capabilities, Error: c.Error}, err
}
func (g gioRun) SaveConfigs(root string, configs []runconfig.Config) ([]runconfig.Config, error) {
	return g.run.SaveConfigs(root, configs)
}
func (g gioRun) Start(id, root string, cfg runconfig.Config, cols, rows int) error {
	return g.run.Start(id, root, cfg, cols, rows)
}
func (g gioRun) StartTests(id string, req testrun.Request) (string, error) {
	return g.run.StartTests(id, req)
}
func (g gioRun) Stop(id string)                         { g.run.Stop(id) }
func (g gioRun) Write(id, data string) error            { return g.run.Write(id, data) }
func (g gioRun) Resize(id string, cols, rows int) error { return g.run.Resize(id, cols, rows) }
func (g gioRun) TestMarks(path, content string) []testrun.Mark {
	return g.run.TestMarks(path, content)
}

func (g gioRun) DebugStart(id, root string, cfg runconfig.Config, bps map[string][]dap.SourceBreakpoint) error {
	if g.debug == nil {
		return errGioRunModuleOff
	}
	return g.debug.Start(id, root, cfg, Breakpoints(bps))
}
func (g gioRun) DebugStartTest(id, dir string, tests []string, bps map[string][]dap.SourceBreakpoint) error {
	if g.debug == nil {
		return errGioRunModuleOff
	}
	return g.debug.StartTest(id, dir, tests, Breakpoints(bps))
}
func (g gioRun) DebugStartFile(id, root, path string, bps map[string][]dap.SourceBreakpoint) error {
	if g.debug == nil {
		return errGioRunModuleOff
	}
	return g.debug.StartFile(id, root, path, Breakpoints(bps))
}
func (g gioRun) DebugStartJSTest(id, root, file string, tests []string, bps map[string][]dap.SourceBreakpoint) error {
	if g.debug == nil {
		return errGioRunModuleOff
	}
	return g.debug.StartJSTest(id, root, file, tests, Breakpoints(bps))
}
func (g gioRun) DebugStop(id string) {
	if g.debug != nil {
		g.debug.Stop(id)
	}
}
func (g gioRun) SetBreakpoints(id, path string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error) {
	if g.debug == nil {
		return nil, errGioRunModuleOff
	}
	return g.debug.SetBreakpoints(id, path, bps)
}
func (g gioRun) Step(id, action string, threadID int) error {
	if g.debug == nil {
		return errGioRunModuleOff
	}
	return g.debug.Step(id, action, threadID)
}
func (g gioRun) StackTrace(id string, threadID int) ([]dap.StackFrame, error) {
	if g.debug == nil {
		return nil, errGioRunModuleOff
	}
	return g.debug.StackTrace(id, threadID)
}
func (g gioRun) Scopes(id string, frameID int) ([]dap.Scope, error) {
	if g.debug == nil {
		return nil, errGioRunModuleOff
	}
	return g.debug.Scopes(id, frameID)
}
func (g gioRun) Variables(id string, ref int) ([]dap.Variable, error) {
	if g.debug == nil {
		return nil, errGioRunModuleOff
	}
	return g.debug.Variables(id, ref)
}
func (g gioRun) Evaluate(id, expr string, frameID int) (dap.EvaluateResult, error) {
	if g.debug == nil {
		return dap.EvaluateResult{}, errGioRunModuleOff
	}
	return g.debug.Evaluate(id, expr, frameID)
}

func (g gioRun) ProfileStartTests(id string, req testrun.Request, mem bool) (run.ProfiledTests, error) {
	if g.profile == nil {
		return run.ProfiledTests{}, errGioRunModuleOff
	}
	p, err := g.profile.StartTests(id, req, mem)
	return run.ProfiledTests{Title: p.Title, Dir: p.Dir, Files: p.Files}, err
}
func (g gioRun) Collect(id, runID string, cfg runconfig.Config) (run.Collected, error) {
	if g.profile == nil {
		return run.Collected{}, errGioRunModuleOff
	}
	c, err := g.profile.Collect(id, runID, cfg)
	return run.Collected{Dir: c.Dir, Path: c.Path, Seconds: c.Seconds}, err
}
func (g gioRun) ProfileCancel(id string) {
	if g.profile != nil {
		g.profile.Cancel(id)
	}
}
func (g gioRun) Open(path, sampleType string) (run.Report, error) {
	if g.profile == nil {
		return run.Report{}, errGioRunModuleOff
	}
	r, err := g.profile.Open(path, sampleType)
	return gioReport(r), err
}
func (g gioRun) Discard(dir string) error {
	if g.profile == nil {
		return errGioRunModuleOff
	}
	return g.profile.Discard(dir)
}
func (g gioRun) ChooseFile() (string, error) {
	if g.profile == nil {
		return "", errGioRunModuleOff
	}
	return g.profile.ChooseFile()
}
func (g gioRun) Reveal(path string) error {
	if g.profile == nil {
		return errGioRunModuleOff
	}
	return g.profile.Reveal(path)
}

func (g gioRun) ListDir(path string) ([]workspace.Entry, error) {
	if g.ws == nil {
		return nil, errGioRunModuleOff
	}
	return g.ws.ListDir(path)
}
func (g gioRun) OpenURL(url string) error { return g.app.openURL(url) }

// gioReport mirrors a profiling.Report into the area's type.
func gioReport(r profiling.Report) run.Report {
	top := make([]run.TopEntry, len(r.Top))
	for i, e := range r.Top {
		top[i] = run.TopEntry{Name: e.Name, File: e.File, Line: e.Line, Flat: e.Flat, Cum: e.Cum}
	}
	return run.Report{
		Path: r.Path, SampleTypes: r.SampleTypes, SampleType: r.SampleType, Unit: r.Unit, Total: r.Total,
		DurationNs: r.DurationNs, Root: gioFrame(r.Root), Top: top, Frames: r.Frames, Trimmed: r.Trimmed,
	}
}

func gioFrame(f profiling.Frame) run.Frame {
	out := run.Frame{Name: f.Name, File: f.File, Line: f.Line, Self: f.Self, Total: f.Total}
	if len(f.Children) > 0 {
		out.Children = make([]run.Frame, len(f.Children))
		for i, c := range f.Children {
			out.Children[i] = gioFrame(c)
		}
	}
	return out
}

// run.RemoteDebugger on RemoteWorkspaceAPI's Debug* methods.

func (g gioRun) RemoteDebugStart(id, machine, folder, configID string, bps map[string][]dap.SourceBreakpoint) error {
	if g.remote == nil {
		return errGioRunModuleOff
	}
	return g.remote.DebugStart(id, machine, folder, configID, Breakpoints(bps))
}
func (g gioRun) RemoteDebugStop(id string) error {
	if g.remote == nil {
		return errGioRunModuleOff
	}
	return g.remote.DebugStop(id)
}
func (g gioRun) RemoteSetBreakpoints(id, uri string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error) {
	if g.remote == nil {
		return nil, errGioRunModuleOff
	}
	return g.remote.DebugSetBreakpoints(id, uri, bps)
}
func (g gioRun) RemoteStep(id, action string, threadID int) error {
	if g.remote == nil {
		return errGioRunModuleOff
	}
	return g.remote.DebugStep(id, action, threadID)
}
func (g gioRun) RemoteStackTrace(id string, threadID int) ([]dap.StackFrame, error) {
	if g.remote == nil {
		return nil, errGioRunModuleOff
	}
	return g.remote.DebugStack(id, threadID)
}
func (g gioRun) RemoteScopes(id string, frameID int) ([]dap.Scope, error) {
	if g.remote == nil {
		return nil, errGioRunModuleOff
	}
	return g.remote.DebugScopes(id, frameID)
}
func (g gioRun) RemoteVariables(id string, ref int) ([]dap.Variable, error) {
	if g.remote == nil {
		return nil, errGioRunModuleOff
	}
	return g.remote.DebugVariables(id, ref)
}
func (g gioRun) RemoteEvaluate(id, expr string, frameID int) (dap.EvaluateResult, error) {
	if g.remote == nil {
		return dap.EvaluateResult{}, errGioRunModuleOff
	}
	return g.remote.DebugEvaluate(id, expr, frameID)
}

// ParseRemoteURI is the remote area's address rule (lib/remoteUri.ts toAddress).
func (g gioRun) ParseRemoteURI(uri string) (run.RemoteAddress, bool) {
	a, ok := nativeremote.ToAddress(uri)
	return run.RemoteAddress{Machine: a.Machine, Folder: a.Folder, Path: a.Path}, ok
}

var (
	_ run.Backend        = gioRun{}
	_ run.RemoteDebugger = gioRun{}
)
