package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"flint/internal/dap"
	"flint/internal/lsp"
	"flint/internal/runconfig"
	"flint/internal/settings"
	"flint/internal/shellenv"
	"flint/internal/terminal"
	"flint/internal/testrun"
)

// Python (debugpy) and Node (js-debug) debugging. The adapters' programs come
// from the user's settings (Settings ▸ Debugger), PATH or, for Python, the
// folder's virtualenv — never from the project's files. Both run the
// folder's code, so they start only in a trusted folder: the check comes
// before anything is looked up.

// debugPlan is a resolved Python or Node debug start.
type debugPlan struct {
	adapter dap.Adapter
	// server: the adapter listens on TCP (js-debug), else it speaks on stdio.
	server bool
	launch json.RawMessage
	// what names the program in messages; label names the debugger.
	what, label string
	// python is debugpy's interpreter, for the install hint.
	python string
	// before are a configuration's commands run first, in cwd with env.
	before []runconfig.Command
	cwd    string
	env    []string
}

// adapterLabels name the debuggers in messages.
var adapterLabels = map[string]string{runconfig.AdapterDebugpy: "debugpy", runconfig.AdapterJSDebug: "js-debug"}

// debugTrusted refuses to debug what (a file or configuration) of root in
// Restricted Mode, or in the worktree of a confined agent's task.
func (a *App) debugTrusted(root, what, adapter string) error {
	if a.runTrusted(root) {
		return nil
	}
	because := "js-debug runs this folder's code"
	switch adapter {
	case runconfig.AdapterDebugpy:
		because = "debugpy runs this folder's code (and its .venv's Python)"
	case runconfig.AdapterDelve:
		because = "Delve builds and runs this folder's code"
	}
	return fmt.Errorf("Debugging %s is off in Restricted Mode, because %s. %s, then try again.", what, because, trustHint)
}

// debugTools are the user's debugger settings and home folder.
func (a *App) debugTools() (settings.Debug, string) {
	home, _ := os.UserHomeDir()
	return a.currentSettings().Debug, home
}

// resolveRun resolves a configuration to run with the user's tools.
func (a *App) resolveRun(root string, cfg runconfig.Config) (runconfig.Launch, error) {
	return runconfig.ResolveWith(root, cfg, a.toolsFor(root, cfg))
}

// toolsFor are the tools cfg runs with in root (only Python configurations
// look for one: the others need none).
func (a *App) toolsFor(root string, cfg runconfig.Config) runconfig.Tools {
	if cfg.Type == runconfig.TypePython {
		return a.runTools(root)
	}
	return runconfig.Tools{}
}

// runTools are the programs a run configuration of root runs with: the
// interpreter debugging would use, so Run and Debug agree.
func (a *App) runTools(root string) runconfig.Tools {
	shellenv.Wait()
	st, home := a.debugTools()
	python, err := dap.FindPython(root, st.Python, home)
	if err != nil {
		return runconfig.Tools{}
	}
	return runconfig.Tools{Python: python}
}

// pythonFor is the interpreter of a Python target: the configuration's own
// (a name on PATH, or a path relative to cwd), else the user's.
func (a *App) pythonFor(root, cwd, own string) (string, error) {
	if own == "" {
		st, home := a.debugTools()
		return dap.FindPython(root, st.Python, home)
	}
	return programIn(cwd, own)
}

// programIn resolves a configuration's program: a name on PATH, an absolute
// path, or one relative to cwd.
func programIn(cwd, program string) (string, error) {
	if !strings.ContainsRune(program, '/') {
		p, err := exec.LookPath(program)
		if err != nil {
			return "", fmt.Errorf("%s isn't on your PATH", program)
		}
		return p, nil
	}
	if !filepath.IsAbs(program) {
		program = filepath.Join(cwd, program)
	}
	if _, err := os.Stat(program); err != nil {
		return "", fmt.Errorf("%s doesn't exist", program)
	}
	return program, nil
}

