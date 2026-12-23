//go:build integration

package testrun_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/testrun"
)

const cartTests = `describe('cart (total)', () => {
  it('adds prices', () => { expect(1 + 2).toBe(3) })
  it('adds prices twice', () => { expect(1 + 2).toBe(3) })
  it('costs [sale] $5?', () => {
    expect(9).toBe(8)
  })
  it.skip('rounds', () => {})
  it.todo('handles currencies')
  describe('empty', () => {
    it('is zero', () => { console.log('hello from a test') })
  })
})
`

// TestRealJSTools runs the jest and vitest versions installed in the folders
// of FLINT_JS_TOOLS (a path list; each holds node_modules):
//
//	FLINT_JS_TOOLS=/tmp/jest30:/tmp/vitest3 go test -tags integration -run RealJSTools ./internal/testrun
func TestRealJSTools(t *testing.T) {
	dirs := filepath.SplitList(os.Getenv("FLINT_JS_TOOLS"))
	if len(dirs) == 0 {
		t.Skip("FLINT_JS_TOOLS is not set")
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			modules := filepath.Join(dir, "node_modules")
			name, script, head := "vitest", "vitest run --coverage.enabled=false src", "import { describe, expect, it } from 'vitest'\n"
			config := map[string]string{"vitest.config.mjs": "export default { test: { reporters: ['default', ['junit', { outputFile: 'junit.xml' }]] } }\n"}
			if _, err := os.Stat(filepath.Join(modules, "jest")); err == nil {
				name, script, head = "jest", "jest", "\n"
				config = map[string]string{
					"jest.config.js": "module.exports = { reporters: ['default', ['<rootDir>/own.js', { word: 'hi' }]], projects: [{ displayName: 'unit', testEnvironment: 'node' }] }\n",
					"own.js":         "module.exports = class { constructor(g, o) { this.o = o }\n onRunComplete() { require('fs').writeFileSync('own.txt', this.o.word) } }\n",
				}
			}
			privateCache(t)
			root := t.TempDir()
			files := map[string]string{
				"package.json":       `{"scripts":{"test":` + quoteJSON(script) + `}}`,
				"src/cart.test.js":   head + cartTests,
				"src/broken.test.js": "import x from './missing'\n",
			}
			if name == "jest" {
				files["src/broken.test.js"] = "require('./missing')\n"
			}
			for n, content := range config {
				files[n] = content
			}
			for n, content := range files {
				path := filepath.Join(root, n)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(modules, filepath.Join(root, "node_modules")); err != nil {
				t.Fatal(err)
			}
			nodes, console, res := run(t, jsPlan(t, testrun.Request{Dirs: []string{root}}, false))
			project := ""
			if name == "jest" {
				project = " [unit]"
			}
			cart := "src/cart.test.js" + project
			for id, status := range map[string]testrun.Status{
				cart: testrun.Failed, cart + " › cart (total)": testrun.Failed,
				cart + " › cart (total) · adds prices":        testrun.Passed,
				cart + " › cart (total) · costs [sale] $5?":   testrun.Failed,
				cart + " › cart (total) · rounds":             testrun.Skipped,
				cart + " › cart (total) · handles currencies": testrun.Skipped,
				cart + " › cart (total) › empty · is zero":    testrun.Passed,
				"src/broken.test.js" + project:                testrun.Failed,
			} {
				if nodes[id].Status != status {
					t.Errorf("%s: %+v, want %s", id, nodes[id], status)
				}
			}
			failed := nodes[cart+" › cart (total) · costs [sale] $5?"]
			if failed.Location == nil || failed.Location.Line != 6 || failed.Location.Path != filepath.Join(root, "src/cart.test.js") || !strings.Contains(failed.Output, "8") {
				t.Errorf("failure: %+v", failed)
			}
			if broken := nodes["src/broken.test.js"+project]; !strings.Contains(broken.Output, "missing") {
				t.Errorf("file that doesn't load: %+v", broken)
			}
			if res.Code == 0 || !strings.Contains(console, "hello from a test") || strings.Contains(console, "\x1e") {
				t.Errorf("code %d, console:\n%s", res.Code, console)
			}
			own := map[string]string{"jest": "own.txt", "vitest": "junit.xml"}[name]
			version, err := os.ReadFile(filepath.Join(modules, name, "package.json"))
			if err != nil {
				t.Fatal(err)
			}
			// Before 29.2 jest has no way to read a configuration, and Flint's
			// reporter runs with jest's default one.
			old := strings.Contains(string(version), `"version": "27.`) || strings.Contains(string(version), `"version": "28.`)
			if _, err := os.Stat(filepath.Join(root, own)); err != nil && !old {
				t.Errorf("the project's own reporter didn't run: %v\n%s", err, console)
			}

			file := filepath.Join(root, "src/cart.test.js")
			for want, names := range map[string][]string{
				"adds prices":                  {"cart (total) adds prices"},
				"costs [sale] $5?":             {"cart (total) costs [sale] $5?"},
				"is zero":                      {"cart (total) empty"},
				"adds prices,costs [sale] $5?": {"cart (total) adds prices", "cart (total) costs [sale] $5?"},
			} {
				nodes, console, _ := run(t, jsPlan(t, testrun.Request{Dirs: []string{root}, File: file, Tests: names}, false))
				var ran []string
				for _, n := range strings.Split("adds prices,adds prices twice,costs [sale] $5?,is zero", ",") {
					for _, node := range nodes {
						if node.Kind == testrun.KindTest && node.Name == n && node.Status != testrun.Skipped {
							ran = append(ran, n)
						}
					}
				}
				if got := strings.Join(ran, ","); got != want {
					t.Errorf("%v ran %q, want %q\n%s", names, got, want, console)
				}
				_, console, _ = run(t, jsPlan(t, testrun.Request{Dirs: []string{root}, File: file, Tests: names}, true))
				if strings.Contains(console, "hello from a test") != (want == "is zero") {
					t.Errorf("debugged %v:\n%s", names, console)
				}
			}
		})
	}
}
