package workflows

import (
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/feature"
)

func TestNetworkNote(t *testing.T) {
	tests := []struct {
		hosts []string
		want  string // "" = no line
	}{
		{nil, ""},
		{[]string{}, ""},
		{[]string{"a.com"}, "refused the agent's connections to a.com: add the hosts this step needs to agentTasks.sandboxAllowedHosts (Settings ▸ Agents ▸ Agent tasks)."},
		{[]string{"a.com", "b.org:8443"}, "connections to a.com, b.org:8443:"},
	}
	for _, tt := range tests {
		got := networkNote(tt.hosts)
		if tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
			t.Errorf("networkNote(%v) = %q, want %q", tt.hosts, got, tt.want)
		}
	}
}

// A step's chat whose sandbox refused hosts gets one log line naming them;
// the agent's feedback never carries it.
func TestStepLogsRefusedHosts(t *testing.T) {
	for _, refused := range [][]string{{"registry.npmjs.org", "x.test:8443"}, nil} {
		f := newFixture(t)
		writeFile(t, filepath.Join(ProjectDir(f.root), "checks.md"), groupWorkflow)
		f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Output: "ok"}, nil)
		f.h.SetRunResult("lint", feature.RunResult{ID: "run-l", Output: "clean"}, nil)
		v := f.start("checks")
		f.finishFirst(v.ID, "RESULT: DONE")
		chat := f.memberChat(v.ID, 3)
		f.h.SetChatOutput(chat, "Missing a test.\nRESULT: FAIL")
		f.h.FinishChat(chat, feature.ChatResult{State: "finished", NetworkRefused: refused})
		r := f.waitFor(v.ID, "the review's end", func(r Run) bool { return r.Records[0].Attempts == 2 })
		var lines []string
		for _, e := range r.Log {
			if strings.Contains(e.Text, "sandbox refused") {
				lines = append(lines, e.Text)
			}
		}
		if len(refused) == 0 {
			if len(lines) != 0 {
				t.Errorf("a line without refusals: %q", lines)
			}
			continue
		}
		if len(lines) != 1 || !strings.Contains(lines[0], "registry.npmjs.org, x.test:8443") {
			t.Errorf("log lines = %q", lines)
		}
		if strings.Contains(r.Feedback, "sandboxAllowedHosts") || strings.Contains(r.Error, "sandboxAllowedHosts") {
			t.Errorf("the hint reached the feedback: %q %q", r.Feedback, r.Error)
		}
	}
}
