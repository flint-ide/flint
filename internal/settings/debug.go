package settings

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

// Debug configures the debuggers' programs (Settings ▸ Debugger): what runs
// Python and Node programs under the debugger. They are the user's choice,
// never a project's: a repository can't pick the adapter's program.
type Debug struct {
	// Python is the interpreter for python run configurations and debugpy;
	// empty: the folder's .venv/venv, then python3 and python on PATH.
	Python string `json:"python"`
	// JSDebug is js-debug's DAP server: the path of dapDebugServer.js, or of
	// a program that starts it (Mason's js-debug-adapter); empty:
	// js-debug-adapter on PATH, then Mason's install.
	JSDebug string `json:"jsDebug"`
	// Node runs dapDebugServer.js and the program; empty: node on PATH.
	Node string `json:"node"`
}

// maxToolPath bounds a debugger program's path.
const maxToolPath = 1024

// CheckDebug reports a value that would not be saved.
func CheckDebug(d Debug) error {
	for _, f := range []struct{ key, value string }{{"debug.python", d.Python}, {"debug.jsDebug", d.JSDebug}, {"debug.node", d.Node}} {
		if err := CheckToolPath(f.value); err != nil {
			return fmt.Errorf("%s: %w", f.key, err)
		}
	}
	return nil
}

// CheckToolPath accepts a program as a bare name (looked up on PATH), an
// absolute path or a path under ~/ — never one relative to the project,
// which would run the project's file, nor one that reads as an option.
func CheckToolPath(p string) error {
	switch {
	case p == "":
		return nil
	case len(p) > maxToolPath:
		return fmt.Errorf("path longer than %d characters", maxToolPath)
	case p != strings.TrimSpace(p) || strings.ContainsFunc(p, unicode.IsControl):
		return fmt.Errorf("invalid path %q", p)
	case strings.HasPrefix(p, "-"):
		return fmt.Errorf("path %q may not start with -", p)
	case strings.ContainsRune(p, '/') && !filepath.IsAbs(p) && !strings.HasPrefix(p, "~/"):
		return errors.New("must be a name on your PATH, an absolute path or a path under ~/")
	}
	return nil
}

// normalizeDebug drops values that would not be saved.
func normalizeDebug(d Debug) Debug {
	for _, v := range []*string{&d.Python, &d.JSDebug, &d.Node} {
		if CheckToolPath(*v) != nil {
			*v = ""
		}
	}
	return d
}
