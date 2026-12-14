package agents

import (
	"strconv"
	"strings"

	"gioui.org/layout"

	isettings "flint/internal/settings"
	"flint/nativeui/files"
	"flint/nativeui/settings"
	"flint/nativeui/widgets/controls"
)

// The agents area's sections of Settings ▸ Agents (AgentsSection.tsx):
// Defined agents (AgentDefsSection.tsx) and Prompts (PromptsSection.tsx).

func (a *Area) addSettingsSections() {
	settings.AddSection(a.s, settings.Section{Page: "agents", ID: "defined", Order: settings.AgentsOrderDefined,
		// Definitions are files: read them again when the page opens
		// (AgentsSection's useAgentChat load).
		Shown: a.reloadAgents,
		Rows:  a.definedRows})
	settings.AddSection(a.s, settings.Section{Page: "agents", ID: "prompts", Order: settings.AgentsOrderPrompts,
		Shown: a.loadPersonalPromptDir,
		Rows:  a.promptRows})
}

// EngineLabel is "claude" for a pinned engine, "default (claude)" for one
// that follows the default agent, "default" when none is installed
// (engineLabel).
func EngineLabel(d DefinedAgent) string {
	if d.Engine != "" {
		return d.Engine
	}
	if d.ResolvedEngine != "" {
		return "default (" + d.ResolvedEngine + ")"
	}
	return "default"
}

// ModelLabel is a definition's model, with what a tier means now
// (modelLabel).
func ModelLabel(d DefinedAgent) string {
	if !isTier(d.Model) || d.ResolvedModel == "" {
		return d.Model
	}
	return d.Model + " (" + d.ResolvedModel + ")"
}

func isTier(m string) bool {
	for _, t := range modelTiers {
		if t == m {
			return true
		}
	}
	return false
}

// IgnoredNote is the line for a project folder whose definitions were not
// loaded (ignoredNote).
func IgnoredNote(i IgnoredDefs) string {
	s := "s"
	if i.Count == 1 {
		s = ""
	}
	return i.Dir + ": " + strconv.Itoa(i.Count) + " definition" + s + " not loaded (Restricted Mode: trust the folder to use them)"
}

// DefinedLine is a defined agent's line in Settings ▸ Agents: name ·
// engine · model · source · description · profile · "no engine installed".
func DefinedLine(d DefinedAgent) string {
	parts := []string{d.Name, EngineLabel(d)}
	if d.Model != "" {
		parts = append(parts, ModelLabel(d))
	}
	parts = append(parts, d.Source)
	if d.Description != "" {
		parts = append(parts, d.Description)
	}
	if s := ProfileSummary(d.Profile); s != "" {
		parts = append(parts, s)
	}
	if d.ResolvedEngine == "" {
		parts = append(parts, "no engine installed")
	}
	return strings.Join(parts, " · ")
}

// definedRows are Defined agents: the store's last read (the page reads
// the agents when it opens and New Agent… after it creates one).
func (a *Area) definedRows(f *settings.Form) []layout.Widget {
	d := a.defs
	dir := "…"
	if d != nil && d.PersonalDir != "" {
		dir = d.PersonalDir
	}
	out := []layout.Widget{
		f.H3("Defined agents"),
		f.Note("A Markdown file with an optional engine (claude or codex), an optional model and standing instructions defines an agent you can pick wherever an agent is chosen. Personal ones live in " + dir + "; repository ones in .flint/agents of a trusted folder. Without an engine, an agent runs on the default agent. A model tier (fast, balanced or strong) works on either engine: each engine's tier models above say what it means. Its profile (tools, auto-approve, scope, flint-tools, max-turns, daily-usd or daily-tokens) can take tools and approvals away and add limits, never give more than these settings allow."),
	}
	if d == nil {
		return append(out, f.Actions(f.Button("new", "New Agent…", controls.Plain, false, a.OpenNewDefinition)))
	}
	if len(d.Agents) == 0 {
		out = append(out, f.Note("No defined agents yet."))
	}
	for _, ag := range d.Agents {
		path := ag.Path
		out = append(out, f.Actions(f.Muted(DefinedLine(ag)),
			f.Button("open:"+path, "Open", controls.Plain, false, func() { a.s.Bus.Publish(files.OpenFileRequest{Path: path}) })))
	}
	for _, p := range d.Problems {
		out = append(out, f.Error(p))
	}
	for _, i := range d.Ignored {
		out = append(out, f.Note(IgnoredNote(i)))
	}
	return append(out, f.Actions(f.Button("new", "New Agent…", controls.Plain, false, a.OpenNewDefinition)))
}

// loadPersonalPromptDir reads the prompt library for its personal folder
// (PromptsSection's loadPrompts(”)).
func (a *Area) loadPersonalPromptDir() {
	a.LoadPrompts("", func(lib PromptLibrary, ok bool) {
		if ok {
			a.promptDir = lib.PersonalDir
		}
	})
}

// promptRows are Prompts: the "/" prompt library of the agent chat.
func (a *Area) promptRows(f *settings.Form) []layout.Widget {
	dir := a.promptDir
	if dir == "" {
		dir = "…"
	}
	return []layout.Widget{
		f.H3("Prompts"),
		f.Row("Offer Flint's built-in prompts", "/review, /test, /explain and /fix. A personal or repository prompt with the same name replaces one.",
			f.Switch("builtins", f.Settings().Prompts.Builtins, false, func(on bool) {
				f.Update(func(s *isettings.Settings) { s.Prompts.Builtins = on })
			})),
		f.Row("Personal prompts", "Markdown files for you only, in every folder. Repository prompts live in a folder's .flint/prompts and override personal ones with the same name.",
			f.Muted(dir)),
		f.Actions(f.Button("new", "New Prompt…", controls.Plain, false, a.OpenNewPrompt)),
	}
}
