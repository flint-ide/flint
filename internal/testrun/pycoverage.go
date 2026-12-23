package testrun

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"flint/internal/proctree"
	"flint/internal/runconfig"
)

// pyCoverage covers Python with coverage.py around the project's own pytest,
// both run by the project's interpreter.
type pyCoverage struct{}

// pyProjectFiles mark the folder pytest runs in.
var pyProjectFiles = []string{"pyproject.toml", "pytest.ini", "pytest.toml", "setup.cfg", "setup.py", "tox.ini"}

// pyRoot is the project folder of dir: the closest one with a project file,
// within its repository; without any, the repository itself, else dir.
func pyRoot(dir string) string {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		for _, name := range pyProjectFiles {
			if existingPath(filepath.Join(d, name)) != "" {
				return d
			}
		}
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if filepath.Dir(d) == d {
			return filepath.Clean(dir)
		}
	}
}

// project: scripts of a repository without tests in Python don't make it one.
func (pyCoverage) project(file string) string {
	if _, err := os.Stat(file); err != nil {
		return ""
	}
	root := pyRoot(filepath.Dir(file))
	for _, name := range pyProjectFiles {
		if data, err := os.ReadFile(filepath.Join(root, name)); err == nil && strings.Contains(string(data), "pytest") {
			return root
		}
	}
	for _, pattern := range []string{"conftest.py", "test_*.py", "*_test.py", "tests/*.py", "test/*.py"} {
		if found, _ := filepath.Glob(filepath.Join(root, pattern)); len(found) > 0 {
			return root
		}
	}
	return ""
}

func (pyCoverage) changed(project string, files []string) Request {
	return Request{Lang: LangPy, Dirs: []string{project}, Related: files}
}

func (pyCoverage) plan(req Request, dir string, tools Tools) (CoverageRun, error) {
	plan, err := planPytest(req, dir, tools)
	if err != nil {
		return CoverageRun{}, err
	}
	// Coverage.py measures test files like any other; the others leave them out.
	return CoverageRun{Plan: plan, Partial: req.File != "" || len(req.Tests) > 0, Report: lcovReport, Load: lcovOf(plan, nil, isPyTest)}, nil
}

func isPyTest(path string) bool {
	name := filepath.Base(path)
	return name == "conftest.py" || strings.HasPrefix(name, "test_") && strings.HasSuffix(name, ".py") || strings.HasSuffix(name, "_test.py")
}

// PlanPytest plans a pytest run without coverage, for a rerun of what failed
// in one with it.
func PlanPytest(req Request, tools Tools) (Plan, error) { return planPytest(req, "", tools) }

// pyRun tells py/pytest_run.py what to run (FLINT_TEST_RUN).
type pyRun struct {
	// Args are the tests to run, none for all.
	Args []string `json:"args"`
	// Coverage is the directory lcov.info goes to, "" for a run without.
	Coverage string `json:"coverage"`
	// Changed files count as not run when no test imported them.
	Changed []string `json:"changed"`
	// Elsewhere is the exit code when one of Changed was imported from
	// another checkout, 0 not to look.
	Elsewhere int `json:"elsewhere,omitempty"`
}

func planPytest(req Request, dir string, tools Tools) (Plan, error) {
	if len(req.Dirs) == 0 || !filepath.IsAbs(req.Dirs[0]) {
		return Plan{}, errors.New("no test directory given")
	}
	if err := req.checkPaths(); err != nil {
		return Plan{}, err
	}
	root := cmp.Or(req.root, pyRoot(req.Dirs[0]))
	if tools.Python == nil {
		return Plan{}, errors.New("no Python interpreter given")
	}
	python, err := tools.Python(root)
	if err != nil {
		return Plan{}, err
	}
	if err := checkPytest(tools, python, root, dir != ""); err != nil {
		return Plan{}, err
	}
	run := pyRun{Args: []string{}, Coverage: dir, Changed: realPaths(req.Related)}
	if req.root != "" {
		run.Elsewhere = PyElsewhere
	}
	title, label := "all tests of "+filepath.Base(root), []string{"pytest"}
	switch {
	case len(req.Tests) > 0:
		for _, t := range req.Tests {
			// Names come from the results: relative to root, and never an option.
			run.Args = append(run.Args, root+string(filepath.Separator)+t)
			label = append(label, runconfig.Quote(t))
		}
		title = fmt.Sprintf("%d tests", len(req.Tests))
		if len(req.Tests) == 1 {
			title = req.Tests[0]
		}
	case req.File != "":
		run.Args = append(run.Args, req.File)
		title = filepath.Base(req.File)
		label = append(label, runconfig.Quote(title))
	}
	if dir != "" {
		label = slices.Concat([]string{"coverage", "run", "-m"}, label)
	}
	spec, err := json.Marshal(run)
	if err != nil {
		return Plan{}, err
	}
	helpers, err := programDir()
	if err != nil {
		return Plan{}, err
	}
	step := runconfig.NewCommand(python, filepath.Join(helpers, "pytest_run.py"))
	step.Label = strings.Join(label, " ")
	step.Env = []string{"FLINT_TEST_RUN=" + string(spec)}
	return Plan{Title: title, Steps: []runconfig.Command{step}, Cwd: root, Root: root, Format: FormatPytest}, nil
}

// pytestCheck prints what the interpreter lacks. Names in the project's own
// folder don't count: jest calls its reports "coverage".
const pytestCheck = `
import sys
sys.path = [p for p in sys.path if p]
def lacks(name, least=()):
    try:
        return getattr(__import__(name), "version_info", least)[:len(least)] < least
    except ImportError:
        return True
print(",".join(n for n, v in (("pytest", ()), ("coverage", (6, 3))) if lacks(n, v)))
`

const pytestCheckTime = 20 * time.Second

// checkPytest says exactly what to install when the interpreter lacks pytest
// or (for coverage) coverage.py. Flint never installs it.
func checkPytest(tools Tools, python, root string, cover bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), pytestCheckTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-c", pytestCheck)
	cmd.Dir = root
	if tools.Command != nil {
		cmd = tools.Command(ctx, root, python, "-c", pytestCheck)
	}
	proctree.NoWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%s could not be asked for pytest: %w", python, err)
	}
	var missing, packages []string
	for name := range strings.SplitSeq(strings.TrimSpace(string(out)), ",") {
		switch {
		case name == "pytest":
			missing, packages = append(missing, name), append(packages, name)
		case name == "coverage" && cover:
			missing, packages = append(missing, "coverage.py 6.3 or later"), append(packages, "'coverage>=6.3'")
		}
	}
	if len(missing) == 0 {
		return nil
	}
	install := runconfig.Quote(python) + " -m pip install"
	switch {
	case existingPath(filepath.Join(root, "uv.lock")) != "":
		install = "uv add --dev"
	case existingPath(filepath.Join(root, "poetry.lock")) != "":
		install = "poetry add --group dev"
	}
	what := "Running Python tests"
	if cover {
		what = "Python coverage"
	}
	return fmt.Errorf("%s needs %s, which %s doesn't have. Run `%s %s` in %s, or choose the project's interpreter in Settings ▸ Debugger, then try again",
		what, strings.Join(missing, " and "), python, install, strings.Join(packages, " "), filepath.Base(root))
}

// newPytestParser reads the results of py/pytest_run.py, which writes the same
// lines as the reporters of jest and vitest. Its test names are pytest's own:
// "tests/test_cart.py::TestCart::test_adds".
func newPytestParser(dir string) *JSParser {
	p := NewJSParser(dir, "")
	p.nodeID = true
	return p
}
