//go:build gio && !headless

package main

import (
	"flint/nativeui/agents"
	"flint/nativeui/shell"
	"flint/nativeui/terminals"
)

// The terminals area (nativeui/terminals): shells in tabs, on TerminalAPI.

func init() {
	registerGioArea(gioArea{name: "terminals", order: 20, install: func(env *gioAreaEnv) func() {
		t, ok := gioService[*TerminalAPI](env)
		if !ok {
			return nil
		}
		sess, _ := gioService[*SessionAPI](env)
		a := terminals.Install(env.shell, gioTerminals{t, env.host.app, sess})
		// term:agent is the agents area's event: its type is handed on as
		// the terminals area's own.
		shell.Subscribe(env.shell.Bus, func(e agents.TerminalAgent) {
			env.shell.Bus.Publish(terminals.AgentState{ID: e.ID, State: e.State})
		})
		return a.Start // asks the background host; the first terminal starts when a trusted folder opens
	}})
	gioEvent(eventTermData, func(d TermData) any { return terminals.Output{ID: d.ID, Data: d.Data} })
	gioEvent(eventTermExit, func(d TermExit) any { return terminals.Exited{ID: d.ID, Code: d.Code} })
	gioEvent(eventTermTitle, func(d TermTitle) any { return terminals.Title{ID: d.ID, Info: d.Info} })
}

// gioTerminals is terminals.Backend on TerminalAPI.
type gioTerminals struct {
	api  *TerminalAPI
	app  *App
	sess *SessionAPI // nil when the session module is off
}

func (g gioTerminals) Start(id, cwd string, cols, rows int, env map[string]string) error {
	return g.api.Start(id, cwd, cols, rows, env)
}
func (g gioTerminals) Attach(id string) error { return g.api.Attach(id) }
func (g gioTerminals) ClaudeCommand(folder string) (string, error) {
	return g.api.ClaudeCommand(folder)
}

// Live is SessionAPI.Live, converted.
func (g gioTerminals) Live() terminals.Live {
	if g.sess == nil {
		return terminals.Live{}
	}
	l := g.sess.Live()
	out := terminals.Live{Background: l.Background, Notice: l.Notice}
	for _, t := range l.Terminals {
		out.Terminals = append(out.Terminals, terminals.LiveTerminal{ID: t.ID, Running: t.Running})
	}
	return out
}
func (g gioTerminals) Write(id, data string) error            { return g.api.Write(id, data) }
func (g gioTerminals) Resize(id string, cols, rows int) error { return g.api.Resize(id, cols, rows) }
func (g gioTerminals) Close(id string)                        { g.api.Close(id) }
func (g gioTerminals) OpenURL(link string) error              { return g.app.openURL(link) }

var _ terminals.Backend = gioTerminals{}
