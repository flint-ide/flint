package lsp

import (
	"strings"
	"testing"

	"gioui.org/io/key"

	ilsp "flint/internal/lsp"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/editor"
	"flint/nativeui/shell"
)

func TestProblemPrompts(t *testing.T) {
	p := Problem{Line: 3, Col: 5, EndLine: 3, Severity: "error", Source: "gopls", Message: "undefined: x\nmore"}
	if got := ProblemPrompt("/p/a.go", "/p", p); got != "Fix this error reported by gopls in a.go:\n\n- a.go:3:5 error (gopls): undefined: x\n  more" {
		t.Errorf("%q", got)
	}
	ps := []Problem{{Line: 9, Col: 1, EndLine: 9, Severity: "warning", Message: "w"}, p, {Line: 1, Col: 2, EndLine: 1, Severity: "warning", Message: "v"}}
	want := "Fix these 3 problems (1 error, 2 warnings) in a.go:\n\n- 3:5 error (gopls): undefined: x\n  more\n- 1:2 warning: v\n- 9:1 warning: w"
	if got := FileProblemsPrompt("/p/a.go", "/p", ps); got != want {
		t.Errorf("%q", got)
	}
	lines := []string{"l1", "l2", "l3", "l4", "l5", "l6", "l7", "l8", "l9", "l10"}
	line := func(n int) string { return lines[n-1] }
	atts := ProblemAttachments("/p/a.go", 10, line, ps)
	// 1:2 and 3:5 merge into 1–5; 9:1 is 7–10.
	if len(atts) != 2 || atts[0].StartLine != 1 || atts[0].EndLine != 5 || atts[1].StartLine != 7 || !strings.HasPrefix(atts[0].Text, "l1\nl2") {
		t.Errorf("%+v", atts)
	}
	atts = ProblemAttachments("/p/a.go", 10, line, ps[:1])
	if len(atts) != 1 || atts[0].StartLine != 7 || atts[0].EndLine != 10 || atts[0].Text != "l7\nl8\nl9\nl10" {
		t.Errorf("%+v", atts)
	}
	var far []Problem
	for i := range 9 {
		far = append(far, Problem{Line: 1 + i*10, EndLine: 1 + i*10, Severity: "error"})
	}
	if atts := ProblemAttachments("/p/a.go", 100, func(int) string { return "" }, far); len(atts) != 1 || atts[0].StartLine != 0 {
		t.Errorf("too many snippets: %+v", atts)
	}
}

func TestFixWithAgent(t *testing.T) {
	f := &fake{}
	s, h, _ := setup(t, f)
	var asks []agentreq.AskRequest
	h.Do(func() { shell.Subscribe(s.Bus, func(r agentreq.AskRequest) { asks = append(asks, r) }) })
	ed := open(t, s, h, "/p/a.go", "package a\n\nvar x = y\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() {
		if !s.Commands.Run("agent.fixFileProblems") {
			t.Error("agent.fixFileProblems did not run")
		}
		if !strings.Contains(strings.Join(s.Toasts(), "|"), "No problems in this file") {
			t.Error(s.Toasts())
		}
	})
	s.Bus.Publish(Diagnostics{Path: "/p/a.go", Diagnostics: []ilsp.Diagnostic{
		{Range: ilsp.Range{Start: ilsp.Position{Line: 2, Character: 8}, End: ilsp.Position{Line: 2, Character: 9}}, Severity: 1, Message: "undefined: y", Source: "compiler"},
	}})
	var ds []editor.Diagnostic
	h.Eventually(t, func() bool { ds = ed.Diagnostics(); return len(ds) == 1 })
	if len(ds[0].Actions) != 2 || ds[0].Actions[1].Name != "Fix with agent" {
		t.Fatalf("%+v", ds[0].Actions)
	}
	h.Do(func() { ds[0].Actions[1].RunWith(0) })
	h.Eventually(t, func() bool { return len(asks) == 1 })
	r := asks[0]
	if r.Prompt != "Fix this error reported by compiler in a.go:\n\n- a.go:3:9 error (compiler): undefined: y" || r.Send ||
		len(r.Attachments) != 1 || r.Attachments[0].StartLine != 1 || r.Attachments[0].EndLine != 4 || r.Attachments[0].Text != "package a\n\nvar x = y\n" {
		t.Errorf("%+v", r)
	}
	h.Do(func() { s.Commands.Run("agent.fixFileProblems") })
	h.Eventually(t, func() bool { return len(asks) == 2 })
	if asks[1].Prompt != r.Prompt {
		t.Errorf("%q", asks[1].Prompt)
	}
	// ⌥-click sends right away.
	h.Do(func() { ds[0].Actions[1].RunWith(key.ModAlt) })
	h.Eventually(t, func() bool { return len(asks) == 3 })
	if !asks[2].Send || asks[2].Prompt != r.Prompt {
		t.Errorf("%+v", asks[2])
	}
}
