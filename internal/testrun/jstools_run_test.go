package testrun_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flint/internal/testrun"
)

// Stand-ins for jest and vitest with the parts of their API Flint's programs
// (js/) use: they print the arguments they got and report one file.
var fakeJSTools = map[string]string{
	"node_modules/jest/package.json":     `{"name":"jest","version":"30.0.0","bin":"./bin/jest.js"}`,
	"node_modules/jest-cli/package.json": `{"name":"jest-cli","main":"index.js"}`,
	"node_modules/jest-cli/index.js":     ``,
	"node_modules/jest-config/index.js": `
const path = require('path')
exports.readInitialOptions = async (config) => {
  const configPath = path.resolve(config ?? 'jest.config.js')
  return { config: { rootDir: process.cwd(), ...require(configPath) }, configPath }
}`,
	"node_modules/jest/bin/jest.js": `
const args = process.argv.slice(2)
console.log('ARGS ' + JSON.stringify(args.map((a) => a.replace(/=.*[\\/]testrun[\\/]/, '=~/'))))
console.log('ENV ' + (process.env.FLINT_TEST_RUN === undefined))
const value = (flag) => args.filter((a) => a.startsWith(flag + '=')).map((a) => a.slice(flag.length + 1))
const config = value('--config').map(require)[0]
if (config) console.log('CONFIG ' + JSON.stringify({ ...config, reporters: config.reporters.map((r) => String(r).split(/[\\/]/).pop()) }))
const file = require('path').resolve('a.test.js')
const test = () => ({ path: file, context: { config: { id: '1' } } }) // a new object each time, as from a worker
const cases = [
  { ancestorTitles: ['cart'], title: 'adds', status: 'passed', duration: 3, failureMessages: [], invocations: 1, location: { line: 2, column: 3 } },
  { ancestorTitles: ['cart'], title: 'breaks', status: 'failed', duration: 1, invocations: 1,
    failureMessages: ['Error: expected 1\n    at Object.<anonymous> (' + file + ':4:5)\n    at run (/x/node_modules/jest-circus/run.js:1:1)'] },
]
const skipped = { ancestorTitles: ['cart'], title: 'later', status: 'todo', failureMessages: [] }
for (const path of [...value('--reporters'), ...(config?.reporters ?? [])].filter((r) => require('path').isAbsolute(String(r)))) {
  const reporter = new (require(path))()
  reporter.onTestStart(test())
  for (const c of cases) reporter.onTestCaseResult(test(), c)
  reporter.onTestResult(test(), { testResults: [...cases, skipped], numFailingTests: 1, perfStats: { runtime: 9 } })
  reporter.onRunComplete(new Set(), {})
}
process.exitCode = 1`,

	"node_modules/vitest/package.json": `{"name":"vitest","version":"3.0.0","type":"module","bin":{"vitest":"./vitest.mjs"},"exports":{"./node":{"default":"./node.js"}}}`,
	"node_modules/vitest/vitest.mjs":   ``,
	"node_modules/vitest/node.js": `
import { resolve } from 'node:path'
export const parseCLI = (argv) => ({ filter: argv.filter((a) => !a.startsWith('-')).slice(2), options: argv.includes('--coverage') ? { coverage: { enabled: true } } : {} })
export async function startVitest(mode, filter, options, { plugins }) {
  const config = { test: { reporters: ['verbose'] } }
  for (const p of plugins) p.config(config)
  const [own, reporter] = config.test.reporters
  console.log('RUN ' + JSON.stringify({ mode, filter, own, name: options.testNamePattern, run: options.run, coverage: options.coverage, timeout: options.testTimeout }))
  if (reporter) {
    const module = { type: 'module', moduleId: resolve('a.test.js'), state: () => 'failed', diagnostic: () => ({ duration: 9 }), errors: () => [] }
    const suite = { type: 'suite', name: 'cart', parent: module, module }
    const test = (id, name, state, line, errors) => ({ type: 'test', id, name, module, parent: suite, location: { line, column: 3 }, diagnostic: () => ({ duration: 3 }), result: () => ({ state, errors }) })
    const failure = { name: 'AssertionError', message: 'expected 1', stack: 'AssertionError: expected 1\n    at x', stacks: [{ file: module.moduleId, line: 4, column: 5 }] }
    const tests = [test(1, 'adds', 'passed', 2), test(2, 'breaks', 'failed', 3, [failure]), test(3, 'later', 'skipped', 6)]
    module.children = { allTests: () => tests }
    reporter.onTestModuleStart(module)
    reporter.onTestCaseResult(tests[0])
    reporter.onTestCaseResult(tests[1])
    reporter.onTestModuleEnd(module)
    reporter.onTestRunEnd([module], [])
    reporter.onFinished([], [])
  }
  process.exitCode = 1
  return { shouldKeepServer: () => false, exit: async () => {} }
}`,
	"a.test.js": "describe('cart', () => {\n  it('adds', () => {})\n  it('breaks', () => {})\n})\n",
}

// jsToolProject writes the stand-ins and a package.json with the test script.
func jsToolProject(t *testing.T, script string, more map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	privateCache(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"package.json": `{"scripts":{"test":` + quoteJSON(script) + `}}`}
	for _, set := range []map[string]string{fakeJSTools, more} {
		for name, content := range set {
			files[name] = content
		}
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func privateCache(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, dir)
	}
}

// quoteJSON is s as JSON.stringify writes it.
func quoteJSON(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSpace(b.String())
}

