//go:build gio && !headless

package main

import (
	"flint/nativeui/terminals"
)

// The terminals area (nativeui/terminals): shells in tabs, on TerminalAPI.

func init() {
	registerGioArea(gioArea{name: "terminals", order: 20, install: func(env *gioAreaEnv) func() {
		t, ok := gioService[*TerminalAPI](env)
		if !ok {
			return nil
		}
		terminals.Install(env.shell, gioTerminals{t, env.host.app})
		return nil // the first terminal starts when a trusted folder opens
	}})
	gioEvent(eventTermData, func(d TermData) any { return terminals.Output{ID: d.ID, Data: d.Data} })
	gioEvent(eventTermExit, func(d TermExit) any { return terminals.Exited{ID: d.ID, Code: d.Code} })
	gioEvent(eventTermTitle, func(d TermTitle) any { return terminals.Title{ID: d.ID, Info: d.Info} })
}

// gioTerminals is terminals.Backend on TerminalAPI.
type gioTerminals struct {
	api *TerminalAPI
	app *App
}

func (g gioTerminals) Start(id, cwd string, cols, rows int) error {
	return g.api.Start(id, cwd, cols, rows, nil)
}
func (g gioTerminals) Write(id, data string) error            { return g.api.Write(id, data) }
func (g gioTerminals) Resize(id string, cols, rows int) error { return g.api.Resize(id, cols, rows) }
func (g gioTerminals) Close(id string)                        { g.api.Close(id) }
func (g gioTerminals) OpenURL(link string) error              { return g.app.openURL(link) }

var _ terminals.Backend = gioTerminals{}
