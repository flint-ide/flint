package testrun

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"flint/internal/runconfig"
)

// jsCoverage covers JavaScript and TypeScript with the coverage of the
// project's own jest or vitest, written as LCOV.
type jsCoverage struct{}

func (jsCoverage) name() string { return "JavaScript" }

func (jsCoverage) project(file string) string {
	pkgDir := findUp(filepath.Dir(file), "package.json")
	if _, err := os.Stat(file); err != nil || pkgDir == "" || strings.HasSuffix(file, ".d.ts") {
		return ""
	}
	if t, ok := findJSTool(pkgDir, file); ok {
		return t.cwd
	}
	return ""
}

func (jsCoverage) changed(project string, files []string) Request {
	return Request{Lang: LangJS, Dirs: []string{project}, Related: files}
}

func (jsCoverage) plan(req Request, dir string, _ Tools) (CoverageRun, error) {
	if len(req.Dirs) == 0 {
		return CoverageRun{}, fmt.Errorf("no test directory given")
	}
	if err := req.checkPaths(); err != nil {
		return CoverageRun{}, err
	}
	base, pkg, err := jsBase(req)
	if err != nil {
		return CoverageRun{}, err
	}
	first := ""
	if files := append(req.files(), req.Related...); len(files) > 0 {
		first = files[0]
	}
	tool, ok := findJSTool(base.Root, first)
	if !ok {
		return CoverageRun{}, pkg.noCoverage(base.Root)
	}
	run := jsRun{Report: true, Coverage: dir}
	if tool.name == "vitest" {
		if run.Provider, err = tool.coverageProvider(); err != nil {
			return CoverageRun{}, err
		}
	}
	plan, ok, err := tool.plan(base, req, run)
	if err != nil {
		return CoverageRun{}, err
	}
	if !ok {
		return CoverageRun{}, fmt.Errorf("the test script of %s goes on after %s, so Flint can't run all of it with coverage: run the coverage of a file or a diff", filepath.Base(base.Root), tool.name)
	}
	return CoverageRun{Plan: plan, Partial: len(req.files()) > 0 || len(req.Tests) > 0, Report: lcovReport, Load: lcovOf(plan, req.Related, nil)}, nil
}

// noCoverage says why the tests of the package at dir can't run with coverage.
func (p packageJSON) noCoverage(dir string) error {
	name := filepath.Base(dir)
	if tool := p.dependency(); tool != "" {
		if findUp(dir, filepath.Join("node_modules", tool, "package.json")) == "" {
			return fmt.Errorf("%s isn't installed in %s: run `%s install` there, then try again", tool, name, runconfig.PackageManager(dir))
		}
		want := jsToolVersions[tool]
		return fmt.Errorf("coverage needs %s %d.%d or later and a test script Flint can read; %s has %q", tool, want[0], want[1], name, p.testScript())
	}
	if script := p.testScript(); script != "" {
		return fmt.Errorf("coverage of JavaScript needs jest or vitest; the tests of %s run with %q", name, script)
	}
	return fmt.Errorf("coverage of JavaScript needs jest or vitest, and %s has neither", name)
}

// coverageProvider looks for the package vitest measures coverage with: "" for
// its default (V8), "istanbul" when only that one is installed. Flint never
// installs one.
func (t jsTool) coverageProvider() (string, error) {
	installed := func(name string) bool {
		rel := filepath.Join("node_modules", "@vitest", "coverage-"+name, "package.json")
		return findUp(t.cwd, rel) != "" || findUp(filepath.Dir(t.dir), rel) != ""
	}
	switch {
	case installed("v8"):
		return "", nil
	case installed("istanbul"):
		return "istanbul", nil
	}
	var meta struct {
		Version string `json:"version"`
	}
	if data, err := os.ReadFile(filepath.Join(t.dir, "package.json")); err != nil || json.Unmarshal(data, &meta) != nil {
		return "", fmt.Errorf("coverage with vitest needs @vitest/coverage-v8, which isn't installed")
	}
	add := map[string]string{"npm": "npm install --save-dev", "pnpm": "pnpm add --save-dev", "yarn": "yarn add --dev", "bun": "bun add --dev"}
	at := findUp(t.cwd, "node_modules")
	return "", fmt.Errorf("coverage with vitest needs @vitest/coverage-v8, which isn't installed. Run `%s @vitest/coverage-v8@%s` in %s, then try again", add[runconfig.PackageManager(at)], meta.Version, filepath.Base(t.cwd))
}
