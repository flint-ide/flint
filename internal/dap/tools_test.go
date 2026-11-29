package dap

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeExe writes an executable file (or, with mode 0o644, a plain one).
func fakeExe(t *testing.T, path string, mode os.FileMode) string {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte("#!/bin/sh\n"), mode))
	return path
}

func TestFindPython(t *testing.T) {
	sys := t.TempDir()
	systemPython := fakeExe(t, filepath.Join(sys, "python3"), 0o755)
	home := t.TempDir()
	homePython := fakeExe(t, filepath.Join(home, "py", "python"), 0o755)
	for _, tc := range []struct {
		name    string
		setup   func(root string)
		setting string
		path    string
		want    func(root string) string
		wantErr string
	}{
		{name: "setting on PATH", setting: "python3", path: sys, want: func(string) string { return systemPython }},
		{name: "setting under home", setting: "~/py/python", want: func(string) string { return homePython }},
		{name: "setting missing", setting: "/nope/python", wantErr: "not an executable file"},
		{name: "setting relative", setting: "./python", wantErr: "absolute"},
		{
			name: ".venv first",
			setup: func(root string) {
				fakeExe(t, filepath.Join(root, ".venv/bin/python"), 0o755)
				fakeExe(t, filepath.Join(root, "venv/bin/python"), 0o755)
			},
			path: sys, want: func(root string) string { return filepath.Join(root, ".venv/bin/python") },
		},
		{
			name:  "venv",
			setup: func(root string) { fakeExe(t, filepath.Join(root, "venv/bin/python"), 0o755) },
			path:  sys, want: func(root string) string { return filepath.Join(root, "venv/bin/python") },
		},
		{
			name: ".venv linking to the system interpreter",
			setup: func(root string) {
				must(t, os.MkdirAll(filepath.Join(root, ".venv/bin"), 0o755))
				must(t, os.Symlink(systemPython, filepath.Join(root, ".venv/bin/python")))
			},
			want: func(root string) string { return filepath.Join(root, ".venv/bin/python") },
		},
		{
			name:  "a .venv python that isn't executable is skipped",
			setup: func(root string) { fakeExe(t, filepath.Join(root, ".venv/bin/python"), 0o644) },
			path:  sys, want: func(string) string { return systemPython },
		},
		{name: "PATH", path: sys, want: func(string) string { return systemPython }},
		{name: "none", path: t.TempDir(), wantErr: "No Python interpreter found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.setup != nil {
				tc.setup(root)
			}
			t.Setenv("PATH", tc.path)
			got, err := FindPython(root, tc.setting, home)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("FindPython = %q, %v; want error %q", got, err, tc.wantErr)
				}
				return
			}
			must(t, err)
			if want := tc.want(root); got != want {
				t.Errorf("FindPython = %q, want %q", got, want)
			}
		})
	}
}

