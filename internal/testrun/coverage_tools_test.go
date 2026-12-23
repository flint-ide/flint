package testrun_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"flint/internal/coverage"
	"flint/internal/testrun"
)

func coverRun(t *testing.T, req testrun.Request, dir string) testrun.CoverageRun {
	t.Helper()
	req.Lang = testrun.LangJS
	cov, err := testrun.PlanCoverage(req, dir, testrun.Tools{})
	if err != nil {
		t.Fatal(err)
	}
	return cov
}

func TestJestCoverageArguments(t *testing.T) {
	root := jsToolProject(t, "jest --ci --coverage --coverageDirectory out --coverageReporters=html", map[string]string{"src/a.js": "\nmodule.exports = 1\n"})
	dir, file := t.TempDir(), filepath.Join(root, "src", "a.js")
	common := `ARGS ["--ci","--reporters=default","--reporters=~/jest-reporter.cjs","--testLocationInResults","--coverage",` + quoteJSON("--coverageDirectory="+dir) +
		`,"--coverageReporters=lcovonly","--coverageThreshold={}"`
	cov := coverRun(t, testrun.Request{Dirs: []string{root}, Related: []string{file}}, dir)
	if _, console, _ := run(t, cov.Plan); !strings.Contains(console, common+`,"--passWithNoTests","--findRelatedTests",`+quoteJSON(file)+`]`) {
		t.Errorf("related tests:\n%s", console)
	}
	if cov.Plan.Title != "Coverage: tests related to a.js" || cov.Partial || !strings.HasPrefix(cov.Plan.Steps[0].Label, "jest --ci --coverage --findRelatedTests src/a.js") {
		t.Errorf("title %q, label %q, partial %v", cov.Plan.Title, cov.Plan.Steps[0].Label, cov.Partial)
	}
	cov = coverRun(t, testrun.Request{Dirs: []string{root}, File: filepath.Join(root, "a.test.js"), Tests: []string{"cart adds"}}, dir)
	if _, console, _ := run(t, cov.Plan); !strings.Contains(console, `"--coverageThreshold={}","--runTestsByPath",`) || strings.Contains(console, "--coverage=false") {
		t.Errorf("one test:\n%s", console)
	}
	if !cov.Partial {
		t.Error("a run of one test counts as all of them")
	}
}

