package runconfig

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The debug adapters a configuration can name (Debug.Adapter).
const (
	AdapterDelve   = "dlv"
	AdapterDebugpy = "debugpy"
	AdapterJSDebug = "js-debug"
)

// DebugTarget is how a configuration is debugged.
type DebugTarget struct {
	// Adapter is AdapterDelve, AdapterDebugpy or AdapterJSDebug.
	Adapter string
	// Python is set for debugpy, Node for js-debug; Delve takes Launch.Go.
	Python *PythonTarget
	Node   *NodeTarget
}

// PythonTarget is a Python program to run or debug: a script or a module.
type PythonTarget struct {
	// Interpreter is the configuration's own ("python3", "/usr/bin/python3",
	// ".venv/bin/python" relative to Cwd); "" for a python configuration,
	// which uses the user's interpreter (Tools.Python, the debug.python setting).
	Interpreter string   `json:"interpreter"`
	Program     string   `json:"program,omitempty"`
	Module      string   `json:"module,omitempty"`
	Args        []string `json:"args"`
}

// NodeTarget is a Node program to debug: an npm script, run by the
// project's package manager, or node with its arguments.
type NodeTarget struct {
	// Script (npm): the package.json script, with Args after it.
	Script string
	// Runtime (node): the program as written ("node", "/usr/bin/node");
	// RuntimeArgs are all of its arguments, flags and script.
	Runtime     string
	RuntimeArgs []string
	Args        []string
}

// ScriptArgs are the package manager's arguments that run script with args
// (what Resolve runs for an npm configuration).
func ScriptArgs(pm, script string, args []string) []string {
	return scriptCommand(pm, script, args).Args
}

var (
	pythonName = regexp.MustCompile(`^python(3(\.[0-9]+)?)?$`)
	nodeName   = regexp.MustCompile(`^node$`)
)

// DebugTargetOf says whether c can be debugged, and with what: go with
// Delve; python, and command configurations running a Python script or
// module, with debugpy; npm, and command configurations running node, with
// js-debug. A command given as a shell line counts when it is made of plain
// words only (no quotes, variables or operators), so splitting it is exact.
func DebugTargetOf(c Config) (DebugTarget, bool) {
	switch c.Type {
	case TypeGo:
		return DebugTarget{Adapter: AdapterDelve}, true
	case TypePython:
		return DebugTarget{Adapter: AdapterDebugpy, Python: &PythonTarget{Program: c.Program, Module: c.Module, Args: slices.Clone(c.Args)}}, true
	case TypeNpm:
		if c.Script == "" {
			return DebugTarget{}, false
		}
		return DebugTarget{Adapter: AdapterJSDebug, Node: &NodeTarget{Script: c.Script, Args: slices.Clone(c.Args)}}, true
	case TypeCommand:
		program, args := c.Command, c.Args
		if len(args) == 0 {
			words, ok := plainWords(c.Command)
			if !ok || len(words) == 0 {
				return DebugTarget{}, false
			}
			program, args = words[0], words[1:]
		}
		return commandTarget(program, args)
	}
	return DebugTarget{}, false
}

func commandTarget(program string, args []string) (DebugTarget, bool) {
	base := filepath.Base(program)
	switch {
	case pythonName.MatchString(base):
		t := PythonTarget{Interpreter: program}
		switch {
		case len(args) >= 2 && args[0] == "-m" && moduleName.MatchString(args[1]):
			t.Module, t.Args = args[1], slices.Clone(args[2:])
		case len(args) >= 1 && args[0] != "" && !strings.HasPrefix(args[0], "-"):
			t.Program, t.Args = args[0], slices.Clone(args[1:])
		default:
			// Interpreter flags (-u, -X dev), -c code or a REPL: run only.
			return DebugTarget{}, false
		}
		return DebugTarget{Adapter: AdapterDebugpy, Python: &t}, true
	case nodeName.MatchString(base):
		if len(args) == 0 {
			return DebugTarget{}, false // a REPL
		}
		return DebugTarget{Adapter: AdapterJSDebug, Node: &NodeTarget{Runtime: program, RuntimeArgs: slices.Clone(args)}}, true
	}
	return DebugTarget{}, false
}

// plainWords splits a shell line made only of plain words (letters, digits,
// -_./=:,+@% and spaces); anything else (quotes, $, operators, globs) makes
// the split inexact and is refused.
func plainWords(line string) ([]string, bool) {
	for _, r := range line {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == ' ' || strings.ContainsRune("-_./=:,+@%", r)) {
			return nil, false
		}
	}
	return strings.Fields(line), true
}

// validateAdapter checks Debug.Adapter: a known name and, for a
// configuration that can be debugged, the adapter it debugs with.
func validateAdapter(c Config) error {
	if c.Debug == nil || c.Debug.Adapter == "" {
		return nil
	}
	a := c.Debug.Adapter
	if a != AdapterDelve && a != AdapterDebugpy && a != AdapterJSDebug {
		return fmt.Errorf("unknown debug adapter %q (supported: dlv, debugpy, js-debug)", a)
	}
	if t, ok := DebugTargetOf(c); ok && t.Adapter != a {
		return fmt.Errorf("debug adapter %q doesn't debug this configuration: it debugs with %s", a, t.Adapter)
	}
	return nil
}