func TestFindJSDebug(t *testing.T) {
	bin := t.TempDir()
	adapter := fakeExe(t, filepath.Join(bin, "js-debug-adapter"), 0o755)
	server := fakeExe(t, filepath.Join(t.TempDir(), "js-debug/src/dapDebugServer.js"), 0o644)
	masonHome := t.TempDir()
	mason := fakeExe(t, filepath.Join(masonHome, masonJSDebug), 0o644)
	noNode := errors.New("no node here")
	for _, tc := range []struct {
		name, setting, path, home, node string
		want                            []string
		wantErr                         string
	}{
		{name: "setting: server script", setting: server, node: "/usr/bin/node", want: []string{"/usr/bin/node", server}},
		{name: "setting: executable", setting: adapter, want: []string{adapter}},
		{name: "setting: name on PATH", setting: "js-debug-adapter", path: bin, want: []string{adapter}},
		{name: "setting: missing script", setting: "/nope/dapDebugServer.js", node: "/usr/bin/node", wantErr: "doesn't exist"},
		{name: "setting: script without node", setting: server, wantErr: "no node here"},
		{name: "PATH", path: bin, home: masonHome, want: []string{adapter}},
		{name: "Mason", path: t.TempDir(), home: masonHome, node: "/usr/bin/node", want: []string{"/usr/bin/node", mason}},
		{name: "none", path: t.TempDir(), home: t.TempDir(), node: "/usr/bin/node", wantErr: "github.com/microsoft/vscode-js-debug/releases"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", tc.path)
			var nodeErr error
			if tc.node == "" {
				nodeErr = noNode
			}
			got, err := FindJSDebug(tc.setting, tc.node, nodeErr, tc.home)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("FindJSDebug = %q, %v; want error %q", got, err, tc.wantErr)
				}
				return
			}
			must(t, err)
			if strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Errorf("FindJSDebug = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDebugpyErrorSaysHowToInstall(t *testing.T) {
	err := DebugpyError("/w/.venv/bin/python", errors.New("debug adapter connection closed: /w/.venv/bin/python: No module named debugpy"))
	if !strings.Contains(err.Error(), "`/w/.venv/bin/python -m pip install debugpy`") {
		t.Errorf("err = %v", err)
	}
	err = DebugpyError("python3", errors.New("python3: Error while finding module specification for 'debugpy.adapter' (ModuleNotFoundError: No module named 'debugpy')"))
	if !strings.Contains(err.Error(), "`python3 -m pip install debugpy`") {
		t.Errorf("quoted module: err = %v", err)
	}
	other := errors.New("launch: no such file")
	if DebugpyError("python3", other) != other {
		t.Error("another error was rewritten")
	}
}

func TestLaunchArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  json.RawMessage
		want string
	}{
		{
			"debugpy script",
			PythonLaunch{Python: "/w/.venv/bin/python", Program: "/w/app.py", Args: []string{"--port", "8000"}, Cwd: "/w", Env: map[string]string{"DEBUG": "1"}}.JSON(),
			`{"args":["--port","8000"],"console":"internalConsole","cwd":"/w","env":{"DEBUG":"1"},"justMyCode":true,"program":"/w/app.py","python":["/w/.venv/bin/python"],"redirectOutput":true,"request":"launch","stopOnEntry":false,"subProcess":false,"type":"debugpy"}`,
		},
		{
			"debugpy module",
			PythonLaunch{Python: "python3", Module: "pytest", Args: []string{"tests/test_api.py::test_login"}, Cwd: "/w", StopOnEntry: true}.JSON(),
			`{"args":["tests/test_api.py::test_login"],"console":"internalConsole","cwd":"/w","justMyCode":true,"module":"pytest","python":["python3"],"redirectOutput":true,"request":"launch","stopOnEntry":true,"subProcess":false,"type":"debugpy"}`,
		},
		{
			"node program",
			NodeLaunch{Program: "/w/srv.js", RuntimeExecutable: "/usr/bin/node", RuntimeArgs: []string{"--enable-source-maps"}, Args: []string{"-v"}, Cwd: "/w"}.JSON(),
			`{"args":["-v"],"autoAttachChildProcesses":true,"console":"internalConsole","cwd":"/w","name":"Flint","outputCapture":"std","program":"/w/srv.js","request":"launch","runtimeArgs":["--enable-source-maps"],"runtimeExecutable":"/usr/bin/node","sourceMaps":true,"stopOnEntry":false,"type":"pwa-node"}`,
		},
		{
			"npm script",
			NodeLaunch{RuntimeExecutable: "pnpm", RuntimeArgs: []string{"run", "dev"}, Cwd: "/w", Env: map[string]string{"PORT": "3000"}}.JSON(),
			`{"autoAttachChildProcesses":true,"console":"internalConsole","cwd":"/w","env":{"PORT":"3000"},"name":"Flint","outputCapture":"std","request":"launch","runtimeArgs":["run","dev"],"runtimeExecutable":"pnpm","sourceMaps":true,"stopOnEntry":false,"type":"pwa-node"}`,
		},
	} {
		if string(tc.got) != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, tc.got, tc.want)
		}
	}
}
