package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"flint/internal/devcontainer"
	"flint/internal/mcptools"
	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/shellenv"
	"flint/internal/testrun"
)

// eventRun streams a run: console output, test results and finally the exit,
// all in one sequence so the UI can restore their order.
const eventRun = "run:event"

// RunEvent is one step of a run's stream.
type RunEvent struct {
	ID  string `json:"id"`
	Seq uint64 `json:"seq"` // per run, from 1
	// Data is console output (base64 in JSON, like terminal output).
	Data  []byte         `json:"data,omitempty"`
	Tests []testrun.Node `json:"tests,omitempty"`
	Exit  *runner.Result `json:"exit,omitempty"`
}

// testSink collects parsed results between console events.
type testSink struct {
	parser testrun.Parser

	mu      sync.Mutex
	pending []testrun.Node
}

func (s *testSink) add(nodes []testrun.Node) {
	if len(nodes) == 0 {
		return
	}
	s.mu.Lock()
	s.pending = append(s.pending, nodes...)
	s.mu.Unlock()
}

func (s *testSink) take() []testrun.Node {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.pending
	s.pending = nil
	return out
}

// runEvents forwards runner output to the frontend.
type runEvents struct {
	app *App

	mu    sync.Mutex
	seq   map[string]uint64
	tests map[string]*testSink
	done  map[string]chan struct{} // closed when the run ended (watch, api_mcp_actions.go)
	// results get how the run ended (await, features_steps.go).
	results map[string]chan runner.Result
	// logs keep a script step's whole output (capture, features_steps_log.go).
	logs map[string]*stepLog
}

func newRunEvents(app *App) *runEvents {
	return &runEvents{app: app, seq: map[string]uint64{}, tests: map[string]*testSink{}}
}

func (e *runEvents) sink(id string) *testSink {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.tests[id]
}

func (e *runEvents) Output(id string, data []byte) {
	var tests []testrun.Node
	if s := e.sink(id); s != nil {
		tests = s.take()
	}
	if len(data) == 0 && len(tests) == 0 {
		return
	}
	e.app.mcpSources.Terminals.Write(id, data)
	if l := e.stepLogOf(id); l != nil && len(data) > 0 {
		l.Write(data)
	}
	e.app.mcpSources.Tests.Update(id, tests)
	e.emit(RunEvent{ID: id, Data: data, Tests: tests})
}

func (e *runEvents) Exited(id string, res runner.Result) {
	var tests []testrun.Node
	if s := e.sink(id); s != nil {
		// The process is gone, so the parser is no longer used by the runner.
		tests = append(s.take(), s.parser.Finish(res.Code, res.Stopped)...)
	}
	e.app.mcpSources.Tests.Update(id, tests)
	e.app.mcpSources.Tests.Finish(id, res.Code, res.Stopped, res.ElapsedMs, res.Error)
	e.app.mcpSources.Terminals.Exit(id, res.Code)
	e.emit(RunEvent{ID: id, Tests: tests, Exit: &res})
	e.mu.Lock()
	delete(e.seq, id)
	delete(e.tests, id)
	delete(e.logs, id)
	e.endLocked(id, res)
	e.mu.Unlock()
}

// endLocked tells the run's watchers that it ended and how; called with
// e.mu held.
func (e *runEvents) endLocked(id string, res runner.Result) {
	if done := e.done[id]; done != nil {
		close(done)
		delete(e.done, id)
	}
	if ch := e.results[id]; ch != nil {
		ch <- res // buffered, sent once: never blocks
		delete(e.results, id)
	}
}

// await returns a channel that gets the run's result once it ended (call it
// before the run starts). Like watch, at most one awaiter per run.
func (e *runEvents) await(id string) <-chan runner.Result {
	e.mu.Lock()
	defer e.mu.Unlock()
	ch := make(chan runner.Result, 1)
	if e.results == nil {
		e.results = map[string]chan runner.Result{}
	}
	e.results[id] = ch
	return ch
}

func (e *runEvents) emit(ev RunEvent) {
	e.mu.Lock()
	defer e.mu.Unlock() // stamp and emit together so sequence order equals send order
	e.seq[ev.ID]++
	ev.Seq = e.seq[ev.ID]
	e.app.emit(eventRun, ev)
}

// RunConfigs lists a project's run configurations.
type RunConfigs struct {
	// Saved come from .flint/run.json.
	Saved []runconfig.Config `json:"saved"`
	// Detected need no setup (Go main packages, make targets, package.json scripts).
	Detected     []runconfig.Config                `json:"detected"`
	Capabilities map[string]runconfig.Capabilities `json:"capabilities"`
	// Error explains why .flint/run.json could not be used ("" when fine).
	Error string `json:"error"`
	// Path of the configuration file.
	Path string `json:"path"`
}

// RunAPI runs configurations and tests (IntelliJ-style Run / Debug toolbar).
type RunAPI struct {
	app *App

	// Detection walks the project; the selector reloads configurations every
	// time it opens, so recent results are reused.
	detectMu sync.Mutex
	detected map[string]detection
}

