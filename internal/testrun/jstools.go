package testrun

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"flint/internal/runconfig"
)

// jest and vitest report each test through a small program of Flint's (js/):
// it runs the project's installed runner, with the project's configuration and
// reporters, and adds a reporter that streams results on stdout (JSParser).
// pytest's is in py/ and does the same.
//
//go:embed js py
var programs embed.FS

// jsTool is a project's jest or vitest as its test script runs it.
type jsTool struct {
	name string // "jest" | "vitest"
	// cwd is the package whose script (or dependencies) named the tool.
	cwd string
	// dir and bin are the installed package and its command.
	dir, bin string
	// before is what the script runs first; after tells that more follows.
	before string
	after  bool
	// env, nodeFlags and args come from the script's command.
	env, nodeFlags, args []string
}

// jsToolVersions are the oldest versions the programs in js/ work with.
var jsToolVersions = map[string][2]int{"jest": {27, 0}, "vitest": {1, 6}}

// findJSTool tells which tool runs the tests of the package at pkgDir. A
// package without a test script uses its only installed one, or, for a test
// file, the script of a package above it (a monorepo's root).
func findJSTool(pkgDir, file string) (jsTool, bool) {
	pkg, err := readPackageJSON(pkgDir)
	if err != nil {
		return jsTool{}, false
	}
	if t, ok := pkg.tool(pkgDir); ok || pkg.testScript() != "" {
		return t, ok
	}
	if file == "" || importsNodeTest(file) {
		return jsTool{}, false
	}
	for dir := filepath.Dir(pkgDir); ; dir = filepath.Dir(dir) {
		if dir = findUp(dir, "package.json"); dir == "" {
			return jsTool{}, false
		}
		if pkg, err := readPackageJSON(dir); err == nil && (pkg.testScript() != "" || pkg.dependency() != "") {
			return pkg.tool(dir)
		}
		if filepath.Dir(dir) == dir {
			return jsTool{}, false
		}
	}
}

func importsNodeTest(file string) bool {
	data, err := os.ReadFile(file)
	return err == nil && bytes.Contains(data, []byte("node:test"))
}

type packageJSON struct {
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func readPackageJSON(dir string) (packageJSON, error) {
	var pkg packageJSON
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return pkg, err
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return pkg, fmt.Errorf("%s/package.json: %w", dir, err)
	}
	return pkg, nil
}

func (p packageJSON) testScript() string {
	script := strings.TrimSpace(p.Scripts["test"])
	if strings.Contains(script, "no test specified") {
		return "" // npm init's placeholder
	}
	return script
}

// dependency is the tool the package depends on, "" for none or both.
func (p packageJSON) dependency() string {
	found := ""
	for name := range jsToolVersions {
		if p.Dependencies[name] == "" && p.DevDependencies[name] == "" {
			continue
		}
		if found != "" {
			return ""
		}
		found = name
	}
	return found
}

// tool is the tool the package's tests run with, if it is one Flint knows,
// installed and recent enough.
func (p packageJSON) tool(dir string) (jsTool, bool) {
	t := jsTool{name: p.dependency()}
	if script := p.testScript(); script != "" {
		var ok bool
		if t, ok = p.scriptTool(script, 0); !ok {
			return jsTool{}, false
		}
	}
	return t, t.name != "" && t.locate(dir)
}

// locate finds the installed package in node_modules at or above dir.
func (t *jsTool) locate(dir string) bool {
	at := findUp(dir, filepath.Join("node_modules", t.name, "package.json"))
	if at == "" {
		return false
	}
	// pnpm links packages; their own dependencies are next to the link's target.
	pkg, err := filepath.EvalSymlinks(filepath.Join(at, "node_modules", t.name))
	if err != nil {
		return false
	}
	var meta struct {
		Version string          `json:"version"`
		Bin     json.RawMessage `json:"bin"`
	}
	data, err := os.ReadFile(filepath.Join(pkg, "package.json"))
	if err != nil || json.Unmarshal(data, &meta) != nil || !versionAtLeast(meta.Version, jsToolVersions[t.name]) {
		return false
	}
	var bin string
	if json.Unmarshal(meta.Bin, &bin) != nil {
		var bins map[string]string
		if json.Unmarshal(meta.Bin, &bins) != nil {
			return false
		}
		bin = bins[t.name]
	}
	t.cwd, t.dir, t.bin = dir, pkg, filepath.Join(pkg, filepath.FromSlash(bin))
	return bin != "" && within(t.bin, pkg)
}

func versionAtLeast(version string, want [2]int) bool {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	return err1 == nil && err2 == nil && (major > want[0] || major == want[0] && minor >= want[1])
}

