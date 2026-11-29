package main

import (
	"strings"
	"testing"

	"flint/internal/agent"
	"flint/internal/agentdefs"
	"flint/internal/settings"
)

func TestAgentViewChatModel(t *testing.T) {
	s := settings.Default()
	s.CustomAgents = []settings.CustomAgent{{ID: "gemini", Name: "Gemini", Command: "gemini"}}
	codex := s.Agents["codex"]
	codex.Model = "gpt-configured"
	s.Agents["codex"] = codex
	v := agentView{
		settings: s,
		defined: loadedAgents{Set: agentdefs.Set{Agents: []agentdefs.Definition{
			{Name: "cheap", Model: "fast"},                                // a tier, any engine
			{Name: "pinned", Engine: "claude", Model: "claude-haiku-4-5"}, // a name, one engine
			{Name: "codexer", Engine: "codex", Model: agent.TierStrong},   // an unmapped tier on Codex
			{Name: "plain", Engine: "claude"},                             // no model
		}}},
		natives:   []agent.Kind{agent.Claude, agent.Codex},
		preferred: "claude",
	}
	for _, tc := range []struct {
		name                     string
		agent, stepAgent, model  string
		wantModel, wantFrom      string
		wantEngine, wantNoteWord string
		wantErr                  string
	}{
		{name: "tier on claude", agent: "claude", model: "strong", wantModel: "opus", wantFrom: agent.FromStep, wantEngine: "claude"},
		{name: "default agent", model: "balanced", wantModel: "sonnet", wantFrom: agent.FromStep, wantEngine: "claude"},
		{name: "no step model", agent: "claude", wantFrom: agent.FromCLI, wantEngine: "claude"},
		{name: "unmapped tier falls to the settings", agent: "codex", model: "fast", wantModel: "gpt-configured", wantFrom: agent.FromSettings, wantEngine: "codex", wantNoteWord: "no model on codex"},
		{name: "step beats the defined agent", agent: "cheap", model: "strong", wantModel: "opus", wantFrom: agent.FromStep, wantEngine: "claude"},
		{name: "defined agent's model", agent: "cheap", wantModel: "haiku", wantFrom: agent.FromAgent, wantEngine: "claude"},
		{name: "defined name", agent: "pinned", wantModel: "claude-haiku-4-5", wantFrom: agent.FromAgent, wantEngine: "claude"},
		{name: "unmapped tier falls to the defined agent's", agent: "codexer", model: "fast", wantModel: "gpt-configured", wantFrom: agent.FromSettings, wantEngine: "codex", wantNoteWord: "no model on codex"},
		{name: "name on its engine", agent: "claude", model: "claude-haiku-4-5", wantModel: "claude-haiku-4-5", wantFrom: agent.FromStep, wantEngine: "claude"},
		{name: "name pinned by a defined agent", agent: "plain", stepAgent: "pinned", model: "claude-opus-4-1", wantModel: "claude-opus-4-1", wantFrom: agent.FromStep, wantEngine: "claude"},
		{name: "name on another engine (fallback)", agent: "codex", stepAgent: "claude", model: "claude-haiku-4-5", wantModel: "gpt-configured", wantFrom: agent.FromSettings, wantEngine: "codex", wantNoteWord: "not of codex"},
		{name: "name with an unpinned defined agent", agent: "cheap", model: "claude-haiku-4-5", wantErr: "needs an agent that runs on one engine"},
		{name: "name with a custom agent", agent: "gemini", model: "claude-haiku-4-5", wantErr: "needs an agent that runs on one engine"},
		{name: "tier with a custom agent", agent: "gemini", model: "strong", wantFrom: agent.FromCLI, wantNoteWord: "its own model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := v.chatModel(tc.agent, tc.stepAgent, tc.model)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Model != tc.wantModel || got.From != tc.wantFrom || got.Engine != tc.wantEngine || !strings.Contains(got.Note, tc.wantNoteWord) {
				t.Errorf("chatModel = %+v, want model %q from %q on %q (note %q)", got, tc.wantModel, tc.wantFrom, tc.wantEngine, tc.wantNoteWord)
			}
		})
	}
}
