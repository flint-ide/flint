//go:build headless

package main

import (
	"context"
	"errors"
	"fmt"

	"flint/internal/dap"
	"flint/internal/lsp"
	"flint/internal/remotecode"
	"flint/internal/remoteproto"
	"flint/internal/runconfig"
)

// The daemon's side of stage (c) (docs/design/remote-workspaces-code.md):
// the language manager and the debugger one remote session gets. Both use
// the daemon's own settings, extensions, PATH and trust: nothing of the
// desktop is consulted.

// remoteLanguages makes a session's language manager. Trusted is the
// daemon's own check, so a server that runs the folder's code (Python's and
// Rust's built-in servers, every custom and extension server) starts only in
// a folder trusted on this machine. OnApplyEdit stays nil: a server's own
// edits are refused.
func (a *App) remoteLanguages(h remotecode.Hooks) remotecode.Languages {
	m := lsp.NewManager()
	m.Trusted = a.runTrusted
	m.Config = func(language string) lsp.ServerConfig { return a.currentSettings().ServerConfig(language) }
	m.OnDiagnostics, m.OnStatus, m.PreviewAllowed = h.Diagnostics, h.Status, h.PreviewAllowed
	return m
}

// remoteDebugger reads run configurations and starts their debugging on this
// machine, from the folder's own files, by id.
type remoteDebugger struct{ a *App }

// debuggable lists the folder's configurations, saved first, as the machine
// reads them.
func (d remoteDebugger) configs(folder string) (saved, detected []runconfig.Config, loadErr error) {
	saved, loadErr = runconfig.Load(folder)
	detected = (&RunAPI{app: d.a}).detect(folder)
	return saved, detected, loadErr
}

const notDebuggable = "only Go, Python, npm and node configurations can be debugged"

// Configs implements remotecode.Debugger.
func (d remoteDebugger) Configs(_ context.Context, folder string) remoteproto.RunConfigsResult {
	saved, detected, err := d.configs(folder)
	out := remoteproto.RunConfigsResult{Configs: []remoteproto.RunConfig{}}
	if err != nil {
		out.Error = err.Error()
	}
	add := func(list []runconfig.Config, isDetected bool) {
		for _, c := range list {
			rc := remoteproto.RunConfig{ID: c.ID, Name: c.Name, Type: string(c.Type), Detected: isDetected}
			if t, ok := runconfig.DebugTargetOf(c); ok {
				rc.Debug = t.Adapter
			} else {
				rc.Why = notDebuggable
			}
			out.Configs = append(out.Configs, rc)
		}
	}
	add(saved, false)
	add(detected, true)
	return out
}

// Start implements remotecode.Debugger. The trust check comes first, for
// every adapter (Delve too): debugging runs the folder's code.
func (d remoteDebugger) Start(ctx context.Context, mgr *dap.Manager, req remotecode.StartRequest) (string, error) {
	saved, detected, _ := d.configs(req.Folder)
	var cfg *runconfig.Config
	for _, list := range [][]runconfig.Config{saved, detected} {
		for i := range list {
			if list[i].ID == req.Config {
				cfg = &list[i]
				break
			}
		}
		if cfg != nil {
			break
		}
	}
	if cfg == nil {
		return "", errors.New("that run configuration is not one of this folder's")
	}
	target, ok := runconfig.DebugTargetOf(*cfg)
	if !ok {
		return "", fmt.Errorf("%s can't be debugged: %s.", cfg.Name, notDebuggable)
	}
	if err := d.a.debugTrusted(req.Folder, cfg.Name, target.Adapter); err != nil {
		return target.Adapter, err
	}
	return d.a.debugConfig(ctx, mgr, req.Out, req.ID, req.Folder, *cfg, Breakpoints(req.Breakpoints))
}