type detection struct {
	at      time.Time
	configs []runconfig.Config
}

// detectTTL is how long detected configurations are reused for a root.
const detectTTL = 30 * time.Second

func (r *RunAPI) detect(root string) []runconfig.Config {
	r.detectMu.Lock()
	defer r.detectMu.Unlock()
	if d, ok := r.detected[root]; ok && time.Since(d.at) < detectTTL {
		return d.configs
	}
	configs := runconfig.Detect(root)
	if r.detected == nil {
		r.detected = map[string]detection{}
	}
	for k, d := range r.detected {
		if time.Since(d.at) >= detectTTL {
			delete(r.detected, k) // projects not looked at lately
		}
	}
	r.detected[root] = detection{at: time.Now(), configs: configs}
	return configs
}

// Configs loads the saved and detected configurations of root.
func (r *RunAPI) Configs(root string) (RunConfigs, error) {
	if err := checkRoot(root); err != nil {
		return RunConfigs{}, err
	}
	out := RunConfigs{Saved: []runconfig.Config{}, Detected: r.detect(root), Path: runconfig.Path(root)}
	saved, err := runconfig.Load(root)
	if err != nil {
		out.Error = err.Error()
	} else {
		out.Saved = saved
	}
	if out.Detected == nil {
		out.Detected = []runconfig.Config{}
	}
	out.Capabilities = map[string]runconfig.Capabilities{}
	for _, c := range append(append([]runconfig.Config{}, out.Saved...), out.Detected...) {
		out.Capabilities[c.ID] = runconfig.CapabilitiesOf(c)
	}
	return out, nil
}

// SaveConfigs replaces root's .flint/run.json and returns what was saved (ids filled in).
func (r *RunAPI) SaveConfigs(root string, configs []runconfig.Config) ([]runconfig.Config, error) {
	if err := checkRoot(root); err != nil {
		return nil, err
	}
	if err := runconfig.Save(root, configs); err != nil {
		return nil, err
	}
	return runconfig.Load(root)
}

// Start runs a configuration (saved or detected) under id, chosen by the
// frontend. cols/rows size the PTY.
func (r *RunAPI) Start(id, root string, cfg runconfig.Config, cols, rows int) error {
	if err := checkRoot(root); err != nil {
		return err
	}
	return r.app.startConfig(id, root, cfg, cols, rows)
}

// startConfig runs a configuration under id (also for an agent's
// run_configuration, api_mcp_actions.go).
func (a *App) startConfig(id, root string, cfg runconfig.Config, cols, rows int) error {
	c, err := a.containerFor(root)
	if err != nil {
		return err
	}
	if c == nil {
		return a.startConfigWith(id, root, cfg, a.toolsFor(root, cfg), cols, rows, nil)
	}
	return a.startConfigWith(id, root, cfg, runconfig.Tools{Container: true}, cols, rows, func(l runconfig.Launch) (runconfig.Launch, string, error) {
		l.Terminal = true
		l, err := inContainer(c, l)
		return l, containerBanner, err
	})
}

// startConfigWith runs a configuration whose resolved launch confine, when
// set, rewrites (a workflow's sandboxed script step, features_steps_sandbox.go,
// or a run in the dev container)
// and whose run tab shows confine's banner first. A confine error starts
// nothing. cfg runs with tools, which the caller found (toolsFor): a
// workflow step runs in a worktree with the tools of its checkout.
func (a *App) startConfigWith(id, root string, cfg runconfig.Config, tools runconfig.Tools, cols, rows int, confine func(runconfig.Launch) (runconfig.Launch, string, error)) error {
	if err := checkRoot(root); err != nil {
		return err
	}
	launch, err := runconfig.ResolveWith(root, cfg, tools)
	if err != nil {
		return err
	}
	launch.Env = append(a.taskEnv(root), launch.Env...) // the configuration's own win
	banner := ""
	if confine != nil {
		if launch, banner, err = confine(launch); err != nil {
			return err
		}
	}
	opened := a.mcpSources.Terminals.OpenNew(id, mcptools.KindRun, cfg.Name, launch.Cwd)
	err = a.runs.Start(id, runner.Spec{
		Steps: launch.Steps, Cwd: launch.Cwd, Environ: launch.Environ, Env: launch.Env, PTY: true, Cols: cols, Rows: rows, Banner: banner, Signal: launch.Signal,
	})
	if err != nil {
		if opened {
			a.mcpSources.Terminals.Close(id)
		}
		return err
	}
	a.configRuns.set(root, cfg.ID, id)
	return nil
}

// StartTests runs tests under id and returns the run's title. Results stream
// as RunEvent.Tests.
func (r *RunAPI) StartTests(id string, req testrun.Request) (string, error) {
	var plan testrun.Plan
	var err error
	where := testsInContainer
	switch req.Lang {
	case testrun.LangExt:
		shellenv.Wait() // PATH from the login shell, to find the runner
		where = testsHere
		plan, err = r.app.planExtensionTests(req)
	case testrun.LangPy:
		plan, err = r.app.planPytest(req)
	default:
		plan, err = testrun.PlanRun(req)
	}
	if err != nil {
		return "", err
	}
	if err := r.app.startTestPlan(id, plan, where); err != nil {
		return "", err
	}
	return plan.Title, nil
}

