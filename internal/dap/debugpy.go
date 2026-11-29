package dap

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Python debugging goes through debugpy's adapter (`python -m
// debugpy.adapter`) over stdio, run by the interpreter that runs the program:
// debugpy has to be installed for it.

// PythonFiles are the files whose breakpoints debugpy takes.
var PythonFiles = []string{".py"}

// venvPythons are the folder's virtualenv interpreters, in the order tried.
var venvPythons = []string{".venv/bin/python", "venv/bin/python"}

// ErrNoPython: no interpreter was found.
var ErrNoPython = errors.New("No Python interpreter found: Flint looked for .venv/bin/python and venv/bin/python in the folder, then python3 and python on your PATH. Set one in Settings ▸ Debugger ▸ Python interpreter.")

// FindPython picks the Python interpreter for the folder root: the setting
// (a name on PATH, an absolute path or ~/…, see ToolPath), else the folder's
// .venv or venv interpreter (when root is set), else python3 or python on PATH. A virtualenv's
// interpreter is returned as its path inside the folder (Python finds the
// environment from it), after checking that it, links followed, is an
// executable file.
func FindPython(root, setting, home string) (string, error) {
	if setting != "" {
		return ToolPath(setting, home)
	}
	for _, rel := range venvPythons {
		if root == "" {
			break
		}
		p := filepath.Join(root, rel)
		if executableFile(p) {
			return p, nil
		}
	}
	for _, name := range []string{"python3", "python"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", ErrNoPython
}

// ToolPath resolves a debugger setting: a bare name is looked up on PATH; an
// absolute path or one starting with ~/ must be an executable file.
func ToolPath(setting, home string) (string, error) {
	p := setting
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home == "" {
			return "", fmt.Errorf("%s: no home folder to expand ~ in", setting)
		}
		p = filepath.Join(home, rest)
	}
	if !strings.ContainsRune(p, '/') {
		found, err := exec.LookPath(p)
		if err != nil {
			return "", fmt.Errorf("%s is not on your PATH", setting)
		}
		return found, nil
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%s must be an absolute path (or a name on your PATH)", setting)
	}
	if !executableFile(p) {
		return "", fmt.Errorf("%s is not an executable file", setting)
	}
	return p, nil
}

// executableFile: p, links followed, is a regular file someone may execute.
func executableFile(p string) bool {
	m := fileMode(p)
	return m.IsRegular() && m&0o111 != 0
}

// DebugpyAdapter is debugpy's adapter run by python in dir.
func DebugpyAdapter(python, dir string, env []string) Adapter {
	return Adapter{
		Argv: []string{python, "-m", "debugpy.adapter"}, Env: env, Dir: dir, ID: "debugpy",
		ExceptionFilters: []string{"uncaught"}, Files: PythonFiles,
	}
}

// PythonLaunch is what debugpy launches: a script (Program) or a module.
type PythonLaunch struct {
	Python      string
	Program     string
	Module      string
	Args        []string
	Cwd         string
	Env         map[string]string
	StopOnEntry bool
}

// JSON is debugpy's launch request arguments. Output comes back as output
// events (internalConsole, redirectOutput); subprocesses aren't followed.
func (l PythonLaunch) JSON() json.RawMessage {
	args := map[string]any{
		"type":           "debugpy",
		"request":        "launch",
		"args":           nonNil(l.Args),
		"cwd":            l.Cwd,
		"python":         []string{l.Python},
		"console":        "internalConsole",
		"redirectOutput": true,
		"justMyCode":     true,
		"subProcess":     false,
		"stopOnEntry":    l.StopOnEntry,
	}
	if l.Module != "" {
		args["module"] = l.Module
	} else {
		args["program"] = l.Program
	}
	if len(l.Env) > 0 {
		args["env"] = l.Env
	}
	b, _ := json.Marshal(args)
	return b
}

// noDebugpy is Python's error when debugpy isn't installed
// ("No module named 'debugpy'"; older versions don't quote it).
var noDebugpy = regexp.MustCompile(`No module named '?debugpy\b`)

// DebugpyError turns a failed start into what to do: install debugpy for
// the interpreter when it is missing.
func DebugpyError(python string, err error) error {
	if err != nil && noDebugpy.MatchString(err.Error()) {
		return fmt.Errorf("debugpy isn't installed for %s. Install it with `%s -m pip install debugpy` (or add it to the project's dev dependencies), then try again. Settings ▸ Debugger chooses another interpreter.", python, python)
	}
	return err
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// fileMode is p's mode, links followed (irregular when it doesn't exist).
func fileMode(p string) os.FileMode {
	info, err := os.Stat(p)
	if err != nil {
		return os.ModeIrregular
	}
	return info.Mode()
}
