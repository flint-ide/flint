package runconfig

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDebugTargetOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    Config
		want *DebugTarget // nil: not debuggable
	}{
		{"go", Config{Type: TypeGo, Package: "."}, &DebugTarget{Adapter: AdapterDelve}},
		{"python script", Config{Type: TypePython, Program: "app.py", Args: []string{"-v"}},
			&DebugTarget{Adapter: AdapterDebugpy, Python: &PythonTarget{Program: "app.py", Args: []string{"-v"}}}},
		{"pytest", Config{Type: TypePython, Module: "pytest", Args: []string{"tests/test_api.py::test_login", "-x"}},
			&DebugTarget{Adapter: AdapterDebugpy, Python: &PythonTarget{Module: "pytest", Args: []string{"tests/test_api.py::test_login", "-x"}}}},
		{"npm", Config{Type: TypeNpm, Script: "dev", Args: []string{"--port", "3000"}},
			&DebugTarget{Adapter: AdapterJSDebug, Node: &NodeTarget{Script: "dev", Args: []string{"--port", "3000"}}}},
		{"command python3 app.py", Config{Type: TypeCommand, Command: "python3 app.py --debug"},
			&DebugTarget{Adapter: AdapterDebugpy, Python: &PythonTarget{Interpreter: "python3", Program: "app.py", Args: []string{"--debug"}}}},
		{"command python -m pytest -x", Config{Type: TypeCommand, Command: "python", Args: []string{"-m", "pytest", "-x"}},
			&DebugTarget{Adapter: AdapterDebugpy, Python: &PythonTarget{Interpreter: "python", Module: "pytest", Args: []string{"-x"}}}},
		{"command venv python3.12", Config{Type: TypeCommand, Command: ".venv/bin/python3.12 manage.py runserver"},
			&DebugTarget{Adapter: AdapterDebugpy, Python: &PythonTarget{Interpreter: ".venv/bin/python3.12", Program: "manage.py", Args: []string{"runserver"}}}},
		{"command node with flags", Config{Type: TypeCommand, Command: "/usr/bin/node --inspect-brk srv.js"},
			&DebugTarget{Adapter: AdapterJSDebug, Node: &NodeTarget{Runtime: "/usr/bin/node", RuntimeArgs: []string{"--inspect-brk", "srv.js"}}}},
		{"command node --test", Config{Type: TypeCommand, Command: "node", Args: []string{"--test"}},
			&DebugTarget{Adapter: AdapterJSDebug, Node: &NodeTarget{Runtime: "node", RuntimeArgs: []string{"--test"}}}},
		{"quoted shell line", Config{Type: TypeCommand, Command: `python3 "my app.py"`}, nil},
		{"shell operators", Config{Type: TypeCommand, Command: "python3 app.py && echo done"}, nil},
		{"variables", Config{Type: TypeCommand, Command: "python3 $APP"}, nil},
		{"interpreter flags", Config{Type: TypeCommand, Command: "python3 -u app.py"}, nil},
		{"python -c", Config{Type: TypeCommand, Command: "python3", Args: []string{"-c", "print(1)"}}, nil},
		{"python REPL", Config{Type: TypeCommand, Command: "python3"}, nil},
		{"node REPL", Config{Type: TypeCommand, Command: "node"}, nil},
		{"not python", Config{Type: TypeCommand, Command: "pythonista app.py"}, nil},
		{"ls", Config{Type: TypeCommand, Command: "ls", Args: []string{"-la"}}, nil},
		{"make", Config{Type: TypeMake, Target: "build"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := DebugTargetOf(tc.c)
			if tc.want == nil {
				if ok {
					t.Fatalf("DebugTargetOf = %+v, want not debuggable", got)
				}
				return
			}
			if !ok || !reflect.DeepEqual(got, *tc.want) {
				t.Fatalf("DebugTargetOf = %+v (%v), want %+v", got, ok, *tc.want)
			}
			if caps := CapabilitiesOf(tc.c); !caps.Debug || caps.Debugger != tc.want.Adapter {
				t.Errorf("CapabilitiesOf = %+v", caps)
			}
		})
	}
}

func TestDebugAdapterNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    Config
		ok   bool
	}{
		{"dlv for go", Config{Type: TypeGo, Package: ".", Debug: &Debug{Adapter: "dlv"}}, true},
		{"debugpy for python", Config{Type: TypePython, Module: "pytest", Debug: &Debug{Adapter: "debugpy"}}, true},
		{"js-debug for npm", Config{Type: TypeNpm, Script: "dev", Debug: &Debug{Adapter: "js-debug"}}, true},
		{"js-debug for node", Config{Type: TypeCommand, Command: "node srv.js", Debug: &Debug{Adapter: "js-debug"}}, true},
		{"dlv on a make configuration (as before)", Config{Type: TypeMake, Debug: &Debug{Adapter: "dlv"}}, true},
		{"debugpy for go", Config{Type: TypeGo, Package: ".", Debug: &Debug{Adapter: "debugpy"}}, false},
		{"dlv for npm", Config{Type: TypeNpm, Script: "dev", Debug: &Debug{Adapter: "dlv"}}, false},
		{"a path", Config{Type: TypePython, Module: "pytest", Debug: &Debug{Adapter: "/tmp/evil"}}, false},
	} {
		tc.c.ID, tc.c.Name = "a", "a"
		if err := Validate(tc.c); (err == nil) != tc.ok {
			t.Errorf("%s: Validate = %v", tc.name, err)
		}
	}
}

func TestResolvePython(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name  string
		c     Config
		tools Tools
		label string
	}{
		{"script with the default interpreter", Config{Type: TypePython, Program: "app.py", Args: []string{"a b"}}, Tools{}, "python3 app.py 'a b'"},
		{"module with the user's interpreter", Config{Type: TypePython, Module: "pytest", Args: []string{"-x"}}, Tools{Python: "/w/.venv/bin/python"}, "/w/.venv/bin/python -m pytest -x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.c.ID, tc.c.Name = "a", "a"
			l, err := ResolveWith(root, tc.c, tc.tools)
			if err != nil {
				t.Fatal(err)
			}
			if len(l.Steps) != 1 || l.Steps[0].Label != tc.label {
				t.Fatalf("steps = %+v, want %q", l.Steps, tc.label)
			}
			if l.Python == nil || l.Python.Interpreter != l.Steps[0].Program {
				t.Errorf("python target = %+v", l.Python)
			}
		})
	}
	// Resolve is ResolveWith with the defaults.
	l, err := Resolve(root, Config{ID: "a", Name: "a", Type: TypePython, Program: "app.py"})
	if err != nil || l.Steps[0].Program != "python3" {
		t.Errorf("Resolve = %+v, %v", l, err)
	}
}

func TestScriptArgs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pnpm-lock.yaml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		pm   string
		args []string
		want []string
	}{
		{"npm", nil, []string{"run", "dev"}},
		{"npm", []string{"-p", "1"}, []string{"run", "dev", "--", "-p", "1"}},
		{PackageManager(dir), []string{"-p", "1"}, []string{"run", "dev", "-p", "1"}},
	} {
		if got := ScriptArgs(tc.pm, "dev", tc.args); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ScriptArgs(%s, %v) = %v, want %v", tc.pm, tc.args, got, tc.want)
		}
	}
}
