package agents

import (
	"testing"

	"flint/nativeui/widgets/controls"
)

func TestAgentChoices(t *testing.T) {
	defs := []DefinedAgent{{Name: "reviewer", Description: "Reviews", ResolvedEngine: "claude", Model: "strong", ResolvedModel: "opus"},
		{Name: "fixer", Engine: "codex"}}
	c := AgentChoices{Agents: []string{"claude", "codex", "reviewer", "fixer"}, Defined: defs, Preferred: "codex"}
	if c.Fallback() != "codex" {
		t.Errorf("fallback %q", c.Fallback())
	}
	c.DefaultAgent = "reviewer"
	if c.Fallback() != "reviewer" {
		t.Errorf("fallback %q", c.Fallback())
	}
	c.DefaultAgent = "gone"
	if c.Fallback() != "codex" || (AgentChoices{}).Fallback() != "" || (AgentChoices{Agents: []string{"x"}}).Fallback() != "x" {
		t.Error("fallback without a usable default")
	}
	c.DefaultAgent = "reviewer"
	got := c.Options("old")
	want := []controls.Option{{Value: "claude", Label: "claude"}, {Value: "codex", Label: "codex"},
		{Value: "reviewer", Label: "reviewer · default (claude) · strong (opus)", Hint: "Reviews · default"},
		{Value: "fixer", Label: "fixer · codex"}, {Value: "old", Label: "old"}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
}
