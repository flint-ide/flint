//go:build integration

package testrun_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"flint/internal/coverage"
	"flint/internal/testrun"
)

const (
	covCartJS = `// prices
export function total(items) {
  if (items.length === 0) return 0
  return items.reduce((a, b) => a + b)
}

export function never() {
  return 'x'
}
`
	covCartPy = `"""Prices."""


def total(items):
    if not items:
        return 0
    return sum(items)


def never():
    # a comment
    return "x"
`
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for n, content := range files {
		path := filepath.Join(root, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func listFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.Contains(p, "node_modules") {
			out = append(out, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// cover runs req and returns the report; the project must be left as it was.
func cover(t *testing.T, root string, req testrun.Request, tools testrun.Tools) (*coverage.Report, map[string]testrun.Node, string) {
	t.Helper()
	before := listFiles(t, root)
	dir := t.TempDir()
	cov, err := testrun.PlanCoverage(req, dir, tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %s", cov.Plan.Title, cov.Plan.Steps[len(cov.Plan.Steps)-1].Label)
	started := time.Now().Add(time.Second) // the files were written just now
	nodes, console, res := run(t, cov.Plan)
	if res.Code != 1 {
		t.Errorf("code %d, want the failed test's 1\n%s", res.Code, console)
	}
	report, err := cov.Load(dir, started)
	if err != nil {
		t.Fatalf("%v\n%s", err, console)
	}
	if after := listFiles(t, root); !slices.Equal(after, before) {
		t.Errorf("the run changed the project: %v, was %v", after, before)
	}
	return report, nodes, console
}

func statuses(marks []coverage.Mark) map[int]coverage.Status {
	out := map[int]coverage.Status{}
	for _, m := range marks {
		out[m.Line] = m.Status
	}
	return out
}

func checkLines(t *testing.T, r *coverage.Report, root, file, content string, want map[int]coverage.Status) {
	t.Helper()
	got := statuses(r.Marks(filepath.Join(root, filepath.FromSlash(file)), content))
	for line, status := range want {
		if got[line] != status {
			t.Errorf("%s:%d is %q, want %q (all: %v)", file, line, got[line], status, got)
		}
	}
}

// TestRealJSCoverage covers with the jest and vitest of FLINT_JS_TOOLS, see
// TestRealJSTools.
func TestRealJSCoverage(t *testing.T) {
	dirs := filepath.SplitList(os.Getenv("FLINT_JS_TOOLS"))
	if len(dirs) == 0 {
		t.Skip("FLINT_JS_TOOLS is not set")
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			modules := filepath.Join(dir, "node_modules")
			privateCache(t)
			root := t.TempDir()
			cart, unused, other := covCartJS, "export const unused = () => 1\n", "export const other = () => {\n  return 2\n}\n"
			files := map[string]string{
				"package.json":     `{"type":"module","scripts":{"test":"vitest run --coverage.enabled=true"}}`,
				"vitest.config.js": "export default { test: { coverage: { thresholds: { lines: 100 }, reporter: ['html'], reportsDirectory: './report' } } }\n",
			}
			head := "import { describe, expect, it } from 'vitest'\n"
			if _, err := os.Stat(filepath.Join(modules, "jest")); err == nil {
				cjs := strings.NewReplacer("export function total", "exports.total = function", "export function never", "exports.never = function", "export const ", "exports.")
				cart, unused, other = cjs.Replace(cart), cjs.Replace(unused), cjs.Replace(other)
				files = map[string]string{
					"package.json": `{"scripts":{"test":"jest --coverage --coverageReporters=html"},"jest":{"coverageDirectory":"report","coverageThreshold":{"global":{"lines":100}}}}`,
				}
				head = ""
			}
			imports := func(names, file string) string {
				if head == "" {
					return "const { " + names + " } = require('" + file + "')\n"
				}
				return "import { " + names + " } from '" + file + "'\n"
			}
			files["src/cart.js"], files["src/un[used].js"], files["src/other.js"] = cart, unused, other
			files["src/cart.test.js"] = head + imports("total", "./cart.js") + "describe('cart', () => {\n  it('adds', () => { expect(total([1, 2])).toBe(3) })\n  it('breaks', () => { expect(total([1])).toBe(9) })\n})\n"
			files["src/other.test.js"] = head + imports("other", "./other.js") + "it('others', () => { expect(other()).toBe(2) })\n"
			write(t, root, files)
			if err := os.Symlink(modules, filepath.Join(root, "node_modules")); err != nil {
				t.Fatal(err)
			}

			reqs, err := testrun.CoverChanged(root, []string{"src/cart.js", "src/un[used].js", "package.json"}, "")
			if err != nil {
				t.Fatal(err)
			}
			report, nodes, console := cover(t, root, reqs[0], testrun.Tools{})
			if nodes["src/cart.test.js › cart · adds"].Status != testrun.Passed || nodes["src/cart.test.js › cart · breaks"].Status != testrun.Failed {
				t.Errorf("results: %+v\n%s", nodes, console)
			}
			if _, ran := nodes["src/other.test.js"]; ran {
				t.Error("a test that doesn't reach the changed files ran")
			}
			partial := map[int]coverage.Status{3: coverage.Partial, 4: coverage.Covered, 8: coverage.Uncovered}
			checkLines(t, report, root, "src/cart.js", cart, partial)
			checkLines(t, report, root, "src/un[used].js", unused, map[int]coverage.Status{1: coverage.Uncovered})

			// The whole package.
			report, _, console = cover(t, root, testrun.Request{Lang: testrun.LangJS, Dirs: []string{root}}, testrun.Tools{})
			checkLines(t, report, root, "src/cart.js", cart, partial)
			checkLines(t, report, root, "src/other.js", other, map[int]coverage.Status{2: coverage.Covered})
			if t.Failed() {
				t.Log(console)
			}

			// A change no test reaches is a result too.
			dir := t.TempDir()
			lone, err := testrun.PlanCoverage(testrun.Request{Lang: testrun.LangJS, Dirs: []string{root}, Related: []string{filepath.Join(root, "src/un[used].js")}}, dir, testrun.Tools{})
			if err != nil {
				t.Fatal(err)
			}
			_, console, res := run(t, lone.Plan)
			if report, err = lone.Load(dir, time.Now().Add(time.Second)); err != nil || res.Code != 0 {
				t.Fatalf("no related tests: code %d, %v\n%s", res.Code, err, console)
			}
			checkLines(t, report, root, "src/un[used].js", unused, map[int]coverage.Status{1: coverage.Uncovered})
		})
	}
}

// TestRealPytestCoverage covers with the interpreter in FLINT_PYTHON, which
// has pytest, pytest-cov and pytest-xdist:
//
//	FLINT_PYTHON=/tmp/py/bin/python go test -tags integration -run RealPytest ./internal/testrun
func TestRealPytestCoverage(t *testing.T) {
	python := os.Getenv("FLINT_PYTHON")
	if python == "" {
		t.Skip("FLINT_PYTHON is not set")
	}
	tools := testrun.Tools{Python: func(string) (string, error) { return python, nil }}
	privateCache(t)
	root := t.TempDir()
	write(t, root, map[string]string{
		"pyproject.toml":        "[tool.pytest.ini_options]\naddopts = \"--cov=src --cov-report=html -n 2\"\npythonpath = [\"src\"]\n[tool.coverage.run]\nbranch = true\nparallel = true\nomit = [\"src/shop/omitted.py\"]\n",
		"src/shop/__init__.py":  "",
		"src/shop/cart.py":      covCartPy,
		"src/shop/unused.py":    "X = 1\n",
		"src/shop/omitted.py":   "X = 1\n",
		"tests/test_cart.py":    "import pytest\nfrom shop.cart import total\n\n\nclass TestCart:\n    @pytest.mark.parametrize('n', [1, 2], ids=['a::b', 'c'])\n    def test_adds(self, n):\n        assert total([n, 2]) == n + 2\n\n    def test_breaks(self):\n        assert total([1]) == 9\n\n\n@pytest.mark.skip(reason='later')\ndef test_later():\n    pass\n",
		"tests/test_missing.py": "import nothing_like_it\n",
	})
	reqs, err := testrun.CoverChanged(root, []string{"src/shop/cart.py", "src/shop/unused.py", "src/shop/omitted.py"}, "")
	if err != nil {
		t.Fatal(err)
	}
	// The file that doesn't import stops pytest: first without it.
	broken := filepath.Join(root, "tests/test_missing.py")
	content, _ := os.ReadFile(broken)
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	report, nodes, console := cover(t, root, reqs[0], tools)
	cart := "tests/test_cart.py › TestCart"
	for id, status := range map[string]testrun.Status{
		"tests/test_cart.py": testrun.Failed, cart: testrun.Failed, cart + " · test_adds[a::b]": testrun.Passed, cart + " · test_adds[c]": testrun.Passed,
		cart + " · test_breaks": testrun.Failed, "tests/test_cart.py · test_later": testrun.Skipped,
	} {
		if nodes[id].Status != status {
			t.Errorf("%s: %+v, want %s", id, nodes[id], status)
		}
	}
	failed := nodes[cart+" · test_breaks"]
	if failed.Location == nil || failed.Location.Line != 11 || !strings.Contains(failed.Output, "assert 1 == 9") || failed.Test != "tests/test_cart.py::TestCart::test_breaks" {
		t.Errorf("failure: %+v", failed)
	}
	checkLines(t, report, root, "src/shop/cart.py", covCartPy, map[int]coverage.Status{4: coverage.Covered, 5: coverage.Partial, 6: coverage.Uncovered, 7: coverage.Covered, 12: coverage.Uncovered})
	checkLines(t, report, root, "src/shop/unused.py", "X = 1\n", map[int]coverage.Status{1: coverage.Uncovered})
	for _, f := range report.Files() {
		if base := filepath.Base(f.Path); base == "omitted.py" || base == "test_cart.py" {
			t.Errorf("%s is in the report", base)
		}
	}
	if t.Failed() {
		t.Log(console)
	}

	// What failed runs again, by its name in the results.
	plan, err := testrun.PlanPytest(testrun.Request{Lang: testrun.LangPy, Dirs: []string{root}, Tests: []string{failed.Test, "tests/test_cart.py::TestCart::test_adds[a::b]"}}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if again, console, _ := run(t, plan); len(again) != 4 || again[failed.ID].Status != testrun.Failed {
		t.Errorf("rerun: %+v\n%s", again, console)
	}

	write(t, root, map[string]string{"tests/test_missing.py": string(content)})
	plan, err = testrun.PlanPytest(testrun.Request{Lang: testrun.LangPy, Dirs: []string{root}}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if nodes, console, _ := run(t, plan); nodes["tests/test_missing.py"].Status != testrun.Failed || !strings.Contains(nodes["tests/test_missing.py"].Output, "nothing_like_it") {
		t.Errorf("a file that doesn't import: %+v\n%s", nodes, console)
	}
}