// jsDebug finds js-debug's server and node.
func (a *App) jsDebug() (argv []string, node string, err error) {
	st, home := a.debugTools()
	node, nodeErr := dap.FindNode(st.Node, home)
	argv, err = dap.FindJSDebug(st.JSDebug, node, nodeErr, home)
	return argv, node, err
}

// planConfigDebug plans debugging a Python or Node configuration.
func (a *App) planConfigDebug(root string, cfg runconfig.Config, target runconfig.DebugTarget) (debugPlan, error) {
	what := cfg.Name
	if err := a.debugTrusted(root, what, target.Adapter); err != nil {
		return debugPlan{}, err
	}
	shellenv.Wait()                                                                     // PATH from the login shell, to find the programs
	launch, err := runconfig.ResolveWith(root, cfg, runconfig.Tools{Python: "python3"}) // the interpreter is found below
	if err != nil {
		return debugPlan{}, err
	}
	stopOnEntry := cfg.Debug != nil && cfg.Debug.StopOnEntry
	p := debugPlan{what: what, label: adapterLabels[target.Adapter], before: launch.Steps[:len(launch.Steps)-1], cwd: launch.Cwd, env: launch.Env}
	switch target.Adapter {
	case runconfig.AdapterDebugpy:
		t := *target.Python
		if p.python, err = a.pythonFor(root, launch.Cwd, t.Interpreter); err != nil {
			return debugPlan{}, err
		}
		if t.Program != "" {
			t.Program = filepath.Join(launch.Cwd, t.Program)
		}
		p.adapter = dap.DebugpyAdapter(p.python, launch.Cwd, nil)
		p.launch = dap.PythonLaunch{Python: p.python, Program: t.Program, Module: t.Module, Args: t.Args, Cwd: launch.Cwd, Env: cfg.Env, StopOnEntry: stopOnEntry}.JSON()
	case runconfig.AdapterJSDebug:
		argv, node, err := a.jsDebug()
		if err != nil {
			return debugPlan{}, err
		}
		nl := dap.NodeLaunch{Cwd: launch.Cwd, Env: cfg.Env, StopOnEntry: stopOnEntry}
		t := target.Node
		if t.Script != "" {
			pm := runconfig.PackageManager(launch.Cwd)
			nl.RuntimeExecutable, nl.RuntimeArgs = pm, runconfig.ScriptArgs(pm, t.Script, t.Args)
		} else {
			if nl.RuntimeExecutable, err = nodeRuntime(launch.Cwd, t.Runtime, node); err != nil {
				return debugPlan{}, err
			}
			nl.RuntimeArgs = t.RuntimeArgs
		}
		p.adapter, p.server = dap.JSDebugAdapter(argv, launch.Cwd, nil), true
		p.launch = nl.JSON()
	default:
		return debugPlan{}, fmt.Errorf("%s can't be debugged: only Go, Python, npm and node configurations can.", what)
	}
	return p, nil
}

// nodeRuntime is the node that runs a program: the user's for a bare
// "node", else the configuration's path.
func nodeRuntime(cwd, runtime, node string) (string, error) {
	if runtime == "node" {
		if node == "" {
			return "", dap.ErrNoNode
		}
		return node, nil
	}
	return programIn(cwd, runtime)
}

// builtinDebugger is the built-in adapter for a file: debugpy for Python,
// js-debug for JavaScript and TypeScript, "" for others.
func builtinDebugger(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range dap.PythonFiles {
		if ext == e {
			return runconfig.AdapterDebugpy
		}
	}
	for _, e := range dap.JSFiles {
		if ext == e {
			return runconfig.AdapterJSDebug
		}
	}
	return ""
}

// pytestFile: pytest's default test file names.
var pytestFile = regexp.MustCompile(`^(test_.*|.*_test)\.py$`)

