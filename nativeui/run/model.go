package run

// Pure helpers ported from the web UI's lib/ files: the test result tree
// (lib/runTree.ts), test and debugger file kinds (lib/testFiles.ts,
// lib/debugFiles.ts), path links in output (lib/pathLinks.ts), durations
// (lib/format.ts), argument and environment lines (lib/shellArgs.ts), the
// configuration summary (RunWidget.tsx describe) and the breakpoint map
// (lib/breakpoints.ts).

import (
	"fmt"
	"maps"
	"math"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/testrun"
)

// ---------- test tree (lib/runTree.ts) ----------

// Tree is a run's test results: nodes by id and child ids in arrival
// order ("" holds the roots). Trees are replaced, never changed in place,
// by ApplyNodes.
type Tree struct {
	Nodes    map[string]testrun.Node
	Children map[string][]string
}

// EmptyTree is a tree without nodes.
func EmptyTree() *Tree {
	return &Tree{Nodes: map[string]testrun.Node{}, Children: map[string][]string{}}
}

// ApplyNodes returns tree with the updates applied: a new id is appended
// to its parent's children, a known one replaced (applyNodes).
func ApplyNodes(t *Tree, updates []testrun.Node) *Tree {
	if len(updates) == 0 {
		return t
	}
	out := &Tree{Nodes: maps.Clone(t.Nodes), Children: maps.Clone(t.Children)}
	copied := map[string]bool{}
	for _, u := range updates {
		if _, ok := out.Nodes[u.ID]; !ok {
			if !copied[u.Parent] {
				out.Children[u.Parent] = slices.Clone(out.Children[u.Parent])
				copied[u.Parent] = true
			}
			out.Children[u.Parent] = append(out.Children[u.Parent], u.ID)
		}
		out.Nodes[u.ID] = u
	}
	return out
}

// Counts are the tests of a tree by status (TestCounts).
type Counts struct{ Passed, Failed, Skipped, Running, Total int }

// CountTests counts the tests without children (countTests).
func CountTests(t *Tree) Counts {
	var c Counts
	for _, n := range t.Nodes {
		if n.Kind != testrun.KindTest || len(t.Children[n.ID]) > 0 {
			continue
		}
		c.Total++
		switch n.Status {
		case testrun.Passed:
			c.Passed++
		case testrun.Failed, testrun.Cancelled:
			c.Failed++
		case testrun.Skipped:
			c.Skipped++
		default:
			c.Running++
		}
	}
	return c
}

// FailedNodes are the failed nodes none of whose children failed
// (failedNodes), in tree order.
func FailedNodes(t *Tree) []testrun.Node {
	var out []testrun.Node
	t.walk("", func(n testrun.Node) {
		if n.Status != testrun.Failed {
			return
		}
		for _, c := range t.Children[n.ID] {
			if t.Nodes[c].Status == testrun.Failed {
				return
			}
		}
		out = append(out, n)
	})
	return out
}

func (t *Tree) walk(parent string, fn func(testrun.Node)) {
	for _, id := range t.Children[parent] {
		if n, ok := t.Nodes[id]; ok {
			fn(n)
		}
		t.walk(id, fn)
	}
}

// RerunFailedRequest reruns only what failed; false when nothing failed
// (rerunFailedRequest).
func RerunFailedRequest(t *Tree, last testrun.Request) (testrun.Request, bool) {
	failed := FailedNodes(t)
	if len(failed) == 0 {
		return testrun.Request{}, false
	}
	var tests []string
	whole := false
	for _, n := range failed {
		if n.Test == "" {
			whole = true // a build error reruns its whole package
		}
	}
	if !whole {
		for _, n := range failed {
			tests = appendUnique(tests, n.Test)
		}
	}
	if last.Lang == testrun.LangGo {
		var dirs []string
		for _, n := range failed {
			if n.Dir != "" {
				dirs = appendUnique(dirs, n.Dir)
			}
		}
		if len(dirs) == 0 {
			dirs = last.Dirs
		}
		return testrun.Request{Lang: testrun.LangGo, Dirs: dirs, Tests: tests}, true
	}
	out := last
	out.Tests = tests
	return out, true
}

