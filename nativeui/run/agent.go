package run

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	as "flint/internal/agentsession"
	"flint/internal/runconfig"
	"flint/internal/runner"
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

// "Fix Failed Run with Agent" (store/run.ts fixRunExitWithAgent,
// lib/failurePrompts.ts runExitPrompt): a run that failed without a failed
// test goes to the agent chat with its command, how it ended and the end
// of its output.

// The bounds of the prompt (failurePrompts.ts RUN_OUTPUT_LINES,
// MAX_LINE_CHARS) and of the output kept per session (run.ts
// MAX_OUTPUT_CHARS; bytes here, UTF-16 units there).
const (
	RunOutputLines = 80
	MaxLineChars   = 500
	maxOutputBytes = 64 * 1024
)

// ansi is failurePrompts.ts ANSI: CSI (colours, cursor moves), OSC (titles,
// hyperlinks) and the other two-byte escapes.
var ansi = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)?|\x1b[@-Z\\\\-_]")

var crlf = regexp.MustCompile("\r+\n")

// OutputLines is terminal output as plain lines (outputLines): escape
// sequences stripped, a line rewritten with \r (a progress bar) reduced to
// what it showed last, blank lines at both ends gone.
func OutputLines(text string) []string {
	text = crlf.ReplaceAllString(ansi.ReplaceAllString(text, ""), "\n")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		parts := strings.Split(line, "\r")
		shown := ""
		for j := len(parts) - 1; j >= 0; j-- {
			if strings.TrimSpace(parts[j]) != "" {
				shown = parts[j]
				break
			}
		}
		lines[i] = strings.TrimRightFunc(shown, func(r rune) bool {
			return unicode.IsSpace(r) || r <= 0x1f || r == '\ufeff' // [\s\x00-\x08\x0b-\x1f]
		})
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	return lines
}

// OutputTail is the last n lines of output, each cut at MaxLineChars
// (outputTail).
func OutputTail(text string, n int) string {
	lines := OutputLines(text)
	lines = lines[max(0, len(lines)-n):]
	for i, l := range lines {
		lines[i] = agentreq.Cut(l, MaxLineChars)
	}
	return strings.Join(lines, "\n")
}

// DescribeRunCommand is the command line a configuration runs, as a user
// would type it (describeRunCommand).
func DescribeRunCommand(c runconfig.Config) string {
	words := func(parts ...[]string) string {
		var out []string
		for _, p := range parts {
			for _, w := range p {
				if w != "" {
					out = append(out, runconfig.Quote(w))
				}
			}
		}
		return strings.Join(out, " ")
	}
	one := func(s string) []string { return []string{s} }
	var main string
	switch c.Type {
	case runconfig.TypeGo:
		pkg := c.Package
		if pkg == "" {
			pkg = "."
		}
		main = words(one("go"), one("run"), c.BuildFlags, one(pkg), c.Args)
	case runconfig.TypeNpm:
		var rest []string
		if len(c.Args) > 0 {
			rest = append([]string{"--"}, c.Args...)
		}
		main = words(one("npm"), one("run"), one(c.Script), rest)
	case runconfig.TypeMake:
		main = words(one("make"), one(c.Target))
	default:
		if len(c.Args) > 0 {
			main = words(one(c.Command), c.Args)
		} else {
			main = c.Command
		}
	}
	if c.Before != "" {
		return c.Before + " && " + main
	}
	return main
}

var langNames = map[string]string{"go": "Go", "js": "JavaScript", "ext": "an extension's runner"}

// DescribeTestRequest is "Go tests in internal/db (TestOpen, TestClose)"
// (describeTestRequest).
func DescribeTestRequest(r testrun.Request, root string) string {
	where := ""
	if r.File != "" {
		where = relativePath(r.File, root)
	} else {
		ds := make([]string, len(r.Dirs))
		for i, d := range r.Dirs {
			if ds[i] = relativePath(d, root); ds[i] == "" {
				ds[i] = "."
			}
		}
		where = strings.Join(ds, ", ")
	}
	names := ""
	if len(r.Tests) > 0 {
		names = " (" + strings.Join(r.Tests[:min(10, len(r.Tests))], ", ")
		if len(r.Tests) > 10 {
			names += fmt.Sprintf(", …%d more", len(r.Tests)-10)
		}
		names += ")"
	}
	lang, ok := langNames[r.Lang]
	if !ok {
		lang = r.Lang
	}
	if r.Lang == "ext" {
		return "tests of " + where + " with " + lang + names
	}
	return lang + " tests in " + where + names
}

// DescribeExit is "exited with code 2", "was killed by SIGSEGV" or "failed
// to start: …" (describeExit).
func DescribeExit(e runner.Result) string {
	switch {
	case e.Error != "":
		return "failed to start: " + agentreq.Cut(e.Error, MaxLineChars)
	case e.Signal != "":
		return "was killed by " + e.Signal
	}
	return "exited with code " + strconv.Itoa(e.Code)
}

