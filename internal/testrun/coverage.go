package testrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"flint/internal/coverage"
	"flint/internal/pathcmp"
	"flint/internal/runconfig"
)

// CoverageRun is a planned test run that writes its coverage into the
// directory it was planned with.
type CoverageRun struct {
	Plan Plan
	// Report is the file in that directory the run writes.
	Report string
	// Load reads it from dir, which is another one when the run's was in a
	// container; started is when the run began.
	Load func(dir string, started time.Time) (*coverage.Report, error)
	// Partial: the run was limited to some tests of a project, so a line it
	// did not run may have a test all the same.
	Partial bool
}

// Tools finds the programs a run needs that PATH alone doesn't tell.
type Tools struct {
	// Python finds the interpreter for the project in root.
	Python func(root string) (string, error)
	// Command runs a program in root where the tests will run, when that is
	// not this computer (nil).
	Command func(ctx context.Context, root, program string, args ...string) *exec.Cmd
}

// coverer is what coverage needs from a language. Everything after the run
// (the lines, the editor, the diffs) is the same for all of them.
type coverer interface {
	name() string
	// project is the folder whose tests run as one for a source file of the
	// language, "" when Flint knows no tests for it.
	project(file string) string
	// changed asks for the tests that matter to files, all of one project.
	changed(project string, files []string) Request
	// plan is the request's test run, writing its coverage into dir.
	plan(req Request, dir string, tools Tools) (CoverageRun, error)
}

var coverers = map[string]coverer{LangGo: goCoverage{}, LangJS: jsCoverage{}, LangPy: pyCoverage{}}

// PlanCoverage plans a test run that writes its coverage into dir.
func PlanCoverage(req Request, dir string, tools Tools) (CoverageRun, error) {
	c, ok := coverers[req.Lang]
	if !ok {
		return CoverageRun{}, errors.New("coverage is supported for Go, jest, vitest and pytest")
	}
	if !filepath.IsAbs(dir) {
		return CoverageRun{}, errors.New("coverage directory must be absolute")
	}
	run, err := c.plan(req, dir, tools)
	if err != nil {
		return CoverageRun{}, err
	}
	run.Plan.Title = "Coverage: " + run.Plan.Title
	return run, nil
}

// SourceLang is the language of a source file coverage is known for: LangGo,
// LangJS, LangPy or "" (mirrored by coverageLang in the frontend).
func SourceLang(path string) string {
	switch filepath.Ext(path) {
	case ".go":
		return LangGo
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return LangJS
	case ".py":
		return LangPy
	}
	return ""
}

// ErrNothingToCover is returned when no changed file has tests Flint can run
// with coverage.
var ErrNothingToCover = errors.New("no changed file has tests Flint can run with coverage (Go, jest, vitest or pytest)")

// CoverChanged returns the test run that covers the changed files
// (slash-separated, relative to top). A run covers one project (a Go module, a
// package.json, a Python project): that of front, the changed file someone
// looks at, or with front "" the only one with changes.
func CoverChanged(top string, files []string, front string) (Request, error) {
	type key struct{ lang, project string }
	abs := func(file string) string { return filepath.Join(top, filepath.FromSlash(file)) }
	keyOf := func(file string) key {
		lang := SourceLang(file)
		if lang == "" || !pathcmp.Within(top, abs(file)) || outsideProject(file) {
			return key{}
		}
		return key{lang, coverers[lang].project(abs(file))}
	}
	byProject := map[key][]string{}
	var order []key
	for _, f := range files {
		k := keyOf(f)
		if k.project == "" {
			continue
		}
		if byProject[k] == nil {
			order = append(order, k)
		}
		byProject[k] = append(byProject[k], abs(f))
	}
	pick := keyOf(front)
	switch {
	case pick.lang != "" && pick.project == "":
		// Planning it says what is missing.
		return coverers[pick.lang].changed(filepath.Dir(abs(front)), []string{abs(front)}), nil
	case byProject[pick] != nil:
	case len(order) == 0:
		return Request{}, ErrNothingToCover
	case len(order) > 1:
		name := func(k key) string {
			rel, _ := filepath.Rel(top, k.project)
			return coverers[k.lang].name() + " in " + filepath.Join(filepath.Base(top), rel)
		}
		return Request{}, fmt.Errorf("the changes are in several projects (%s, %s): open the diff of a file and run its coverage", name(order[0]), name(order[1]))
	default:
		pick = order[0]
	}
	return coverers[pick.lang].changed(pick.project, byProject[pick]), nil
}

// outsideProject: files that are not the project's own code. ./... also skips
// names starting with "_", which are ordinary ones in JavaScript and Python.
func outsideProject(file string) bool {
	for part := range strings.SplitSeq(file, "/") {
		if part == "testdata" || part == "vendor" || part == "node_modules" || strings.HasPrefix(part, ".") ||
			strings.HasPrefix(part, "_") && strings.HasSuffix(file, ".go") {
			return true
		}
	}
	return false
}

// goCoverage covers Go with `go test -coverprofile`: each package by its own
// tests, as `go test -cover` counts it.
type goCoverage struct{}

func (goCoverage) name() string { return "Go" }

func (goCoverage) project(file string) string {
	if dir := filepath.Dir(file); strings.HasSuffix(file, ".go") && hasGoFiles(dir) {
		return findUp(dir, "go.mod")
	}
	return ""
}

func (goCoverage) changed(_ string, files []string) Request {
	var dirs []string
	for _, f := range files {
		if dir := filepath.Dir(f); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	slices.Sort(dirs)
	return Request{Lang: LangGo, Dirs: dirs}
}

func (goCoverage) plan(req Request, dir string, _ Tools) (CoverageRun, error) {
	plan, err := PlanRun(req)
	if err != nil {
		return CoverageRun{}, err
	}
	const report = "cover.out"
	plan = plan.withGoFlags("-coverprofile", filepath.Join(dir, report))
	return CoverageRun{Plan: plan, Partial: req.File != "" || len(req.Tests) > 0, Report: report, Load: func(dir string, started time.Time) (*coverage.Report, error) {
		return coverage.LoadGo(filepath.Join(dir, report), plan.Root, started, plan.PackageDir)
	}}, nil
}

// withGoFlags adds flags to a `go test -json` plan.
func (p Plan) withGoFlags(flags ...string) Plan {
	step := p.Steps[0]
	at := slices.Index(step.Args, "-json") + 1 // planGo always passes "test", "-json"
	p.Steps = []runconfig.Command{runconfig.NewCommand(step.Program, slices.Concat(step.Args[:at], flags, step.Args[at:])...)}
	return p
}

// PackageDir maps an import path of the plan's module to its directory (""
// for other modules).
func (p Plan) PackageDir(importPath string) string {
	if importPath == p.module {
		return p.Root
	}
	if rel, ok := strings.CutPrefix(importPath, p.module+"/"); ok {
		return filepath.Join(p.Root, filepath.FromSlash(rel))
	}
	return ""
}

func hasGoFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return !e.IsDir() && strings.HasSuffix(e.Name(), ".go")
	})
}

// lcovReport is the file the runs of the other languages write.
const lcovReport = "lcov.info"

// lcovOf loads the lcovReport of a run.
func lcovOf(plan Plan, only []string, skip func(string) bool) func(string, time.Time) (*coverage.Report, error) {
	return func(dir string, started time.Time) (*coverage.Report, error) {
		return coverage.LoadLCOV(filepath.Join(dir, lcovReport), started, coverage.LCOV{Dir: plan.Cwd, Root: plan.Root, Only: only, Skip: skip})
	}
}