// planPytest plans a rerun of tests a coverage run started (CoverageAPI).
func (a *App) planPytest(req testrun.Request) (testrun.Plan, error) {
	if len(req.Dirs) > 0 && a.sandboxedWorktree(req.Dirs[0]) {
		return testrun.Plan{}, errors.New("The agent of this worktree worked in a sandbox, so its tests run in one too: run them with coverage.")
	}
	if len(req.Dirs) == 0 || !a.isTrusted(req.Dirs[0]) {
		return testrun.Plan{}, fmt.Errorf("Running pytest is off in Restricted Mode, because it runs this folder's code. %s, then try again.", trustHint)
	}
	c, err := a.containerFor(req.Dirs[0])
	if err != nil {
		return testrun.Plan{}, err
	}
	if c != nil {
		return testrun.PlanPytest(req, containerTestTools(c))
	}
	shellenv.Wait() // PATH from the login shell, to find the interpreter
	return testrun.PlanPytest(req, testrun.Tools{Python: a.pythonForTests})
}

// testsWhere says where startTestPlan runs a plan.
type testsWhere int

const (
	// testsInContainer: in the project's dev container when it uses one.
	testsInContainer testsWhere = iota
	// testsHere: on this computer, whose files or programs the plan names.
	testsHere
)

// startTestPlan runs a planned test run under id, parsing its output into
// RunEvent.Tests (also used by profiled test runs, see ProfileAPI).
func (a *App) startTestPlan(id string, plan testrun.Plan, where testsWhere) error {
	c, err := a.containerFor(plan.Cwd)
	if err != nil {
		return err
	}
	return a.startTestPlanIn(id, plan, where, c)
}

// startTestPlanIn is startTestPlan with the dev container of the plan's
// folder, nil for none.
func (a *App) startTestPlanIn(id string, plan testrun.Plan, where testsWhere, c *devcontainer.Container) error {
	plan.Env = append(a.taskEnv(plan.Cwd), plan.Env...)
	banner := ""
	var signal func(kill bool)
	run := plan
	switch {
	case c == nil:
	case where == testsHere:
		banner, c = "On this computer, not in the dev container", nil
	default:
		var err error
		if run, signal, err = a.planInContainer(c, plan); err != nil {
			return err
		}
		banner = containerBanner
	}
	sink := &testSink{parser: plan.NewParser()}
	a.runEvents.mu.Lock()
	a.runEvents.tests[id] = sink
	a.runEvents.mu.Unlock()
	opened := a.mcpSources.Terminals.OpenNew(id, mcptools.KindRun, plan.Title, plan.Cwd)
	if opened {
		a.mcpSources.Tests.Begin(id, plan.Title, plan.Cwd)
	}
	err := a.runs.Start(id, runner.Spec{
		Steps: run.Steps, Cwd: run.Cwd, Env: run.Env, Banner: banner, Signal: signal,
		Filter: func(line []byte) []byte {
			if c != nil {
				line = []byte(c.ToHost(string(line)))
			}
			shown, nodes := sink.parser.Line(line)
			sink.add(nodes)
			if shown == nil {
				return line
			}
			return shown
		},
	})
	if err != nil {
		a.runEvents.mu.Lock()
		delete(a.runEvents.tests, id)
		a.runEvents.mu.Unlock()
		if opened {
			a.mcpSources.Terminals.Close(id)
			a.mcpSources.Tests.Forget(id)
		}
	}
	return err
}

// Stop interrupts a run and returns once it ended.
func (r *RunAPI) Stop(id string) { r.app.runs.Stop(id) }

// AWSProfiles lists the names of the AWS CLI profiles, for the run
// configuration dialog's AWS_PROFILE picker. Names only, never the values.
func (r *RunAPI) AWSProfiles() []string { return runconfig.AWSProfiles() }

// Write sends input to a running configuration's PTY.
func (r *RunAPI) Write(id, data string) error { return r.app.runs.Write(id, []byte(data)) }

// Resize updates a run's PTY size.
func (r *RunAPI) Resize(id string, cols, rows int) error { return r.app.runs.Resize(id, cols, rows) }

// TestMarks finds runnable tests in a file's (unsaved) content for the gutter.
func (r *RunAPI) TestMarks(path, content string) []testrun.Mark {
	marks := testrun.Marks(path, content)
	if marks == nil {
		return []testrun.Mark{}
	}
	return marks
}

func checkRoot(root string) error {
	if err := localPath(root); err != nil {
		return errors.New("the workspace folder is not a folder of this machine")
	}
	if !filepath.IsAbs(root) {
		return fmt.Errorf("workspace folder %q is not absolute", root)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return fmt.Errorf("workspace folder %s is not a directory", root)
	}
	return nil
}
