//go:build gio && !headless

package main

import (
	fw "flint/internal/features/workflows"
	nativeagents "flint/nativeui/agents"
	nativeworkflows "flint/nativeui/workflows"
)

// The workflows area (nativeui/workflows): the Workflows panel, the run and
// diagram tabs and the status item, on the workflows feature's API (no API:
// the module is off, nothing is shown), AgentChatAPI's agents and answers,
// AgentAPI's preferred agent, AgentDefsAPI's definitions, WorkspaceAPI's trust
// and TaskAPI's worktrees.

func init() {
	registerGioArea(gioArea{name: "workflows", order: 16, install: func(env *gioAreaEnv) func() {
		api, ok1 := gioService[*fw.API](env)
		chat, ok2 := gioService[*AgentChatAPI](env)
		agent, ok3 := gioService[*AgentAPI](env)
		ws, ok4 := gioService[*WorkspaceAPI](env)
		tasks, ok5 := gioService[*TaskAPI](env)
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
			return nil
		}
		a := nativeworkflows.Install(env.shell, gioWorkflows{API: api, chat: chat, agent: agent, ws: ws, tasks: tasks, app: env.host.app, agents: gioAgentChoicesOf(env)})
		return a.Start
	}})
	gioEvent(fw.EventChanged, func(id string) any { return nativeworkflows.Changed{RunID: id} })
	gioEventNoData(eventChatQuestions, nativeworkflows.QuestionsChanged{})
}

// gioWorkflows is nativeworkflows.Backend: the feature's API and the rest.
type gioWorkflows struct {
	*fw.API
	chat  *AgentChatAPI
	agent *AgentAPI
	ws    *WorkspaceAPI
	tasks *TaskAPI
	app   *App
	// agents reads what an agent picker offers (gioAgentChoicesOf).
	agents func() nativeagents.AgentChoices
}

func (g gioWorkflows) AgentChoices() nativeagents.AgentChoices { return g.agents() }

// Agents: the default agent, else the preferred one, else the first
// installed (AgentPicker.tsx useDefaultAgent).
func (g gioWorkflows) Agents() ([]string, string) {
	list := g.chat.Agents()
	for _, a := range []string{g.app.currentSettings().DefaultAgent, g.agent.Info().Preferred} {
		for _, x := range list {
			if a != "" && a == x {
				return list, a
			}
		}
	}
	if len(list) > 0 {
		return list, list[0]
	}
	return list, ""
}

func (g gioWorkflows) Respond(chat, request, option string) error {
	return g.chat.Respond(chat, request, option)
}
func (g gioWorkflows) TrustFolder(dir string) error { return g.ws.TrustFolder(dir) }
func (g gioWorkflows) OpenURL(link string) error    { return g.app.openURL(link) }

func (g gioWorkflows) TaskWorktree(id string) (string, error) {
	t, err := g.tasks.task(id)
	if err != nil {
		return "", err
	}
	return t.Worktree, nil
}

var _ nativeworkflows.Backend = gioWorkflows{}