var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// scriptTool finds the one jest or vitest command in a script. A script with
// anything Flint can't read exactly (variables, pipes, other wrappers) is left
// to the shell, as before.
func (p packageJSON) scriptTool(script string, depth int) (jsTool, bool) {
	parts, ok := splitScript(script)
	if !ok || depth > 4 { // scripts can call each other in a circle
		return jsTool{}, false
	}
	var found jsTool
	at := -1
	for i, part := range parts {
		t, ok := p.commandTool(part.words, depth)
		if !ok {
			continue
		}
		if at >= 0 {
			return jsTool{}, false
		}
		found, at = t, i
	}
	if at < 0 {
		return jsTool{}, false
	}
	var before []string
	for _, part := range parts[:at] {
		before = append(before, part.text)
	}
	if found.before != "" {
		before = append(before, found.before)
	}
	found.before = strings.Join(before, " && ")
	found.after = found.after || at < len(parts)-1
	return found, true
}

func (p packageJSON) commandTool(words []string, depth int) (jsTool, bool) {
	var t jsTool
	assignments := func() {
		for len(words) > 0 && envAssignment.MatchString(words[0]) {
			t.env, words = append(t.env, words[0]), words[1:]
		}
	}
	assignments()
	if len(words) > 0 && (words[0] == "cross-env" || words[0] == "cross-env-shell") {
		words = words[1:]
		assignments()
	}
	if len(words) == 0 {
		return jsTool{}, false
	}
	switch words[0] {
	case "npm", "pnpm", "yarn":
		rest := words[1:]
		if len(rest) == 2 && (rest[0] == "run" || rest[0] == "run-script") {
			inner, ok := p.scriptTool(p.Scripts[rest[1]], depth+1)
			inner.env = append(t.env, inner.env...)
			return inner, ok
		}
		if len(rest) > 1 && rest[0] == "exec" {
			rest = rest[1:]
		}
		words = rest
	case "npx":
		words = words[1:]
		for len(words) > 0 && (words[0] == "--no-install" || words[0] == "--no") {
			words = words[1:]
		}
	case "node":
		flags := nodeFlagsOf(words[1:])
		t.nodeFlags, words = flags, words[1+len(flags):]
	}
	if len(words) == 0 {
		return jsTool{}, false
	}
	base := path.Base(filepath.ToSlash(words[0]))
	t.name = strings.TrimSuffix(strings.TrimSuffix(base, path.Ext(base)), ".cmd")
	t.args = words[1:]
	if _, known := jsToolVersions[t.name]; !known {
		return jsTool{}, false
	}
	if t.name == "vitest" && len(t.args) > 0 && slices.Contains([]string{"bench", "init", "list", "related", "typecheck"}, t.args[0]) {
		return jsTool{}, false
	}
	return t, true
}

// nodeFlagsOf returns the options before node's script, with their values.
func nodeFlagsOf(words []string) []string {
	i := 0
	for i < len(words) && strings.HasPrefix(words[i], "-") {
		if nodeFlagTakesValue[words[i]] {
			i++
		}
		i++
	}
	return words[:min(i, len(words))]
}

type scriptPart struct {
	text  string
	words []string
}

// splitScript splits a script at && into commands and their words. It refuses
// whatever a shell would do more with: variables, substitutions, globs, pipes,
// redirections and escapes.
func splitScript(script string) ([]scriptPart, bool) {
	var parts []scriptPart
	for _, text := range strings.Split(script, "&&") {
		words, ok := splitWords(text)
		if !ok || len(words) == 0 {
			return nil, false
		}
		parts = append(parts, scriptPart{text: strings.TrimSpace(text), words: words})
	}
	return parts, true
}

func splitWords(text string) ([]string, bool) {
	var words []string
	var word strings.Builder
	open := false // a word is being read; it can be empty ('')
	quote := rune(0)
	for _, r := range text {
		switch {
		case r == quote:
			quote = 0
		case quote == '\'', quote == '"' && !strings.ContainsRune("$`\\!", r):
			word.WriteRune(r)
		case quote != 0:
			return nil, false
		case r == '\'' || r == '"':
			quote, open = r, true
		case r == ' ' || r == '\t':
			if open {
				words = append(words, word.String())
			}
			word.Reset()
			open = false
		case strings.ContainsRune("$`\\|&;<>()*?[]{}~#!\n\r", r):
			return nil, false
		default:
			word.WriteRune(r)
			open = true
		}
	}
	if open {
		words = append(words, word.String())
	}
	return words, quote == 0
}

// jsRun tells js/*-run what to run (FLINT_TEST_RUN).
type jsRun struct {
	Runner string   `json:"runner"`
	Bin    string   `json:"bin"`
	Args   []string `json:"args"`
	Files  []string `json:"files"`
	// Name is a regular expression over full test names, "" for all.
	Name string `json:"name"`
	// Report streams results; a debugged run only shows the runner's output.
	Report bool `json:"report"`
	Debug  bool `json:"debug"`
	// Coverage is the directory lcov.info goes to, "" for a run without.
	Coverage string `json:"coverage"`
	// Related limits the run to the tests that reach these source files.
	Related []string `json:"related"`
	// Provider is the only coverage provider vitest has installed, "" when
	// its default one is there.
	Provider string `json:"provider"`
}

