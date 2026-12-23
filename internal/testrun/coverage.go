package testrun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"flint/internal/pathcmp"
	"flint/internal/runconfig"
)

// PlanCoverage plans a Go test run that writes its coverage profile into dir
// and returns the profile's path. Each package is covered by its own tests,
// as `go test -cover` counts it.
func PlanCoverage(req Request, dir string) (Plan, string, error) {
	if req.Lang != LangGo {
		return Plan{}, "", errors.New("coverage is supported for Go tests")
	}
	if !filepath.IsAbs(dir) {
		return Plan{}, "", errors.New("coverage directory must be absolute")
	}
	plan, err := PlanRun(req)
	if err != nil {
		return Plan{}, "", err
	}
	profile := filepath.Join(dir, "cover.out")
	plan = plan.withGoFlags("-coverprofile", profile)
	plan.Title = "Coverage: " + plan.Title
	return plan, profile, nil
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

// ErrNoChangedPackages is returned when no changed file belongs to a Go package.
var ErrNoChangedPackages = errors.New("no Go package changed")

// ChangedPackages returns the directories of the Go packages that the changed
// files (slash-separated, relative to top) belong to: directories that still
// hold Go files and that the go command doesn't ignore. All must be in one
// module, because go test runs one module at a time.
func ChangedPackages(top string, files []string) ([]string, error) {
	var dirs []string
	module := ""
	for _, f := range files {
		if !strings.HasSuffix(f, ".go") || ignoredByGo(f) {
			continue
		}
		dir := filepath.Join(top, filepath.Dir(filepath.FromSlash(f)))
		if slices.Contains(dirs, dir) || !pathcmp.Within(top, dir) || !hasGoFiles(dir) {
			continue
		}
		m := findUp(dir, "go.mod")
		if m == "" {
			continue
		}
		if module != "" && m != module {
			return nil, fmt.Errorf("the changes are in several Go modules (%s and %s): run the tests of one package with coverage", module, m)
		}
		module = m
		dirs = append(dirs, dir)
	}
	if len(dirs) == 0 {
		return nil, ErrNoChangedPackages
	}
	slices.Sort(dirs)
	return dirs, nil
}

// ignoredByGo: ./... skips testdata, vendor and names starting with "." or "_".
func ignoredByGo(file string) bool {
	for part := range strings.SplitSeq(file, "/") {
		if part == "testdata" || part == "vendor" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") {
			return true
		}
	}
	return false
}

func hasGoFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return !e.IsDir() && strings.HasSuffix(e.Name(), ".go")
	})
}
