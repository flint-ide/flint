package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"flint/internal/coverage"
	"flint/internal/git"
	"flint/internal/testrun"
)

// maxCoverageChanges bounds the changed files ChangedPackages looks at.
const maxCoverageChanges = 5000

// CoverageAPI runs Go tests with coverage and answers which lines of a file
// they ran. It keeps the report of the latest run only, in memory.
type CoverageAPI struct {
	app *App
	git *GitAPI

	mu     sync.Mutex
	runs   map[string]coverageRun // started, not loaded or discarded yet
	report *coverage.Report
}

type coverageRun struct {
	dir, profile string
	plan         testrun.Plan
	started      time.Time
}

// CoverageSummary is what the last run covered.
type CoverageSummary struct {
	Files      []coverage.File `json:"files"` // the least covered first
	Statements int             `json:"statements"`
	Covered    int             `json:"covered"`
}

// StartTests runs Go tests under id like RunAPI.StartTests (results stream as
// RunEvent.Tests), with a coverage profile in a temporary directory. Once the
// run exited the caller calls Load or Discard.
func (c *CoverageAPI) StartTests(id string, req testrun.Request) (string, error) {
	dirs := c.app.profiles.dirs
	dir, err := dirs.New()
	if err != nil {
		return "", err
	}
	plan, profile, err := testrun.PlanCoverage(req, dir)
	if err != nil {
		_ = dirs.Remove(dir)
		return "", err
	}
	c.mu.Lock()
	if c.runs == nil {
		c.runs = map[string]coverageRun{}
	}
	c.runs[id] = coverageRun{dir: dir, profile: profile, plan: plan, started: time.Now()}
	c.mu.Unlock()
	if err := c.app.startTestPlan(id, plan); err != nil {
		c.Discard(id)
		return "", err
	}
	return plan.Title, nil
}

// ChangedPackages lists the directories of the Go packages with changes in
// the work tree at dir since base ("": since HEAD), for StartTests.
func (c *CoverageAPI) ChangedPackages(dir, base string) ([]string, error) {
	if base == "" {
		base = "HEAD"
	}
	return with(c.git, dir, gitTimeout, func(ctx context.Context, r *git.Repo) ([]string, error) {
		files, err := r.ChangedPaths(ctx, base, maxCoverageChanges)
		if err != nil {
			return nil, err
		}
		return testrun.ChangedPackages(r.Root, files)
	})
}

// take forgets run id.
func (c *CoverageAPI) take(id string) (coverageRun, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	run, ok := c.runs[id]
	delete(c.runs, id)
	return run, ok
}

// Load reads the coverage run id wrote, which replaces the previous report,
// and removes its temporary directory.
func (c *CoverageAPI) Load(id string) (CoverageSummary, error) {
	run, ok := c.take(id)
	if !ok {
		return CoverageSummary{}, errors.New("this run has no coverage")
	}
	defer func() { _ = c.app.profiles.dirs.Remove(run.dir) }()
	report, err := coverage.Load(run.profile, run.plan.Root, run.started, run.plan.PackageDir)
	if err != nil {
		return CoverageSummary{}, err
	}
	c.mu.Lock()
	c.report = report
	c.mu.Unlock()
	sum := CoverageSummary{Files: report.Files()}
	for _, f := range sum.Files {
		sum.Statements += f.Statements
		sum.Covered += f.Covered
	}
	return sum, nil
}

// Discard drops run id without reading it (it was stopped or did not start).
func (c *CoverageAPI) Discard(id string) {
	if run, ok := c.take(id); ok {
		_ = c.app.profiles.dirs.Remove(run.dir)
	}
}

// Marks returns the coverage of path's lines in content, its current text.
// Lines changed since the tests ran have none.
func (c *CoverageAPI) Marks(path, content string) []coverage.Mark {
	c.mu.Lock()
	report := c.report
	c.mu.Unlock()
	if report == nil {
		return []coverage.Mark{}
	}
	return report.Marks(path, content)
}

// Clear forgets the report.
func (c *CoverageAPI) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.report = nil
}