// plan runs the tool for req; run says how. ok is false when Flint can't run
// the project's whole script this way.
func (t jsTool) plan(plan Plan, req Request, run jsRun) (_ Plan, ok bool, _ error) {
	files := req.files()
	whole := len(files) == 0 && len(req.Tests) == 0 && len(req.Related) == 0
	if whole && t.after {
		return Plan{}, false, nil
	}
	dir, err := programDir()
	if err != nil {
		return Plan{}, false, err
	}
	run.Runner, run.Bin, run.Args = t.dir, t.bin, append([]string{}, t.args...)
	run.Files, run.Related, run.Name = realPaths(files), realPaths(req.Related), jsToolPattern(req.Tests, files)
	spec, err := json.Marshal(run)
	if err != nil {
		return Plan{}, false, err
	}
	step := runconfig.NewCommand("node", append(slices.Clone(t.nodeFlags), filepath.Join(dir, t.name+"-run."+map[string]string{"jest": "cjs", "vitest": "mjs"}[t.name]))...)
	step.Label = t.label(req, files, run.Coverage != "")
	step.Env = append(slices.Clone(t.env), "FLINT_TEST_RUN="+string(spec))
	plan.Steps = []runconfig.Command{step}
	if whole && t.before != "" {
		plan.Steps = []runconfig.Command{runconfig.Shell(t.before), step}
	}
	plan.Cwd, plan.Root, plan.Format, plan.wanted = t.cwd, t.cwd, FormatJSTool, run.Name
	return plan, true, nil
}

// realPaths follows symbolic links: the tools know files by their real path.
func realPaths(files []string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		if real, err := filepath.EvalSymlinks(f); err == nil {
			f = real
		}
		out[i] = f
	}
	return out
}

// withoutCoverage drops the script's own coverage options, which a run with
// coverage replaces.
func withoutCoverage(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--coverage") {
			out = append(out, args[i])
		} else if args[i] != "--coverage" && !strings.Contains(args[i], "=") {
			i++ // its value
		}
	}
	return out
}

// maxLabelFiles bounds the changed files the command line above the output names.
const maxLabelFiles = 5

// label is the command as someone would type it.
func (t jsTool) label(req Request, files []string, cover bool) string {
	args := slices.Clone(t.args)
	if cover {
		args = append(withoutCoverage(args), "--coverage")
	}
	more := 0
	if len(req.Related) > 0 {
		if t.name == "vitest" {
			args = append([]string{"related", "--run"}, slices.DeleteFunc(args, func(a string) bool { return a == "run" || a == "--run" })...)
		} else {
			args = append(args, "--findRelatedTests")
		}
		files = req.Related[:min(len(req.Related), maxLabelFiles)]
		more = len(req.Related) - len(files)
	}
	words := append([]string{t.name}, args...)
	for _, f := range files {
		if rel, err := filepath.Rel(t.cwd, f); err == nil {
			f = filepath.ToSlash(rel)
		}
		words = append(words, f)
	}
	if len(req.Tests) == 1 {
		words = append(words, "-t", req.Tests[0])
	}
	for i, w := range words {
		words[i] = runconfig.Quote(w)
	}
	line := strings.Join(words, " ")
	if len(req.Tests) > 1 {
		line += fmt.Sprintf("  # %d tests", len(req.Tests))
	}
	if more > 0 {
		line += fmt.Sprintf("  # and %d more files", more)
	}
	return line
}

// jsToolPattern selects tests by full name, which jest and vitest search for
// the pattern: a test exactly, a suite with everything in it. A name that isn't
// a test in the files' source (a suite, or one made at run time) selects both.
// jest joins the names of suites and test with a space; vitest does so too up to
// some version, with one more in front in vitest 1, and later uses " > ".
func jsToolPattern(tests, files []string) string {
	if len(tests) == 0 {
		return ""
	}
	known := map[string]bool{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, m := range jsMarks(string(data)) {
			if m.Kind == MarkTest {
				known[m.Name] = true
			}
		}
	}
	alternatives := make([]string, len(tests))
	for i, name := range tests {
		alternatives[i] = strings.ReplaceAll(regexp.QuoteMeta(name), " ", "(?: >)? ")
		if !known[name] {
			alternatives[i] += "(?:(?: >)? .*)?"
		}
	}
	return "^ ?(?:" + strings.Join(alternatives, "|") + ")$"
}

// Programs are the files the plans of jest, vitest and pytest run, and the
// folder of this computer the plans name them in: a run in a container gets
// copies.
func Programs() (dir string, files map[string][]byte, err error) {
	if dir, err = programDir(); err != nil {
		return "", nil, err
	}
	files = map[string][]byte{}
	return dir, files, fs.WalkDir(programs, ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		files[path.Base(name)], err = programs.ReadFile(name)
		return err
	})
}

// programDir writes the programs in js/ and py/ to the user's cache directory,
// once per content, and returns where they are: node and Python need them as
// files, and nothing may be written into the project.
func programDir() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "Flint", "testrun")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, fs.WalkDir(programs, ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		content, err := programs.ReadFile(name)
		if err != nil {
			return err
		}
		return writeIfChanged(filepath.Join(dir, path.Base(name)), content)
	})
}

// writeIfChanged replaces path in one step: a run may be reading it.
func writeIfChanged(path string, content []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, content) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(content)
	if err := errors.Join(werr, tmp.Close()); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}