// planFileDebug plans Debug File with a built-in adapter: a Python file as a
// script (under pytest when it is a test file), a JavaScript or TypeScript
// file with node.
func (a *App) planFileDebug(root, path, adapter string) (debugPlan, error) {
	name := filepath.Base(path)
	if err := a.debugTrusted(root, name, adapter); err != nil {
		return debugPlan{}, err
	}
	shellenv.Wait()
	p := debugPlan{what: name, label: adapterLabels[adapter], cwd: root}
	switch adapter {
	case runconfig.AdapterDebugpy:
		var err error
		if p.python, err = a.pythonFor(root, root, ""); err != nil {
			return debugPlan{}, err
		}
		pl := dap.PythonLaunch{Python: p.python, Program: path, Cwd: root}
		if pytestFile.MatchString(name) {
			pl.Program, pl.Module, pl.Args = "", "pytest", []string{path}
		}
		p.adapter, p.launch = dap.DebugpyAdapter(p.python, root, nil), pl.JSON()
	case runconfig.AdapterJSDebug:
		argv, node, err := a.jsDebug()
		if err != nil {
			return debugPlan{}, err
		}
		if node == "" {
			return debugPlan{}, dap.ErrNoNode
		}
		p.adapter, p.server = dap.JSDebugAdapter(argv, root, nil), true
		p.launch = dap.NodeLaunch{Program: path, RuntimeExecutable: node, Cwd: root}.JSON()
	}
	return p, nil
}

// planJSTestDebug plans debugging JavaScript tests: the command a test run
// of them would run (testrun.PlanJSDebug), under js-debug, which attaches to
// every Node process it starts.
func (a *App) planJSTestDebug(root, file string, tests []string) (debugPlan, error) {
	if err := fileInRoot(root, file); err != nil {
		return debugPlan{}, err
	}
	name := filepath.Base(file)
	if len(tests) == 1 {
		name = tests[0]
	}
	if err := a.debugTrusted(root, name, runconfig.AdapterJSDebug); err != nil {
		return debugPlan{}, err
	}
	shellenv.Wait()
	plan, err := testrun.PlanJSDebug(testrun.Request{Lang: testrun.LangJS, Dirs: []string{filepath.Dir(file)}, File: file, Tests: tests})
	if err != nil {
		return debugPlan{}, err
	}
	if len(plan.Steps) != 1 {
		return debugPlan{}, fmt.Errorf("can't debug the tests of %s: their run has %d steps", filepath.Base(file), len(plan.Steps))
	}
	argv, node, err := a.jsDebug()
	if err != nil {
		return debugPlan{}, err
	}
	step := plan.Steps[0]
	if err := jsDebugStepError(file, step); err != nil {
		return debugPlan{}, err
	}
	runtime := step.Program
	if runtime == "node" && node != "" {
		runtime = node
	}
	env := envMap(append(append([]string{}, plan.Env...), step.Env...))
	return debugPlan{
		what: name, label: "js-debug", cwd: plan.Cwd,
		adapter: dap.JSDebugAdapter(argv, plan.Cwd, nil), server: true,
		launch: dap.NodeLaunch{RuntimeExecutable: runtime, RuntimeArgs: step.Args, Cwd: plan.Cwd, Env: env}.JSON(),
	}, nil
}

// jsDebugStepError refuses a test run js-debug cannot launch: one that goes
// through cmd.exe (Windows, a project script), whose exact command line
// (step.CmdLine) js-debug does not pass: it re-quotes Program and Args for
// Node, which cmd.exe does not read.
func jsDebugStepError(file string, step runconfig.Command) error {
	if step.CmdLine == "" {
		return nil
	}
	return fmt.Errorf("can't debug the tests of %s: their run goes through cmd.exe, whose command line the debugger can't pass", filepath.Base(file))
}

// envMap turns KEY=VALUE pairs into a map (later pairs win).
func envMap(pairs []string) map[string]string {
	out := map[string]string{}
	for _, kv := range pairs {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			out[k] = v
		}
	}
	return out
}

// startPlan runs a plan's before commands, then starts its adapter with the
// terminal's environment and the plan's, given the breakpoints of its files.
func (d *DebugAPI) startPlan(id string, p debugPlan, breakpoints Breakpoints) error {
	err := d.app.runPlan(context.Background(), d.app.debugs, d.app.debugConsole(id), id, p, breakpoints)
	if err != nil {
		d.app.debugEvents.finish(id)
	}
	return err
}