func TestVitestCoverageOptions(t *testing.T) {
	provider := map[string]string{"node_modules/@vitest/coverage-istanbul/package.json": "{}", "src/a.js": ""}
	root := jsToolProject(t, "vitest --coverage", provider)
	dir := t.TempDir()
	cov := coverRun(t, testrun.Request{Dirs: []string{root}, Related: []string{filepath.Join(root, "src", "a.js")}}, dir)
	_, console, _ := run(t, cov.Plan)
	if !strings.Contains(console, `"filter":[],`) || !strings.Contains(console, `"reportsDirectory":`+quoteJSON(dir)+`,"clean":false,"reportOnFailure":true}`) {
		t.Errorf("options:\n%s", console)
	}

	// The provider is the project's to install: Flint says how.
	if err := os.RemoveAll(filepath.Join(root, "node_modules", "@vitest")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := testrun.PlanCoverage(testrun.Request{Lang: testrun.LangJS, Dirs: []string{root}}, dir, testrun.Tools{})
	if err == nil || !strings.Contains(err.Error(), "`pnpm add --save-dev @vitest/coverage-v8@3.0.0`") {
		t.Errorf("no provider: %v", err)
	}
}

func TestCoverageOfOtherPackages(t *testing.T) {
	privateCache(t)
	for name, c := range map[string]struct{ pkg, want string }{
		"node --test":      {`{"scripts":{"test":"node --test"}}`, "needs jest or vitest"},
		"no tests":         {`{}`, "has neither"},
		"not installed":    {`{"devDependencies":{"jest":"30"}}`, "`npm install`"},
		"no package":       {"", "no package.json"},
		"not an extension": {`[]`, "package.json"},
	} {
		root := t.TempDir()
		if c.pkg != "" {
			if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(c.pkg), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		_, err := testrun.PlanCoverage(testrun.Request{Lang: testrun.LangJS, Dirs: []string{root}}, t.TempDir(), testrun.Tools{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// fakePython stands in for the project's interpreter: asked for its modules it
// says what is missing, else it plays pytest_run.py.
func fakePython(t *testing.T, missing, plays string) testrun.Tools {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	bin := filepath.Join(t.TempDir(), "python")
	script := "#!/bin/sh\nif [ \"$1\" = -c ]; then echo '" + missing + "'; exit; fi\necho \"RUN $FLINT_TEST_RUN\"\n" + plays
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return testrun.Tools{Python: func(string) (string, error) { return bin, nil }}
}

func TestPytestCoverage(t *testing.T) {
	privateCache(t)
	root, dir := t.TempDir(), t.TempDir()
	file := filepath.Join(root, "shop.py")
	if err := os.WriteFile(file, []byte("def a():\n    return 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pytest.ini"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	plays := `printf 'tests/test_a.py \036{"kind":"file","file":"%s/tests/test_a.py"}\n' "$PWD"
printf '\036{"kind":"case","file":"%s/tests/test_a.py","path":["TestA","test_b[a::b]"],"status":"failed","error":"boom"}\n' "$PWD"
printf '\036{"kind":"done","file":"%s/tests/test_a.py","status":"failed"}\n' "$PWD"
printf 'SF:shop.py\nDA:1,1\nDA:2,0\nend_of_record\nSF:tests/test_a.py\nDA:1,1\nend_of_record\n' > '` + dir + `/lcov.info'
exit 1
`
	req := testrun.Request{Lang: testrun.LangPy, Dirs: []string{root}, Related: []string{file}}
	cov, err := testrun.PlanCoverage(req, dir, fakePython(t, "", plays))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Coverage: all tests of " + filepath.Base(root); cov.Plan.Title != want || cov.Partial {
		t.Errorf("title = %q, want %q; partial %v", cov.Plan.Title, want, cov.Partial)
	}
	nodes, console, _ := run(t, cov.Plan)
	if !strings.Contains(console, `RUN {"args":[],"coverage":`+quoteJSON(dir)+`,"changed":[`) {
		t.Errorf("console:\n%s", console)
	}
	failed := nodes["tests/test_a.py › TestA · test_b[a::b]"]
	if failed.Status != testrun.Failed || failed.Test != "tests/test_a.py::TestA::test_b[a::b]" || failed.Output != "boom" {
		t.Errorf("results: %+v", nodes)
	}
	report, err := cov.Load(dir, time.Now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if files := report.Files(); len(files) != 1 || files[0] != (coverage.File{Path: file, Statements: 2, Covered: 1}) {
		t.Errorf("files = %+v", files)
	}

	// Names of results select a rerun, and can't become options.
	plan, err := testrun.PlanPytest(testrun.Request{Lang: testrun.LangPy, Dirs: []string{root}, Tests: []string{"-x", failed.Test}}, fakePython(t, "coverage", ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, console, _ := run(t, plan); !strings.Contains(console, `"args":[`+quoteJSON(root+"/-x")+`,`+quoteJSON(root+"/"+failed.Test)+`],"coverage":""`) {
		t.Errorf("rerun:\n%s", console)
	}
}

func TestPytestSaysWhatToInstall(t *testing.T) {
	root := t.TempDir()
	req := testrun.Request{Lang: testrun.LangPy, Dirs: []string{root}}
	for _, c := range []struct{ missing, lock, want string }{
		{"pytest,coverage", "", "/python -m pip install pytest 'coverage>=6.3'`"},
		{"coverage", "poetry.lock", "`poetry add --group dev 'coverage>=6.3'`"},
		{"coverage", "uv.lock", "`uv add --dev 'coverage>=6.3'`"},
	} {
		if c.lock != "" {
			if err := os.WriteFile(filepath.Join(root, c.lock), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(root, "setup.py"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := testrun.PlanCoverage(req, t.TempDir(), fakePython(t, c.missing, "")); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s missing: %v, want %s", c.missing, err, c.want)
		}
	}
}
