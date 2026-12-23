package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"flint/internal/coverage"
	"flint/internal/devcontainer"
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
	// container has the profile at containerProfile; nil: it is at profile.
	container        *devcontainer.Container
	containerProfile string
	plan             testrun.Plan
	started          time.Time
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
	run := coverageRun{dir: dir, profile: profile, plan: plan}
	if err == nil {
		if run.container, err = c.app.containerFor(plan.Cwd); err == nil && run.container != nil {
			run.plan, run.containerProfile, err = testrun.PlanCoverage(req, containerTemp+"/"+filepath.Base(dir))
			if err == nil {
				err = run.makeProfile()
			}
		}
	}
	if err != nil {
		_ = dirs.Remove(dir)
		return "", err
	}
	c.mu.Lock()
	if c.runs == nil {
		c.runs = map[string]coverageRun{}
	}
	run.started = time.Now()
	c.runs[id] = run
	c.mu.Unlock()
	if err := c.app.startTestPlanIn(id, run.plan, testsInContainer, run.container); err != nil {
		c.Discard(id)
		return "", err
	}
	return plan.Title, nil
}

// makeProfile creates the profile's folder in the container.
func (r coverageRun) makeProfile() error {
	ctx, cancel := context.WithTimeout(context.Background(), containerCopyTimeout)
	defer cancel()
	return r.container.WriteFile(ctx, r.containerProfile, nil)
}

// fetch brings the profile from the container, which keeps nothing of it.
func (r coverageRun) fetch() error {
	if r.container == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), containerCopyTimeout)
	defer cancel()
	data, err := r.container.TakeFile(ctx, r.containerProfile, maxCoverProfile)
	if err != nil {
		return fmt.Errorf("read the coverage from the dev container: %w", err)
	}
	return os.WriteFile(r.profile, data, 0o600)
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
	if err := run.fetch(); err != nil {
		return CoverageSummary{}, err
	}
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
		_ = run.fetch() // removes it in the container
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
