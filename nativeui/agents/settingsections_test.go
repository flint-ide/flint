package agents

import (
	"testing"

	"gioui.org/io/input"

	as "flint/internal/agentsession"
	isettings "flint/internal/settings"
	"flint/nativeui/settings"
	"flint/nativeui/settings/settingstest"
)

func TestDefinedLineAndNotes(t *testing.T) {
	d := DefinedAgent{Name: "reviewer", ResolvedEngine: "claude", Model: "strong", ResolvedModel: "opus", Source: "personal",
		Description: "Reviews", Profile: &as.Profile{Tools: []string{"read"}}}
	if got := DefinedLine(d); got != "reviewer · default (claude) · strong (opus) · personal · Reviews · read-only · no commands · no web" {
		t.Errorf("DefinedLine %q", got)
	}
	if got := DefinedLine(DefinedAgent{Name: "x", Engine: "codex", Model: "gpt-5", Source: "project"}); got != "x · codex · gpt-5 · project · no engine installed" {
		t.Errorf("DefinedLine %q", got)
	}
	if EngineLabel(DefinedAgent{}) != "default" || ModelLabel(DefinedAgent{Model: "fast"}) != "fast" {
		t.Error("labels")
	}
	if IgnoredNote(IgnoredDefs{Dir: "/p/.flint/agents", Count: 1}) != "/p/.flint/agents: 1 definition not loaded (Restricted Mode: trust the folder to use them)" ||
		IgnoredNote(IgnoredDefs{Dir: "/d", Count: 2}) != "/d: 2 definitions not loaded (Restricted Mode: trust the folder to use them)" {
		t.Error("IgnoredNote")
	}
}

// Settings ▸ Agents: Defined agents and Prompts are the area's sections;
// opening the page reads the definitions and the personal prompt folder
// again, and the built-in prompts switch writes prompts.builtins.
func TestAgentsSettingsSections(t *testing.T) {
	s, h, a, b := setupWith(t, func(b *fakeBackend) {
		b.defs = AgentDefinitions{Agents: []DefinedAgent{{Name: "reviewer", ResolvedEngine: "claude", Source: "personal", Path: "/cfg/agents/reviewer.md"}},
			Problems: []string{"bad.md: no name"}, Ignored: []IgnoredDefs{{Dir: "/q/.flint/agents", Count: 2}}, PersonalDir: "/cfg/agents"}
	})
	sa, sb := settingstest.Install(t, s, h, isettings.Default())
	var r input.Router
	before := b.count("AgentDefinitions")
	h.Do(func() { s.Bus.Publish(settings.OpenRequest{Page: "agents"}) })
	h.Eventually(t, func() bool { return a.promptDir == "/cfg/prompts" && b.count("AgentDefinitions") > before })
	h.Do(func() {
		if a.defs == nil || a.defs.PersonalDir != "/cfg/agents" || len(a.defs.Ignored) != 1 {
			t.Errorf("defs %+v", a.defs)
		}
		settingstest.Frame(s, &r)
		if sa.SectionForm("agents", "defined") == nil {
			t.Fatal("no Defined agents section")
		}
		f := sa.SectionForm("agents", "prompts")
		if f == nil || !f.Settings().Prompts.Builtins {
			t.Fatal("no Prompts section, or built-ins off by default")
		}
		f.Update(func(s *isettings.Settings) { s.Prompts.Builtins = false })
	})
	sb.Saved(t, h, func(st isettings.Settings) bool { return !st.Prompts.Builtins })
	h.Do(func() { settingstest.Frame(s, &r) })
}
