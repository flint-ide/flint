package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"flint/internal/dap"
	"flint/internal/lsp"
	"flint/internal/runconfig"
)

// debugFakes puts fake python3, node and js-debug-adapter on PATH; each
// leaves a mark in the returned folder when it runs.
func debugFakes(t *testing.T) (bin, marks string) {
	t.Helper()
	bin, marks = t.TempDir(), t.TempDir()
	for _, name := range []string{"python3", "node", "js-debug-adapter", "pnpm"} {
		script := "#!/bin/sh\ntouch " + filepath.Join(marks, name) + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	return bin, marks
}

func debugProject(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"app.py":              "print(1)\n",
		"tests/test_api.py":   "def test_a(): pass\n",
		"srv.ts":              "console.log(1)\n",
		"package.json":        `{"scripts": {"dev": "node srv.ts", "test": "node --test"}}`,
		"pnpm-lock.yaml":      "",
		"lib/math.test.js":    "import test from 'node:test'\ntest('adds', () => {})\n",
		".venv/bin/python":    "#!/bin/sh\n",
		".venv/pyvenv.cfg":    "",
		"node_modules/.keep":  "",
		"node_modules/.bin/x": "",
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.Contains(name, "bin/") {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestPythonAndNodeDebuggingNeedATrustedFolder(t *testing.T) {
	_, marks := debugFakes(t)
	root := debugProject(t)
	d := &DebugAPI{app: &App{configDir: t.TempDir()}}
	bps := Breakpoints{}
	for _, tc := range []struct {
		name  string
		start func() error
		want  string
	}{
		{"python configuration", func() error {
			return d.Start("1", root, runconfig.Config{ID: "a", Name: "App", Type: runconfig.TypePython, Program: "app.py"}, bps)
		}, "Debugging App is off in Restricted Mode, because debugpy runs this folder's code (and its .venv's Python)"},
		{"npm configuration", func() error {
			return d.Start("1", root, runconfig.Config{ID: "a", Name: "Dev", Type: runconfig.TypeNpm, Script: "dev"}, bps)
		}, "Debugging Dev is off in Restricted Mode, because js-debug runs this folder's code"},
		{"python file", func() error { return d.StartFile("1", root, filepath.Join(root, "app.py"), bps) }, "Debugging app.py is off in Restricted Mode"},
		{"typescript file", func() error { return d.StartFile("1", root, filepath.Join(root, "srv.ts"), bps) }, "Debugging srv.ts is off in Restricted Mode"},
		{"javascript test", func() error {
			return d.StartJSTest("1", root, filepath.Join(root, "lib/math.test.js"), []string{"adds"}, bps)
		}, "Debugging adds is off in Restricted Mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, tc.start(), tc.want, "Run Trust Folder")
		})
	}
	if ran, _ := os.ReadDir(marks); len(ran) > 0 {
		t.Errorf("programs ran in an untrusted folder: %v", ran)
	}
}

func TestExtensionDebuggerStillWinsDebugFile(t *testing.T) {
	debugFakes(t)
	root := debugProject(t)
	dap.SetExtensionDebuggers([]dap.ExtensionDebugger{{Type: "py-ext", Label: "Python (ext)", Languages: []string{"python"}, Source: "me.python"}})
	t.Cleanup(func() { dap.SetExtensionDebuggers(nil) })
	if lang, _, _ := lsp.LanguageOf("app.py"); lang != "python" {
		t.Skipf(".py is %q", lang)
	}
	events, _ := newTestDebugEvents()
	d := &DebugAPI{app: &App{configDir: t.TempDir(), debugEvents: events}}
	wantError(t, d.StartFile("1", root, filepath.Join(root, "app.py"), Breakpoints{}), "Python (ext) (from the extension me.python)")
}

func launchArgs(t *testing.T, p debugPlan) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(p.launch, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDebugPlans(t *testing.T) {
	bin, _ := debugFakes(t)
	root := debugProject(t)
	a := &App{configDir: t.TempDir()}
	if err := a.setTrust(root, true); err != nil {
		t.Fatal(err)
	}
	venv := filepath.Join(root, ".venv/bin/python")
	plan := func(cfg runconfig.Config) debugPlan {
		t.Helper()
		cfg.ID = "a"
		target, ok := runconfig.DebugTargetOf(cfg)
		if !ok {
			t.Fatalf("%s isn't debuggable", cfg.Name)
		}
		p, err := a.planConfigDebug(root, cfg, target)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	p := plan(runconfig.Config{Name: "App", Type: runconfig.TypePython, Program: "app.py", Args: []string{"-v"}, Before: "make gen", Env: map[string]string{"DEBUG": "1"}})
	if !reflect.DeepEqual(p.adapter.Argv, []string{venv, "-m", "debugpy.adapter"}) || p.server || p.python != venv {
		t.Errorf("python adapter = %+v", p.adapter)
	}
	if m := launchArgs(t, p); m["program"] != filepath.Join(root, "app.py") || m["cwd"] != root || !reflect.DeepEqual(m["env"], map[string]any{"DEBUG": "1"}) {
		t.Errorf("python launch = %v", m)
	}
	if len(p.before) != 1 || p.before[0].Label != "make gen" {
		t.Errorf("before = %+v", p.before)
	}

	p = plan(runconfig.Config{Name: "Tests", Type: runconfig.TypeCommand, Command: "python3 -m pytest -x"})
	if p.python != filepath.Join(bin, "python3") {
		t.Errorf("a command's own interpreter is %q", p.python)
	}
	if m := launchArgs(t, p); m["module"] != "pytest" || !reflect.DeepEqual(m["args"], []any{"-x"}) {
		t.Errorf("pytest launch = %v", m)
	}

	p = plan(runconfig.Config{Name: "Dev", Type: runconfig.TypeNpm, Script: "dev", Args: []string{"--port", "3000"}})
	if !p.server || !reflect.DeepEqual(p.adapter.Argv, []string{filepath.Join(bin, "js-debug-adapter")}) || p.adapter.ID != "pwa-node" {
		t.Errorf("js-debug adapter = %+v", p.adapter)
	}
	if m := launchArgs(t, p); m["runtimeExecutable"] != "pnpm" || !reflect.DeepEqual(m["runtimeArgs"], []any{"run", "dev", "--port", "3000"}) {
		t.Errorf("npm launch = %v", m)
	}

	p = plan(runconfig.Config{Name: "Server", Type: runconfig.TypeCommand, Command: "node --enable-source-maps srv.ts"})
	if m := launchArgs(t, p); m["runtimeExecutable"] != filepath.Join(bin, "node") || !reflect.DeepEqual(m["runtimeArgs"], []any{"--enable-source-maps", "srv.ts"}) {
		t.Errorf("node launch = %v", m)
	}

	p, err := a.planFileDebug(root, filepath.Join(root, "tests/test_api.py"), runconfig.AdapterDebugpy)
	if err != nil {
		t.Fatal(err)
	}
	if m := launchArgs(t, p); m["module"] != "pytest" || !reflect.DeepEqual(m["args"], []any{filepath.Join(root, "tests/test_api.py")}) {
		t.Errorf("pytest file launch = %v", m)
	}
	p, err = a.planFileDebug(root, filepath.Join(root, "srv.ts"), runconfig.AdapterJSDebug)
	if err != nil {
		t.Fatal(err)
	}
	if m := launchArgs(t, p); m["program"] != filepath.Join(root, "srv.ts") || m["runtimeExecutable"] != filepath.Join(bin, "node") {
		t.Errorf("node file launch = %v", m)
	}

	test := filepath.Join(root, "lib/math.test.js")
	p, err = a.planJSTestDebug(root, test, []string{"adds"})
	if err != nil {
		t.Fatal(err)
	}
	m := launchArgs(t, p)
	args, _ := json.Marshal(m["runtimeArgs"])
	if m["runtimeExecutable"] != filepath.Join(bin, "node") || !strings.Contains(string(args), `"--test"`) || !strings.Contains(string(args), "--test-name-pattern=") || !strings.Contains(string(args), test) {
		t.Errorf("test launch = %v", m)
	}
	env, _ := m["env"].(map[string]any)
	if path, _ := env["PATH"].(string); !strings.HasPrefix(path, filepath.Join(root, "node_modules", ".bin")) {
		t.Errorf("test environment = %v, want the plan's PATH", env)
	}
	if p.cwd != root {
		t.Errorf("cwd = %s", p.cwd)
	}
}

func TestDebugToolsReportsWhatIsMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	d := &DebugAPI{app: &App{configDir: t.TempDir()}}
	got := d.Tools("")
	if got.Python != "" || !strings.Contains(got.PythonError, "No Python interpreter") ||
		!strings.Contains(got.NodeError, "node isn't on your PATH") || !strings.Contains(got.JSDebugError, "vscode-js-debug/releases") {
		t.Errorf("Tools = %+v", got)
	}
}

func TestNotDebuggableConfiguration(t *testing.T) {
	root := debugProject(t)
	d := &DebugAPI{app: &App{configDir: t.TempDir()}}
	err := d.Start("1", root, runconfig.Config{ID: "m", Name: "Build", Type: runconfig.TypeMake}, Breakpoints{})
	wantError(t, err, "Build can't be debugged: only Go, Python, npm and node configurations can.")
}

// On Windows a test run through a project script goes through cmd.exe with an
// exact command line (CmdLine), which js-debug cannot pass: refused.
func TestJSDebugStepError(t *testing.T) {
	cases := []struct {
		name string
		step runconfig.Command
		want string // substring of the error; "" for none
	}{
		{"node with arguments", runconfig.NewCommand("node", "--test", "a.test.js"), ""},
		{"a project script through cmd.exe", runconfig.Command{Program: "cmd.exe", CmdLine: `cmd.exe /d /s /c "npm test"`}, "goes through cmd.exe"},
	}
	for _, tt := range cases {
		err := jsDebugStepError(filepath.Join("pkg", "a.test.js"), tt.step)
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("%s: %v, want none", tt.name, err)
		case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "a.test.js")):
			t.Errorf("%s: %v, want %q naming the file", tt.name, err, tt.want)
		}
	}
}
