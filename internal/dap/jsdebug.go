package dap

import (
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
)

// Node and TypeScript debugging goes through js-debug's DAP server
// (vscode-js-debug's dapDebugServer.js, run by node; or Mason's
// js-debug-adapter, which starts it), over TCP with a child session per
// debugged process (see StartServer). Flint downloads nothing: the user
// installs js-debug and, when Flint can't find it, sets its path.

// JSFiles are the files whose breakpoints js-debug takes.
var JSFiles = []string{".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts"}

// masonJSDebug is where Mason (Neovim) installs js-debug, under the home folder.
const masonJSDebug = ".local/share/nvim/mason/packages/js-debug-adapter/js-debug/src/dapDebugServer.js"

// ErrNoJSDebug says how to get js-debug.
var ErrNoJSDebug = errors.New("js-debug isn't installed. Download js-debug-dap-<version>.tar.gz from https://github.com/microsoft/vscode-js-debug/releases, unpack it, and set Settings ▸ Debugger ▸ js-debug to the path of js-debug/src/dapDebugServer.js (or install Mason's js-debug-adapter so it is on your PATH).")

// ErrNoNode: node isn't on PATH.
var ErrNoNode = errors.New("node isn't on your PATH. Install Node.js, or set Settings ▸ Debugger ▸ Node to its path.")

// FindNode is the setting (see ToolPath) or node on PATH.
func FindNode(setting, home string) (string, error) {
	if setting != "" {
		return ToolPath(setting, home)
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p, nil
	}
	return "", ErrNoNode
}

// FindJSDebug returns the command line that starts js-debug's DAP server
// (Flint adds the port and host): the setting — a .js file run by node, or
// an executable that starts the server —, else js-debug-adapter on PATH,
// else Mason's dapDebugServer.js under home. node is needed for a .js file
// only; nodeErr is why there is none.
func FindJSDebug(setting, node string, nodeErr error, home string) ([]string, error) {
	script := ""
	switch {
	case setting != "":
		p := setting
		if rest, ok := strings.CutPrefix(p, "~/"); ok && home != "" {
			p = filepath.Join(home, rest)
		}
		if !strings.HasSuffix(strings.ToLower(p), ".js") {
			exe, err := ToolPath(setting, home)
			if err != nil {
				return nil, err
			}
			return []string{exe}, nil
		}
		if !filepath.IsAbs(p) {
			return nil, errors.New(setting + " must be an absolute path")
		}
		if !regularFile(p) {
			return nil, errors.New(setting + " doesn't exist")
		}
		script = p
	default:
		if p, err := exec.LookPath("js-debug-adapter"); err == nil {
			return []string{p}, nil
		}
		if home == "" || !regularFile(filepath.Join(home, masonJSDebug)) {
			return nil, ErrNoJSDebug
		}
		script = filepath.Join(home, masonJSDebug)
	}
	if node == "" {
		if nodeErr == nil {
			nodeErr = ErrNoNode
		}
		return nil, nodeErr
	}
	return []string{node, script}, nil
}

func regularFile(p string) bool {
	return fileMode(p).IsRegular()
}

// JSDebugAdapter is js-debug's DAP server started by argv in dir.
func JSDebugAdapter(argv []string, dir string, env []string) Adapter {
	return Adapter{
		Argv: argv, Env: env, Dir: dir, ID: "pwa-node",
		ExceptionFilters: []string{"uncaught"}, Files: JSFiles,
	}
}

// NodeLaunch is what js-debug launches: a program run by node, or a runtime
// executable (a package manager, node with flags) with its arguments.
type NodeLaunch struct {
	Program           string
	RuntimeExecutable string
	RuntimeArgs       []string
	Args              []string
	Cwd               string
	Env               map[string]string
	StopOnEntry       bool
}

// JSON is js-debug's launch request arguments (type pwa-node): output as
// output events, every child Node process debugged too, source maps on.
func (l NodeLaunch) JSON() json.RawMessage {
	args := map[string]any{
		"type":                     "pwa-node",
		"request":                  "launch",
		"name":                     "Flint",
		"cwd":                      l.Cwd,
		"console":                  "internalConsole",
		"outputCapture":            "std",
		"autoAttachChildProcesses": true,
		"sourceMaps":               true,
		"stopOnEntry":              l.StopOnEntry,
	}
	if l.Program != "" {
		args["program"] = l.Program
	}
	if l.RuntimeExecutable != "" {
		args["runtimeExecutable"] = l.RuntimeExecutable
	}
	if len(l.RuntimeArgs) > 0 {
		args["runtimeArgs"] = l.RuntimeArgs
	}
	if len(l.Args) > 0 {
		args["args"] = l.Args
	}
	if len(l.Env) > 0 {
		args["env"] = l.Env
	}
	b, _ := json.Marshal(args)
	return b
}