// NodeRequest runs one node again (nodeRequest).
func NodeRequest(n testrun.Node, last testrun.Request) testrun.Request {
	var tests []string
	if n.Test != "" {
		tests = []string{n.Test}
	}
	if last.Lang == testrun.LangGo {
		dirs := last.Dirs
		if n.Dir != "" {
			dirs = []string{n.Dir}
		}
		return testrun.Request{Lang: testrun.LangGo, Dirs: dirs, Tests: tests}
	}
	out := last
	out.Tests = tests
	return out
}

func appendUnique(xs []string, s string) []string {
	if slices.Contains(xs, s) {
		return xs
	}
	return append(xs, s)
}

// Row is a visible row of the results tree.
type Row struct {
	Node        testrun.Node
	Depth       int
	HasChildren bool
}

// VisibleRows lists the rows in tree order; with hidePassed only branches
// with something else stay (RunView.tsx visibleRows).
func VisibleRows(t *Tree, collapsed map[string]bool, hidePassed bool) []Row {
	var keep func(id string) bool
	keep = func(id string) bool {
		n, ok := t.Nodes[id]
		if !ok {
			return false
		}
		if !hidePassed || n.Status != testrun.Passed {
			return true
		}
		return slices.ContainsFunc(t.Children[id], keep)
	}
	var rows []Row
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		for _, id := range t.Children[parent] {
			if !keep(id) {
				continue
			}
			rows = append(rows, Row{Node: t.Nodes[id], Depth: depth, HasChildren: len(t.Children[id]) > 0})
			if !collapsed[id] {
				walk(id, depth+1)
			}
		}
	}
	walk("", 0)
	return rows
}

// ---------- files (lib/testFiles.ts, lib/debugFiles.ts) ----------

var jsTestRE = regexp.MustCompile(`\.(test|spec)\.(ts|tsx|mts|cts|js|jsx|mjs|cjs)$`)

// TestLang is the test runner of a file: "go", "js" or "" (testLang).
func TestLang(p string) string {
	base := path.Base(p)
	if strings.HasSuffix(base, "_test.go") {
		return testrun.LangGo
	}
	if jsTestRE.MatchString(base) {
		return testrun.LangJS
	}
	return ""
}

func extOf(p string) string {
	base := path.Base(p)
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		return strings.ToLower(base[i:])
	}
	return ""
}

// BuiltinDebugger is the debugger Flint has for a file: "dlv", "debugpy",
// "js-debug" or "" (builtinDebugger).
func BuiltinDebugger(p string) string {
	switch extOf(p) {
	case ".go":
		return "dlv"
	case ".py":
		return "debugpy"
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return "js-debug"
	}
	return ""
}

// DebuggerLabels name the built-in debuggers (DEBUGGER_LABELS).
var DebuggerLabels = map[string]string{"dlv": "Delve", "debugpy": "debugpy", "js-debug": "js-debug"}

// CanSetBreakpoints: a debugger handles the file (canSetBreakpoints with
// no extension debugger; see the package doc).
func CanSetBreakpoints(p string) bool { return BuiltinDebugger(p) != "" }

// CanDebugFile: "Debug File" applies (canDebugFile): Python, JavaScript
// and TypeScript.
func CanDebugFile(p string) bool {
	d := BuiltinDebugger(p)
	return d != "" && d != "dlv"
}

// CanDebugTests: Go and JavaScript test files (canDebugTests).
func CanDebugTests(p string) bool { return TestLang(p) != "" }

// StartLine is the debug console's first line (startLine).
func StartLine(name, debugger string) string {
	if debugger == "debugpy" || debugger == "js-debug" {
		return "Starting " + name + " with " + debugger + "…"
	}
	return "Building and starting " + name + "…"
}

// DebuggableType: types that debug before their capabilities load.
func DebuggableType(t runconfig.Type) bool {
	return t == runconfig.TypeGo || t == runconfig.TypePython || t == runconfig.TypeNpm
}

// NotDebuggableHint is the title bar's Debug tooltip without a debugger.
const NotDebuggableHint = "Debugging needs a Go, Python, npm or node configuration"

