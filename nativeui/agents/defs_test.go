package agents

import (
	"errors"
	"testing"

	as "flint/internal/agentsession"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

func (f *fakeBackend) AgentDefinitions() (AgentDefinitions, error) {
	f.record("AgentDefinitions")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.defs, nil
}

func (f *fakeBackend) CreateAgentDef(root string, personal bool, name string) (string, error) {
	f.record("CreateAgentDef %s %v %s", root, personal, name)
	if f.createErr != nil {
		return "", f.createErr
	}
	if personal {
		return "/cfg/agents/" + name + ".md", nil
	}
	return root + "/.flint/agents/" + name + ".md", nil
}

func TestDefinitionHelpers(t *testing.T) {
	for name, ok := range map[string]bool{"reviewer": true, "a-1": true, "Reviewer": false, "1a": false, "": false, "a_b": false,
		"abcdefghijabcdefghijabcdefghijab": true, "abcdefghijabcdefghijabcdefghijabc": false} {
		if ValidAgentName(name) != ok {
			t.Errorf("ValidAgentName(%q) = %v", name, !ok)
		}
	}
	defs := []DefinedAgent{{Name: "reviewer", ResolvedEngine: "claude"}, {Name: "pinned", Engine: "codex"}}
	if EngineOf("reviewer", defs, "") != "claude" || EngineOf("pinned", defs, "") != "codex" || EngineOf("x", defs, "") != "x" ||
		EngineOf("reviewer", defs, "codex") != "codex" {
		t.Error("EngineOf")
	}
	ws := shell.Workspace{Roots: []string{"/a", "/b"}, Trusted: map[string]bool{"/b": true}}
	if got := TrustedRoots(ws); len(got) != 1 || got[0] != "/b" {
		t.Errorf("TrustedRoots %v", got)
	}
	p := &as.Profile{Tools: []string{"read"}, AutoApprove: []string{"reads"}, Scope: []string{"api/**"}, OutsideScope: "refuse",
		MaxTurns: 20, DailyUSD: 2.5, DailyTokens: 2000000, FlintTools: []string{"open_file"}}
	want := "Tools: read\nFlint answers by itself: reads (when Settings ▸ Agents does too)\nEdit tools only in: api/** (outside: refused)\nFlint tools: open_file\nTurns per chat: 20\nDaily budget: $2.50\nDaily budget: 2,000,000 tokens"
	if got := ProfileDetails(p); got != want {
		t.Errorf("ProfileDetails\n%s\nwant\n%s", got, want)
	}
	if got := ProfileDetails(&as.Profile{ApproveNone: true}); got != "Tools: all\nFlint answers by itself: nothing: you answer every request" {
		t.Errorf("ProfileDetails %q", got)
	}
}

func TestDefinitionsLabelsAndDialog(t *testing.T) {
	s, h, a, b := setupWith(t, func(b *fakeBackend) {
		b.defs = AgentDefinitions{Agents: []DefinedAgent{{Name: "claude", Description: "d", ResolvedEngine: "claude", Model: "strong", ResolvedModel: "opus",
			Profile: &as.Profile{MaxTurns: 3}}}}
	})
	h.Eventually(t, func() bool {
		c, ok := s.Commands.Get("agent.newChat.claude")
		return ok && c.Title == "New Chat with claude · default (claude) · strong (opus)"
	})
	// A dormant chat shows its definition's profile.
	h.Do(func() {
		c := &session{a: a, info: as.SessionInfo{Agent: "claude"}, dormant: true}
		if p := a.chatProfile(c); p == nil || p.MaxTurns != 3 {
			t.Errorf("dormant profile %+v", p)
		}
		c.dormant = false
		if a.chatProfile(c) != nil {
			t.Error("a live chat took its definition's profile")
		}
	})
	var opened []files.OpenFileRequest
	shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
	h.Do(func() { s.Commands.Run("agent.newDefinition") })
	h.Eventually(t, func() bool { return a.Dialog() == "definition" && s.ModalOpen() })
	var errText string
	h.Do(func() { a.CreateDefinition("/p", false, "reviewer", func(e string) { errText = e }) })
	h.Eventually(t, func() bool { return len(opened) == 1 })
	if errText != "" || opened[0].Path != "/p/.flint/agents/reviewer.md" || b.count("AgentDefinitions") < 3 {
		t.Errorf("created %q %+v %v", errText, opened, b.calls)
	}
	b.createErr = errors.New("an agent named reviewer is already defined")
	h.Do(func() { a.CreateDefinition("", true, "reviewer", func(e string) { errText = e }) })
	h.Eventually(t, func() bool { return errText == "an agent named reviewer is already defined" })
	h.Do(func() { a.closeDlg() })
	h.Eventually(t, func() bool { return a.Dialog() == "" && !s.ModalOpen() })
}