func jsPlan(t *testing.T, req testrun.Request, debug bool) testrun.Plan {
	t.Helper()
	req.Lang = testrun.LangJS
	planRun := testrun.PlanRun
	if debug {
		planRun = testrun.PlanJSDebug
	}
	plan, err := planRun(req)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// checkCart checks the tree both stand-ins report.
func checkCart(t *testing.T, root string, nodes map[string]testrun.Node) {
	t.Helper()
	for id, status := range map[string]testrun.Status{
		"a.test.js": testrun.Failed, "a.test.js › cart": testrun.Failed, "a.test.js › cart · adds": testrun.Passed,
		"a.test.js › cart · breaks": testrun.Failed, "a.test.js › cart · later": testrun.Skipped,
	} {
		if nodes[id].Status != status {
			t.Errorf("%s: %+v, want %s", id, nodes[id], status)
		}
	}
	if len(nodes) != 5 {
		t.Errorf("%d nodes: %+v", len(nodes), nodes)
	}
	failed := nodes["a.test.js › cart · breaks"]
	if !strings.Contains(failed.Output, "expected 1") || strings.Contains(failed.Output, "node_modules") ||
		failed.Location == nil || *failed.Location != (testrun.Location{Path: filepath.Join(root, "a.test.js"), Line: 4, Column: 5}) {
		t.Errorf("failure: %+v", failed)
	}
}

func TestJestEndToEnd(t *testing.T) {
	root := jsToolProject(t, "jest --watch --ci --json --outputFile out.json --coverage", map[string]string{"jest.config.js": "module.exports = {}"})
	nodes, console, res := run(t, jsPlan(t, testrun.Request{Dirs: []string{root}}, false))
	checkCart(t, root, nodes)
	if res.Code != 1 || !strings.Contains(console, `ARGS ["--ci","--coverage","--reporters=default","--reporters=~/jest-reporter.cjs","--testLocationInResults"]`) ||
		!strings.Contains(console, "ENV true") || strings.Contains(console, "\x1e") {
		t.Errorf("code %d, console:\n%s", res.Code, console)
	}

	file := filepath.Join(root, "a.test.js")
	_, console, _ = run(t, jsPlan(t, testrun.Request{Dirs: []string{root}, File: file, Tests: []string{"cart adds"}}, false))
	if !strings.Contains(console, `"--testNamePattern=^ ?(?:cart(?: >)? adds)$","--coverage=false","--runTestsByPath",`+quoteJSON(file)+`]`) || strings.Contains(console, `"--coverage",`) {
		t.Errorf("one test:\n%s", console)
	}

	nodes, console, _ = run(t, jsPlan(t, testrun.Request{Dirs: []string{root}, File: file, Tests: []string{"cart adds"}}, true))
	if len(nodes) != 0 || strings.Contains(console, "--reporters") || !strings.Contains(console, `"--runInBand","--testTimeout=86400000"`) {
		t.Errorf("debugged run: %+v\n%s", nodes, console)
	}
}

// TestJestKeepsTheProjectsReporters: reporters with options can't be given on
// the command line, so the configuration is handed over with one more.
func TestJestKeepsTheProjectsReporters(t *testing.T) {
	root := jsToolProject(t, "jest -c conf/jest.js", map[string]string{
		"conf/jest.js": `module.exports = { reporters: ['default', ['junit', { out: 'x' }]], projects: ['<rootDir>/a', { displayName: 'dom' }, { rootDir: 'sub' }] }`,
	})
	nodes, console, _ := run(t, jsPlan(t, testrun.Request{Dirs: []string{root}}, false))
	checkCart(t, root, nodes)
	for _, want := range []string{
		`ARGS ["--config=~/jest-config.cjs","--testLocationInResults"]`,
		`"reporters":["default","junit,[object Object]","jest-reporter.cjs"]`,
		`"projects":["<rootDir>/a",{"displayName":"dom","rootDir":` + quoteJSON(filepath.Join(root, "conf")) + `},{"rootDir":` + quoteJSON(filepath.Join(root, "conf", "sub")) + `}]`,
	} {
		if !strings.Contains(console, want) {
			t.Errorf("console lacks %s:\n%s", want, console)
		}
	}
}

func TestVitestEndToEnd(t *testing.T) {
	root := jsToolProject(t, "vitest run src --coverage", nil)
	nodes, console, res := run(t, jsPlan(t, testrun.Request{Dirs: []string{root}}, false))
	checkCart(t, root, nodes)
	if res.Code != 1 || !strings.Contains(console, `RUN {"mode":"test","filter":["src"],"own":"verbose","run":true,"coverage":{"enabled":true}}`) {
		t.Errorf("code %d, console:\n%s", res.Code, console)
	}

	file := filepath.Join(root, "a.test.js")
	_, console, _ = run(t, jsPlan(t, testrun.Request{Dirs: []string{root}, File: file, Tests: []string{"cart"}}, false))
	if !strings.Contains(console, `"filter":[`+quoteJSON(file)+`],"own":"verbose","name":"^ ?(?:cart(?:(?: >)? .*)?)$","run":true,"coverage":{"enabled":false}}`) {
		t.Errorf("one suite:\n%s", console)
	}

	nodes, console, _ = run(t, jsPlan(t, testrun.Request{Dirs: []string{root}, File: file}, true))
	if len(nodes) != 0 || !strings.Contains(console, `"timeout":0`) {
		t.Errorf("debugged run: %+v\n%s", nodes, console)
	}
}

// TestJSToolsWriteNothingIntoTheProject: the programs live in the cache folder.
func TestJSToolsWriteNothingIntoTheProject(t *testing.T) {
	root := jsToolProject(t, "jest", map[string]string{"jest.config.js": "module.exports = { reporters: ['default'] }"})
	list := func() []string {
		var names []string
		if err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
			names = append(names, path)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return names
	}
	before := list()
	run(t, jsPlan(t, testrun.Request{Dirs: []string{root}}, false))
	if after := list(); !slices.Equal(before, after) {
		t.Errorf("files before %v, after %v", before, after)
	}
}