// NotDebuggable is the toast for a configuration that can't be debugged.
func NotDebuggable(name string) string {
	return name + " can't be debugged: only Go, Python, npm and node configurations can."
}

// FormDebugger is the debugger of a configuration being edited
// (formDebugger).
func FormDebugger(typ, savedType runconfig.Type, savedDebugger string) string {
	switch typ {
	case runconfig.TypeGo:
		return "dlv"
	case runconfig.TypePython:
		return "debugpy"
	case runconfig.TypeNpm:
		return "js-debug"
	case runconfig.TypeCommand:
		if savedType == runconfig.TypeCommand {
			return savedDebugger
		}
	}
	return ""
}

// DebuggerNote is the line under the configuration editor (debuggerNote).
func DebuggerNote(debugger string) string {
	switch debugger {
	case "dlv":
		return "Debugging uses Delve (dlv)."
	case "debugpy":
		return "Debugging uses debugpy with the interpreter from Settings > Debugger, or the folder’s .venv."
	case "js-debug":
		return "Debugging uses js-debug (Settings > Debugger)."
	}
	return "This configuration can’t be debugged: only Go, Python, npm and node configurations can."
}

// ---------- formatting ----------

// FormatDuration is lib/format.ts formatDuration.
func FormatDuration(ms int64) string {
	switch {
	case ms < 1000:
		return fmt.Sprintf("%d ms", ms)
	case ms < 60_000:
		return fmt.Sprintf("%.2f s", float64(ms)/1000)
	}
	return fmt.Sprintf("%dm %ds", ms/60_000, int64(math.Round(float64(ms%60_000)/1000)))
}

// FormatElapsed is a test's time (RunView.tsx formatElapsed).
func FormatElapsed(ms float64) string {
	if ms < 1 {
		return "<1 ms"
	}
	if ms < 1000 {
		return fmt.Sprintf("%d ms", int64(math.Round(ms)))
	}
	return FormatDuration(int64(math.Round(ms)))
}

// ExitLabel is how a run ended, and whether that is a success (RunStatus).
func ExitLabel(e runner.Result) (label string, ok bool) {
	switch {
	case e.Stopped:
		label = "Stopped"
	case e.Error != "":
		label = "Failed to start"
	case e.Signal != "":
		label = "Killed (" + e.Signal + ")"
	default:
		label = "Exit code " + strconv.Itoa(e.Code)
	}
	ok = !e.Stopped && e.Error == "" && e.Signal == "" && e.Code == 0
	return label + " · " + FormatDuration(e.ElapsedMs), ok
}

// Describe says what a configuration runs (RunWidget.tsx describe).
func Describe(c runconfig.Config) string {
	args := ""
	if len(c.Args) > 0 {
		args = " " + strings.Join(c.Args, " ")
	}
	switch c.Type {
	case runconfig.TypeGo:
		return "go " + c.Package + args
	case runconfig.TypeNpm:
		cwd := ""
		if c.Cwd != "" {
			cwd = " · " + c.Cwd
		}
		return "run " + c.Script + args + cwd
	case runconfig.TypeMake:
		return "make " + c.Target
	case runconfig.TypePython:
		if c.Module != "" {
			return "python -m " + c.Module + args
		}
		return "python " + c.Program + args
	}
	return c.Command + args
}

// IsDetected: a detected configuration, not saved in .flint/run.json.
func IsDetected(c runconfig.Config) bool { return strings.HasPrefix(c.ID, "detected:") }

// ---------- lib/shellArgs.ts ----------

// SplitArgs splits a line as a POSIX shell would (splitArgs).
func SplitArgs(line string) []string {
	var out []string
	var cur strings.Builder
	has := false
	var quote rune
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' && i+1 < len(rs) {
				i++
				cur.WriteRune(rs[i])
			} else {
				cur.WriteRune(c)
			}
		case c == '"' || c == '\'':
			quote = c
			has = true
		case c == '\\' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			has = true
		case unicode.IsSpace(c):
			if has || cur.Len() > 0 {
				out = append(out, cur.String())
			}
			cur.Reset()
			has = false
		default:
			cur.WriteRune(c)
		}
	}
	if has || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