// FailedExit is whether a run ended in a way worth fixing: not stopped by
// the user, and not with code 0 (failedExit).
func FailedExit(e *runner.Result) bool {
	return e != nil && !e.Stopped && (e.Code != 0 || e.Signal != "" || e.Error != "")
}

// RunExitInfo is what RunExitPrompt tells (RunExitInfo).
type RunExitInfo struct {
	// Title is the configuration's name, or "Tests"; Kind "config" or "tests".
	Title, Kind string
	// Command is DescribeRunCommand, or DescribeTestRequest.
	Command string
	// Cwd is the absolute working directory, shown relative to root.
	Cwd string
	// EnvNames are the names of the variables the configuration sets; their
	// values are never read.
	EnvNames []string
	Exit     runner.Result
	Output   string
}

// RunExitPrompt asks to find out why a run failed and fix it
// (runExitPrompt).
func RunExitPrompt(r RunExitInfo, root string) string {
	how := DescribeExit(r.Exit)
	head := "`" + r.Title + "` failed (it " + how + "). Find out why and fix it:"
	if r.Kind == "tests" {
		head = "The test run (" + r.Command + ") " + how + " before any test reported a failure. Find out why and fix it:"
	}
	parts := []string{head}
	if r.Kind == "config" {
		cwd := ""
		if r.Cwd != "" && strings.TrimSuffix(r.Cwd, "/") != strings.TrimSuffix(root, "/") {
			cwd = relativePath(r.Cwd, root)
		}
		in := ""
		if cwd != "" {
			in = " (in " + cwd + ")"
		}
		parts = append(parts, "Command"+in+":\n\n"+agentreq.Fenced(r.Command, "sh"))
		if len(r.EnvNames) > 0 {
			parts = append(parts, "The configuration sets these environment variables (values not shown): "+strings.Join(r.EnvNames, ", "))
		}
	}
	if all := OutputLines(r.Output); len(all) > 0 {
		note := ""
		if len(all) > RunOutputLines {
			note = fmt.Sprintf(" (last %d lines)", RunOutputLines)
		}
		parts = append(parts, "Output"+note+":\n\n"+agentreq.Fenced(OutputTail(r.Output, RunOutputLines), ""))
	} else {
		parts = append(parts, "It printed nothing.")
	}
	return strings.Join(parts, "\n\n")
}

// canFixRunExit: a run that ended in a way "Fix with agent" can help with;
// for tests only when no test failed (then the failed-tests prompt is the
// better one).
func canFixRunExit(s *session) bool {
	if s == nil || s.running || !FailedExit(s.exit) {
		return false
	}
	return s.kind == "config" || len(FailedNodes(s.tree)) == 0
}

// fixableRunKey is the session "Fix Failed Run with Agent" acts on: the
// active run tab, else the last run ("" for none).
func (a *Area) fixableRunKey() string {
	if key := a.currentKey(); key != "" && canFixRunExit(a.sessions[key]) {
		return key
	}
	return ""
}

// FixRunExitWithAgent hands a failed run (key "": fixableRunKey) to the
// agent chat (draft, or sent right away).
func (a *Area) FixRunExitWithAgent(key string, send bool) {
	if key == "" {
		key = a.fixableRunKey()
	}
	s := a.sessions[key]
	if !canFixRunExit(s) {
		a.s.Toast("The last run did not fail", shell.ToastInfo)
		return
	}
	root := s.root
	if root == "" {
		p := ""
		switch {
		case s.request != nil && s.request.File != "":
			p = s.request.File
		case s.request != nil && len(s.request.Dirs) > 0:
			p = s.request.Dirs[0]
		case len(s.bases) > 0:
			p = s.bases[0]
		}
		root = shell.RootOf(a.s.Workspace().Roots, p)
	}
	command := s.title
	var env []string
	switch {
	case s.config != nil:
		command = DescribeRunCommand(*s.config)
		// Names only: values may be credentials and are never read into a prompt.
		env = slices.Sorted(maps.Keys(s.config.Env))
	case s.request != nil:
		command = DescribeTestRequest(*s.request, root)
	}
	cwd := root
	if len(s.bases) > 0 {
		cwd = s.bases[0]
	}
	prompt := RunExitPrompt(RunExitInfo{Title: s.title, Kind: s.kind, Command: command, Cwd: cwd, EnvNames: env,
		Exit: *s.exit, Output: strings.ToValidUTF8(string(s.output), "")}, root)
	a.s.Bus.Publish(agentreq.AskRequest{Prompt: prompt, Send: send, Root: root})
}

// keepOutput keeps the end of a session's output for RunExitPrompt
// (run.ts keepOutput).
func (s *session) keepOutput(data []byte) {
	s.output = append(s.output, data...)
	if len(s.output) > 2*maxOutputBytes {
		s.output = slices.Clone(s.output[len(s.output)-maxOutputBytes:])
	}
}
