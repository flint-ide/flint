package agents

import (
	"slices"
	"strings"

	as "flint/internal/agentsession"
	"flint/nativeui/widgets/controls"
)

// The agent pickers of other areas' dialogs (Plan with Agent…, Coordinate
// with Agent…, a workflow schedule): features/workflows/AgentPicker.tsx
// and lib/agentDefs.ts agentOption.

// DefinedAgent is what a picker shows of a defined agent (main's
// DefinedAgent, AgentDefsAPI.List).
type DefinedAgent struct {
	Name, Description string
	// Engine is the pinned engine ("" runs on the default one);
	// ResolvedEngine the one a new conversation would use now.
	Engine, ResolvedEngine string
	// Model is a tier (fast, balanced, strong), a model name or "";
	// ResolvedModel what a tier means now.
	Model, ResolvedModel string
	Profile              *as.Profile
	// Source is "personal" or "project"; Path is the Markdown file, for
	// Open.
	Source, Path string
}

// AgentChoices is what an agent picker offers: the installed agents
// (AgentChatAPI.Agents, defined ones included), the definitions, the
// default-agent setting and the preferred agent (AgentAPI.Info).
type AgentChoices struct {
	Agents       []string
	Defined      []DefinedAgent
	DefaultAgent string
	Preferred    string
}

// Fallback is the agent a picker starts with: the default agent, else the
// preferred one, else the first installed (pickPlanAgent, useDefaultAgent).
func (c AgentChoices) Fallback() string {
	for _, a := range []string{c.DefaultAgent, c.Preferred} {
		if a != "" && slices.Contains(c.Agents, a) {
			return a
		}
	}
	if len(c.Agents) > 0 {
		return c.Agents[0]
	}
	return ""
}

// Options are the picker's options, the default marked; a chosen agent
// that is not installed now stays in the list (AgentPicker).
func (c AgentChoices) Options(value string) []controls.Option {
	names := c.Agents
	if value != "" && !slices.Contains(names, value) {
		names = append(slices.Clone(names), value)
	}
	def := c.DefaultAgent
	if def == "" {
		def = c.Preferred
	}
	out := make([]controls.Option, len(names))
	for i, n := range names {
		hint := ""
		if n == def {
			hint = "default"
		}
		out[i] = AgentOption(n, c.Defined, hint)
	}
	return out
}

func definitionOf(name string, defs []DefinedAgent) *DefinedAgent {
	for i := range defs {
		if defs[i].Name == name {
			return &defs[i]
		}
	}
	return nil
}

var modelTiers = []string{"fast", "balanced", "strong"}

// AgentLabel is how pickers show an agent: "reviewer · claude", with its
// model when it sets one ("reviewer · default (claude) · strong (opus)");
// the plain name otherwise (agentLabel).
func AgentLabel(name string, defs []DefinedAgent) string {
	d := definitionOf(name, defs)
	if d == nil {
		return name
	}
	engine := d.Engine
	if engine == "" {
		engine = "default"
		if d.ResolvedEngine != "" {
			engine = "default (" + d.ResolvedEngine + ")"
		}
	}
	parts := []string{name, engine}
	model := d.Model
	if slices.Contains(modelTiers, model) && d.ResolvedModel != "" {
		model += " (" + d.ResolvedModel + ")"
	}
	if model != "" {
		parts = append(parts, model)
	}
	return strings.Join(parts, " · ")
}

// AgentOption is a picker option for an agent name: defined agents show
// their label, description and profile summary (agentOption).
func AgentOption(name string, defs []DefinedAgent, hint string) controls.Option {
	var text []string
	if d := definitionOf(name, defs); d != nil {
		if d.Description != "" {
			text = append(text, d.Description)
		}
		if s := ProfileSummary(d.Profile); s != "" {
			text = append(text, s)
		}
	}
	if hint != "" {
		text = append(text, hint)
	}
	return controls.Option{Value: name, Label: AgentLabel(name, defs), Hint: strings.Join(text, " · ")}
}