// debugConsole is the output function of a local session: Flint's own lines
// and the "before" command's go to the session's debug console.
func (a *App) debugConsole(id string) func(category, text string) {
	return func(category, text string) { a.debugEvents.output(id, category, text) }
}

// runPlan runs p's before commands (their output to out), then starts its
// adapter in mgr under id. Local sessions and a remote session's daemon run
// it with their own manager and output.
func (a *App) runPlan(ctx context.Context, mgr *dap.Manager, out func(category, text string), id string, p debugPlan, breakpoints Breakpoints) error {
	launch := runconfig.Launch{Cwd: p.cwd, Env: append(a.taskEnv(p.cwd), p.env...)}
	for _, step := range p.before {
		if err := runBefore(ctx, out, launch, step); err != nil {
			return err
		}
	}
	p.adapter.Env = append(terminal.Environ(), launch.Env...)
	var err error
	if p.server {
		err = mgr.StartServer(ctx, id, p.adapter, p.launch, breakpoints)
	} else {
		err = mgr.StartAdapter(ctx, id, p.adapter, p.launch, breakpoints)
	}
	if err == nil {
		return nil
	}
	if p.python != "" {
		if hint := dap.DebugpyError(p.python, err); hint != err {
			return hint
		}
	}
	return fmt.Errorf("%s couldn't start debugging %s: %w. Check that it works from a terminal, then try again.", p.label, p.what, err)
}

// debugConfig starts debugging a run configuration of root in mgr under id,
// its console output going to out, and returns the adapter's name
// (runconfig.Adapter…). Trust is checked by the planners (Python, Node); a
// caller that needs it for Delve too (a remote session) checks first.
func (a *App) debugConfig(ctx context.Context, mgr *dap.Manager, out func(category, text string), id, root string, cfg runconfig.Config, breakpoints Breakpoints) (string, error) {
	if target, ok := runconfig.DebugTargetOf(cfg); ok && target.Adapter != runconfig.AdapterDelve {
		p, err := a.planConfigDebug(root, cfg, target)
		if err != nil {
			return target.Adapter, err
		}
		return target.Adapter, a.runPlan(ctx, mgr, out, id, p, breakpoints)
	}
	launch, err := runconfig.Resolve(root, cfg)
	if err != nil {
		return "", err
	}
	if launch.Go == nil {
		return "", fmt.Errorf("%s can't be debugged: only Go, Python, npm and node configurations can.", cfg.Name)
	}
	launch.Env = append(a.taskEnv(launch.Cwd), launch.Env...)
	// Steps are [before?] build run: Delve builds and runs the program itself.
	for _, step := range launch.Steps[:len(launch.Steps)-2] {
		if err := runBefore(ctx, out, launch, step); err != nil {
			return runconfig.AdapterDelve, err
		}
	}
	lc := dap.LaunchConfig{
		Mode:       "debug",
		Program:    launch.Go.Package,
		Args:       launch.Go.Args,
		Cwd:        launch.Cwd,
		BuildFlags: strings.Join(launch.Go.BuildFlags, " "),
	}
	if cfg.Debug != nil {
		lc.StopOnEntry = cfg.Debug.StopOnEntry
	}
	shellenv.Wait()
	return runconfig.AdapterDelve, mgr.StartGo(ctx, id, append(terminal.Environ(), launch.Env...), lc, breakpoints)
}

// DebugTools is what Settings ▸ Debugger shows: the programs Flint would use
// now for a folder, or why there are none.
type DebugTools struct {
	Python       string `json:"python"`
	PythonError  string `json:"pythonError,omitempty"`
	JSDebug      string `json:"jsDebug"`
	JSDebugError string `json:"jsDebugError,omitempty"`
	Node         string `json:"node"`
	NodeError    string `json:"nodeError,omitempty"`
}

// extensionDebugsFile: an extension's debugger for path's language wins
// Debug File over the built-in adapter.
func extensionDebugsFile(path string) bool {
	language, _, ok := lsp.LanguageOf(path)
	if !ok {
		return false
	}
	_, ok = dap.ExtensionDebuggerFor(language)
	return ok
}
