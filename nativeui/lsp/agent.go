package lsp

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gioui.org/io/key"

	as "flint/internal/agentsession"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/editor"
	"flint/nativeui/shell"
)

// "Fix with agent" for language-server diagnostics (lib/lspAgent.ts, the
// prompts of lib/agentPrompt.ts).

// Problem is one editor problem, with 1-based line and column numbers
// (agentPrompt.ts Problem).
type Problem struct {
	Line, Col int
	// EndLine is the last line the problem covers (≥ Line).
	EndLine  int
	Severity string // error, warning, info, hint
	Source   string // who reported it, e.g. gopls
	Message  string
}

// The lines of context shown around a problem, and above how many separate
// snippets the agent gets the file path instead (CONTEXT_LINES,
// MAX_SNIPPETS).
const (
	ContextLines = 2
	MaxSnippets  = 8
)

func relativePath(p, root string) string {
	r := strings.TrimSuffix(root, "/")
	if root != "" && p != root && strings.HasPrefix(p, r+"/") {
		return p[len(r)+1:]
	}
	return p
}

// ProblemLine is "12:5 error (gopls): message", continuation lines of the
// message indented.
func ProblemLine(p Problem) string {
	src := ""
	if p.Source != "" {
		src = " (" + p.Source + ")"
	}
	msg := strings.ReplaceAll(strings.TrimSpace(p.Message), "\n", "\n  ")
	return fmt.Sprintf("%d:%d %s%s: %s", p.Line, p.Col, p.Severity, src, msg)
}

// ProblemPrompt asks to fix one problem in a file.
func ProblemPrompt(path, root string, p Problem) string {
	rel := relativePath(path, root)
	by := ""
	if p.Source != "" {
		by = " reported by " + p.Source
	}
	return "Fix this " + p.Severity + by + " in " + rel + ":\n\n- " + rel + ":" + ProblemLine(p)
}

var severityRank = map[string]int{"error": 0, "warning": 1, "info": 2, "hint": 3}

func sortProblems(ps []Problem) []Problem {
	out := slices.Clone(ps)
	slices.SortStableFunc(out, func(a, b Problem) int {
		if d := severityRank[a.Severity] - severityRank[b.Severity]; d != 0 {
			return d
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return a.Col - b.Col
	})
	return out
}

func countSummary(ps []Problem) string {
	var order []string
	counts := map[string]int{}
	for _, p := range sortProblems(ps) {
		if counts[p.Severity] == 0 {
			order = append(order, p.Severity)
		}
		counts[p.Severity]++
	}
	parts := make([]string, len(order))
	for i, s := range order {
		n := counts[s]
		if n == 1 {
			parts[i] = "1 " + s
		} else {
			parts[i] = strconv.Itoa(n) + " " + s + "s"
		}
	}
	return strings.Join(parts, ", ")
}

// FileProblemsPrompt asks to fix every problem of a file, worst first.
func FileProblemsPrompt(path, root string, ps []Problem) string {
	if len(ps) == 1 {
		return ProblemPrompt(path, root, ps[0])
	}
	rel := relativePath(path, root)
	lines := make([]string, 0, len(ps))
	for _, p := range sortProblems(ps) {
		lines = append(lines, "- "+ProblemLine(p))
	}
	return fmt.Sprintf("Fix these %d problems (%s) in %s:\n\n%s", len(ps), countSummary(ps), rel, strings.Join(lines, "\n"))
}

// ProblemAttachments are attachments with the lines around each problem
// (overlapping ranges merged); too many separate places: one attachment
// naming the file. line(n) is the 1-based line n of a document of count
// lines.
func ProblemAttachments(path string, count int, line func(n int) string, ps []Problem) []as.Attachment {
	var ranges [][2]int
	for _, p := range ps {
		ranges = append(ranges, [2]int{max(1, min(p.Line, count)-ContextLines), min(count, max(p.EndLine, p.Line)+ContextLines)})
	}
	slices.SortStableFunc(ranges, func(a, b [2]int) int { return a[0] - b[0] })
	var merged [][2]int
	for _, r := range ranges {
		if n := len(merged); n > 0 && r[0] <= merged[n-1][1]+1 {
			merged[n-1][1] = max(merged[n-1][1], r[1])
			continue
		}
		merged = append(merged, r)
	}
	if len(merged) == 0 || len(merged) > MaxSnippets {
		return []as.Attachment{{Path: path}}
	}
	out := make([]as.Attachment, len(merged))
	for i, r := range merged {
		var text []string
		for n := r[0]; n <= r[1]; n++ {
			text = append(text, line(n))
		}
		out[i] = as.Attachment{Path: path, StartLine: r[0], EndLine: r[1], Text: strings.Join(text, "\n")}
	}
	return out
}

var severityNames = map[editor.Severity]string{editor.SeverityError: "error", editor.SeverityWarning: "warning",
	editor.SeverityInfo: "info", editor.SeverityHint: "hint"}

// toProblem is a diagnostic of d's editor as a Problem.
func toProblem(d *doc, x editor.Diagnostic) Problem {
	line, char := d.ed.UTF16Pos(x.From)
	end := x.To
	if end.Less(x.From) {
		end = x.From
	}
	return Problem{Line: line + 1, Col: char + 1, EndLine: end.Line + 1, Severity: severityNames[x.Severity], Source: x.Source, Message: x.Message}
}

func (a *Area) askProblems(d *doc, ps []Problem, send bool, prompt string) {
	b := d.ed.Doc().Buffer()
	atts := ProblemAttachments(d.path, b.LineCount(), func(n int) string { return b.Line(n - 1) }, ps)
	a.s.Bus.Publish(agentreq.AskRequest{Prompt: prompt, Attachments: atts, Send: send})
}

// FixProblemWithAgent hands one diagnostic, with the lines around it, to
// the agent chat (fixProblemWithAgent).
func (a *Area) FixProblemWithAgent(d *doc, x editor.Diagnostic, send bool) {
	p := toProblem(d, x)
	a.askProblems(d, []Problem{p}, send, ProblemPrompt(d.path, shell.RootOf(a.s.Workspace().Roots, d.path), p))
}

// FixFileProblemsWithAgent: every diagnostic of the file in one message
// (fixFileProblemsWithAgent).
func (a *Area) FixFileProblemsWithAgent(d *doc, send bool) {
	var ps []Problem
	for _, x := range d.ed.Diagnostics() {
		ps = append(ps, toProblem(d, x))
	}
	if len(ps) == 0 {
		a.s.Toast("No problems in this file", shell.ToastInfo)
		return
	}
	a.askProblems(d, ps, send, FileProblemsPrompt(d.path, shell.RootOf(a.s.Workspace().Roots, d.path), ps))
}

// agentActions are a diagnostic's agent buttons (lspAgent.ts agentActions).
func (a *Area) agentActions(d *doc, x *editor.Diagnostic, count int) []editor.DiagnosticAction {
	// ⌥-click sends right away (lspAgent.ts altClick).
	fix := editor.DiagnosticAction{Name: "Fix with agent", RunWith: func(m key.Modifiers) { a.FixProblemWithAgent(d, *x, m.Contain(key.ModAlt)) }}
	if count <= 1 {
		return []editor.DiagnosticAction{fix}
	}
	return []editor.DiagnosticAction{fix, {Name: fmt.Sprintf("Fix all %d in file", count),
		RunWith: func(m key.Modifiers) { a.FixFileProblemsWithAgent(d, m.Contain(key.ModAlt)) }}}
}
