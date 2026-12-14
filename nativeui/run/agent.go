package run

import (
	"fmt"
	"strconv"
	"strings"

	as "flint/internal/agentsession"
	"flint/internal/testrun"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/shell"
)

// "Fix with agent" of the Tests tab (store/run.ts fixFailedTestsWithAgent,
// lib/agentPrompt.ts failedTestsPrompt): the failures of the last test run
// go to the agent chat.

// The bounds of the prompt (agentPrompt.ts MAX_TEST_OUTPUT_LINES,
// MAX_FAILED_TESTS).
const (
	MaxTestOutputLines = 40
	MaxFailedTests     = 10
)

// relativePath is path as the agent (running in root) sees it
// (agentPrompt.ts relativePath).
func relativePath(p, root string) string {
	r := strings.TrimSuffix(root, "/")
	if root != "" && p != root && strings.HasPrefix(p, r+"/") {
		return p[len(r)+1:]
	}
	return p
}

// FailedTestsPrompt asks to make failed tests pass, each with its location
// and the end of its output (failedTestsPrompt).
func FailedTestsPrompt(tests []testrun.Node, root string) string {
	shown := tests[:min(len(tests), MaxFailedTests)]
	parts := make([]string, len(shown))
	for i, t := range shown {
		name := t.Test
		if name == "" {
			name = t.Name
		}
		where := ""
		if t.Location != nil {
			where = " (" + relativePath(t.Location.Path, root) + ":" + strconv.Itoa(t.Location.Line) + ")"
		}
		lines := strings.Split(strings.TrimRight(t.Output, " \t\r\n\f\v"), "\n")
		tail := strings.Join(lines[max(0, len(lines)-MaxTestOutputLines):], "\n")
		cut := ""
		if len(lines) > MaxTestOutputLines {
			cut = fmt.Sprintf("(last %d lines)\n", MaxTestOutputLines)
		}
		parts[i] = "- " + name + where
		if tail != "" {
			parts[i] += "\n\n" + cut + agentreq.Fenced(tail, "")
		}
	}
	more := ""
	if len(tests) > len(shown) {
		more = fmt.Sprintf("\n\n…and %d more failed.", len(tests)-len(shown))
	}
	what := fmt.Sprintf("these %d failing tests", len(tests))
	if len(tests) == 1 {
		what = "this failing test"
	}
	return "Make " + what + " pass (fix the code, or the test if it is wrong):\n\n" + strings.Join(parts, "\n\n") + more
}

// FixFailedTestsWithAgent hands the last test run's failures to the agent
// chat (draft, or sent right away).
func (a *Area) FixFailedTestsWithAgent(send bool) {
	sess := a.sessions[TestsKey]
	var failed []testrun.Node
	if sess != nil && sess.request != nil {
		failed = FailedNodes(sess.tree)
	}
	if len(failed) == 0 {
		a.s.Toast("No failed tests", shell.ToastInfo)
		return
	}
	p := sess.request.File
	if p == "" && len(sess.request.Dirs) > 0 {
		p = sess.request.Dirs[0]
	}
	root := shell.RootOf(a.s.Workspace().Roots, p)
	var atts []as.Attachment
	for _, t := range failed {
		if t.Location != nil {
			atts = append(atts, as.Attachment{Path: t.Location.Path, StartLine: t.Location.Line, EndLine: t.Location.Line})
		}
	}
	a.s.Bus.Publish(agentreq.AskRequest{Prompt: FailedTestsPrompt(failed, root), Attachments: atts, Send: send, Root: root})
}
