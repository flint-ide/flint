//go:build gio && !headless

package main

import (
	fp "flint/internal/features/projects"
	fw "flint/internal/features/workflows"
	nativeagents "flint/nativeui/agents"
	nativeprojects "flint/nativeui/projects"
)

// The projects area (nativeui/projects): the Projects panel and the board
// tabs, on the projects feature's API (no API: the module is off, no
// panel), WorkspaceAPI's folder picker and trust, and the workflows
// feature's List for New Item's Workflow select.

func init() {
	registerGioArea(gioArea{name: "projects", order: 18, install: func(env *gioAreaEnv) func() {
		api, ok1 := gioService[*fp.API](env)
		ws, ok2 := gioService[*WorkspaceAPI](env)
		if !ok1 || !ok2 {
			return nil
		}
		wf, _ := gioService[*fw.API](env)
		nativeprojects.Install(env.shell, gioProjects{API: api, ws: ws, wf: wf, app: env.host.app, agents: gioAgentChoicesOf(env)})
		return nil
	}})
	gioEvent(fp.EventChanged, func(folder string) any { return nativeprojects.Changed{Folder: folder} })
	gioEvent(fp.EventCloneProgress, func(e fp.CloneEvent) any { return nativeprojects.CloneProgress(e) })
	gioEvent(fp.EventCloneDone, func(e fp.CloneEvent) any { return nativeprojects.CloneDone(e) })
	gioEvent(fp.EventAutoStart, func(e fp.AutoStart) any { return nativeprojects.AutoStarted(e) })
	gioEvent(fp.EventReview, func(e fp.ItemEvent) any { return nativeprojects.Review(e) })
}

// gioProjects is nativeprojects.Backend: the feature's API and the rest.
type gioProjects struct {
	*fp.API
	ws     *WorkspaceAPI
	wf     *fw.API // nil: the Workflows feature is off
	app    *App
	agents func() nativeagents.AgentChoices
}

func (g gioProjects) AgentChoices() nativeagents.AgentChoices { return g.agents() }

func (g gioProjects) PickFolder() (string, error)   { return g.ws.PickFolder() }
func (g gioProjects) TrustFolder(path string) error { return g.ws.TrustFolder(path) }
func (g gioProjects) OpenURL(link string) error     { return g.app.openURL(link) }

func (g gioProjects) Workflows(dir string) (fw.Listing, bool, error) {
	if g.wf == nil {
		return fw.Listing{}, false, nil
	}
	l, err := g.wf.List(dir)
	return l, true, err
}

var _ nativeprojects.Backend = gioProjects{}

// gioAgentChoicesOf reads what an agent picker offers (AgentPicker.tsx):
// AgentChatAPI's agents, AgentDefsAPI's definitions, the defaultAgent
// setting and AgentAPI's preferred agent. Missing services leave theirs
// empty.
func gioAgentChoicesOf(env *gioAreaEnv) func() nativeagents.AgentChoices {
	chat, _ := gioService[*AgentChatAPI](env)
	agent, _ := gioService[*AgentAPI](env)
	defs, _ := gioService[*AgentDefsAPI](env)
	app := env.host.app
	return func() nativeagents.AgentChoices {
		var c nativeagents.AgentChoices
		if chat != nil {
			c.Agents = chat.Agents()
		}
		if agent != nil {
			c.Preferred = agent.Info().Preferred
		}
		if defs != nil {
			for _, d := range defs.List().Agents {
				c.Defined = append(c.Defined, nativeagents.DefinedAgent{Name: d.Name, Description: d.Description, Engine: d.Engine,
					ResolvedEngine: d.ResolvedEngine, Model: d.Model, ResolvedModel: d.ResolvedModel, Profile: d.Profile})
			}
		}
		c.DefaultAgent = app.currentSettings().DefaultAgent
		return c
	}
}