var plainArg = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

// JoinArgs joins arguments back into a line SplitArgs reads the same way.
func JoinArgs(args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		if a != "" && plainArg.MatchString(a) {
			parts[i] = a
		} else {
			parts[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(parts, " ")
}

// ParseEnv reads KEY=VALUE lines; blank lines and # comments are skipped.
func ParseEnv(text string) map[string]string {
	env := map[string]string{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		env[strings.TrimSpace(line[:eq])] = line[eq+1:]
	}
	return env
}

// FormatEnv writes env as KEY=value lines (in key order; a JS object
// keeps insertion order, which a Go map doesn't have).
func FormatEnv(env map[string]string) string {
	keys := slices.Sorted(maps.Keys(env))
	lines := make([]string, len(keys))
	for i, k := range keys {
		lines[i] = k + "=" + env[k]
	}
	return strings.Join(lines, "\n")
}

// ---------- lib/pathLinks.ts ----------

// PathLink is a file path in a line of output: bytes [Start, End).
type PathLink struct {
	Start, End   int
	Path         string
	Line, Column int // 0 when absent
}

// pathRE is PATH_RE. JavaScript's lookbehind-free prefix group is kept:
// the path is the first submatch.
var pathRE = regexp.MustCompile(`(?:^|[\s'"` + "`" + `(\[<])((?:\.{0,2}/)?(?:[\w@.+-]+/)*[\w@+-][\w@.+-]*\.[A-Za-z0-9]{1,10}|(?:\.{0,2}/)?(?:[\w@.+-]+/)+[\w@.+-]+)(?::(\d+))?(?::(\d+))?`)

var versionRE = regexp.MustCompile(`^v?\d+(\.\d+)+$`)
var trailingPunct = regexp.MustCompile(`[.,:;]+$`)

// FindPathLinks finds file paths (with :line[:col]) in a line
// (findPathLinks).
func FindPathLinks(text string) []PathLink {
	var out []PathLink
	for _, m := range pathRE.FindAllStringSubmatchIndex(text, -1) {
		p := text[m[2]:m[3]]
		if versionRE.MatchString(p) || strings.Contains(p, "://") {
			continue
		}
		l := PathLink{Start: m[2], End: m[1], Path: trailingPunct.ReplaceAllString(p, "")}
		if m[4] >= 0 {
			l.Line, _ = strconv.Atoi(text[m[4]:m[5]])
		}
		if m[6] >= 0 {
			l.Column, _ = strconv.Atoi(text[m[6]:m[7]])
		}
		out = append(out, l)
	}
	return out
}

// ResolvePath resolves p against root (resolvePath).
func ResolvePath(root, p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	var out []string
	for _, part := range strings.Split(root+"/"+p, "/") {
		switch part {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, part)
		}
	}
	return "/" + strings.Join(out, "/")
}

// ---------- lib/breakpoints.ts ----------

// BreakpointMap holds 1-based lines per file, sorted and unique.
type BreakpointMap map[string][]int

// WithLines replaces a file's lines; the same map comes back when nothing
// changed (withLines).
func WithLines(m BreakpointMap, p string, lines []int) BreakpointMap {
	var next []int
	for _, l := range lines {
		if l > 0 {
			next = append(next, l)
		}
	}
	sort.Ints(next)
	next = slices.Compact(next)
	if slices.Equal(m[p], next) {
		return m
	}
	out := maps.Clone(m)
	if out == nil {
		out = BreakpointMap{}
	}
	if len(next) == 0 {
		delete(out, p)
	} else {
		out[p] = next
	}
	return out
}

// ToggleLine adds or removes a breakpoint (toggleLine).
func ToggleLine(m BreakpointMap, p string, line int) BreakpointMap {
	lines := m[p]
	if slices.Contains(lines, line) {
		return WithLines(m, p, slices.DeleteFunc(slices.Clone(lines), func(l int) bool { return l == line }))
	}
	return WithLines(m, p, append(slices.Clone(lines), line))
}
