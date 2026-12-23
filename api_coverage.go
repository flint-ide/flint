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
	"flint/internal/dap"
	"flint/internal/devcontainer"
	"flint/internal/feature"
	"flint/internal/git"
	"flint/internal/pathcmp"
	"flint/internal/runconfig"
	"flint/internal/shellenv"
	"flint/internal/testrun"
)

const (
	// maxCoverageChanges bounds the changed files Changed looks at.
	maxCoverageChanges = 5000
	// maxCoverageReports bounds the reports kept (their sources together stay
	// within coverage.MaxContents): a change can span a few projects.
	maxCoverageReports = 6
)

// CoverageAPI runs tests with coverage and answers which lines of a file they
// ran. It keeps the latest report of each project, in memory.
type CoverageAPI struct {
	app *App
	git *GitAPI

	mu   sync.Mutex
	runs map[string]coverageRun // started, not loaded or discarded yet
}

// coverageReports are the reports kept (App.coverage), for the editors and for
// the order of a task's changes.
type coverageReports struct {
	mu   sync.Mutex
	list []coverageReport // the latest first
}

type coverageRun struct {
	testrun.CoverageRun
	lang string
	dir  string
	// container has the report in containerDir; nil: it is in dir.
	container    *devcontainer.Container
	containerDir string
	started      time.Time
	// cleanup removes what a sandboxed run leaves; nil without a sandbox.
	cleanup func()
}

type coverageReport struct {
	*coverage.Report
	lang, root string
	// partial: only some of the project's tests ran.
	partial bool
}

// CoverageSummary is what the last run covered.
type CoverageSummary struct {
	Files      []coverage.File `json:"files"` // the least covered first
	Statements int             `json:"statements"`
	Covered    int             `json:"covered"`
}

// StartTests runs tests under id like RunAPI.StartTests (results stream as
// RunEvent.Tests), with their coverage in a temporary directory. Once the run
// exited the caller calls Load or Discard.
func (c *CoverageAPI) StartTests(id string, req testrun.Request) (string, error) {
	if len(req.Dirs) > 0 && !c.app.isTrusted(req.Dirs[0]) {
		return "", fmt.Errorf("Coverage is off in Restricted Mode, because it runs this folder's code. %s, then try again.", trustHint)
	}
	dirs := c.app.profiles.dirs
	dir, err := dirs.New()
	if err != nil {
		return "", err
	}
	shellenv.Wait() // PATH from the login shell, to find the runner
	run := coverageRun{lang: req.Lang, dir: dir}
	at, tools := dir, testrun.Tools{Python: c.app.pythonForTests}
	if len(req.Dirs) > 0 && !c.app.sandboxedWorktree(req.Dirs[0]) {
		run.container, err = c.app.containerFor(req.Dirs[0])
	}
	if run.container != nil {
		run.containerDir = containerTemp + "/" + filepath.Base(dir)
		at, tools = run.containerDir, containerTestTools(run.container)
	}
	if err == nil {
		run.CoverageRun, err = testrun.PlanCoverage(req, at, tools)
	}
	if err == nil && run.container != nil {
		err = run.makeDir()
	}
	if err != nil {
		_ = dirs.Remove(dir)
		return "", err
	}
	if c.app.sandboxedWorktree(run.Plan.Root) {
		if run.cleanup, err = c.app.confineTests(&run.Plan, dir); err != nil {
			_ = dirs.Remove(dir)
			return "", err
		}
	}
	run.started = time.Now()
	c.mu.Lock()
	if c.runs == nil {
		c.runs = map[string]coverageRun{}
	}
	c.runs[id] = run
	c.mu.Unlock()
	if err := c.app.startTestPlanIn(id, run.Plan, testsInContainer, run.container); err != nil {
		c.Discard(id)
		return "", err
	}
	return run.Plan.Title, nil
}

// makeDir creates the report's folder in the container, with an empty report.
func (r coverageRun) makeDir() error {
	ctx, cancel := context.WithTimeout(context.Background(), containerCopyTimeout)
	defer cancel()
	return r.container.WriteFile(ctx, r.containerDir+"/"+r.Report, nil)
}

// fetch brings the report from the container, which keeps nothing of it, with
// this computer's paths.
func (r coverageRun) fetch() error {
	if r.container == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), containerCopyTimeout)
	defer cancel()
	data, err := r.container.TakeFile(ctx, r.containerDir+"/"+r.Report, maxCoverProfile)
	if err != nil {
		return fmt.Errorf("read the coverage from the dev container: %w", err)
	}
	if len(data) == 0 {
		return nil // makeDir's: the run wrote none, which Load reports
	}
	return os.WriteFile(filepath.Join(r.dir, r.Report), []byte(r.container.ToHost(string(data))), 0o600)
}

// confineTests makes plan run in the sandbox script steps run in: the worktree
// holds what a confined agent wrote, which never runs with the user's rights
// (runTrusted). dir is where the coverage goes.
func (a *App) confineTests(plan *testrun.Plan, dir string) (cleanup func(), err error) {
	sb, err := a.stepSandbox(plan.Root, feature.Sandbox{Network: feature.NetworkLoopback, Writable: []string{realPath(dir)}})
	if err != nil {
		return nil, fmt.Errorf("the agent of this worktree worked in a sandbox, so its tests run in one too: %w", err)
	}
	launch, _, err := sb.confine(runconfig.Launch{Steps: plan.Steps, Cwd: plan.Cwd, Env: plan.Env})
	if err != nil {
		sb.cleanup()
		return nil, err
	}
	plan.Steps = launch.Steps
	return sb.cleanup, nil
}

// pythonForTests is the interpreter for the tests of the project in root: the
// one of Settings, else the closest virtualenv of the repository, else PATH's.
func (a *App) pythonForTests(root string) (string, error) {
	st, home := a.debugTools()
	if st.Python != "" {
		return dap.FindPython(root, st.Python, home)
	}
	for _, dir := range a.venvFolders(root) {
		if python, err := dap.FindPython(dir, "", home); err == nil && pathcmp.Within(dir, python) {
			return python, nil
		}
	}
	return dap.FindPython("", "", home)
}

// venvFolders are where root's virtualenv may be, the closest first: root and
// its parents within the repository. An agent task's worktree has none (it is
// git-ignored), so the same folders of its checkout follow; they are the only
// ones when the agent was confined, which could have written the worktree's.
func (a *App) venvFolders(root string) []string {
	top := cleanFolder(root)
	folders := []string{top}
	for !isRepository(top) {
		if filepath.Dir(top) == top {
			return folders[:1]
		}
		top = filepath.Dir(top)
		folders = append(folders, top)
	}
	store := a.taskStore()
	_, task, ok := store.Find(store.ByWorktree(top))
	if !ok {
		return folders
	}
	var checkout []string
	for _, f := range folders {
		if rel, ok := pathcmp.Rel(top, f); ok {
			checkout = append(checkout, filepath.Join(task.Checkout, rel))
		}
	}
	if a.sandboxedWorktree(top) {
		return checkout
	}
	return append(folders, checkout...)
}

// isRepository: dir is the top of a git checkout or worktree.
func isRepository(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// Changed returns the test runs that cover the changes in the work tree at dir
// since base ("": since HEAD), for StartTests. file is the changed file a diff
// shows, "" for all of them (testrun.CoverChanged).
func (c *CoverageAPI) Changed(dir, base, file string) ([]testrun.Request, error) {
	if base == "" {
		base = "HEAD"
	}
	return with(c.git, dir, gitTimeout, func(ctx context.Context, r *git.Repo) ([]testrun.Request, error) {
		files, err := r.ChangedPaths(ctx, base, maxCoverageChanges)
		if err != nil {
			return nil, err
		}
		front, _ := pathcmp.Rel(cleanFolder(r.Root), filepath.Join(cleanFolder(filepath.Dir(file)), filepath.Base(file)))
		return testrun.CoverChanged(r.Root, files, front)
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

// remove deletes the run's temporary directories.
func (c *CoverageAPI) remove(run coverageRun) {
	_ = c.app.profiles.dirs.Remove(run.dir)
	if run.cleanup != nil {
		run.cleanup()
	}
}

// Load reads the coverage run id wrote, which replaces the project's previous
// report, and removes its temporary directory.
func (c *CoverageAPI) Load(id string) (CoverageSummary, error) {
	run, ok := c.take(id)
	if !ok {
		return CoverageSummary{}, errors.New("this run has no coverage")
	}
	defer c.remove(run)
	if err := run.fetch(); err != nil {
		return CoverageSummary{}, err
	}
	report, err := run.Load(run.dir, run.started)
	if err != nil {
		return CoverageSummary{}, err
	}
	c.app.coverage.keep(coverageReport{Report: report, lang: run.lang, root: run.Plan.Root, partial: run.Partial})
	sum := CoverageSummary{Files: report.Files()}
	for _, f := range sum.Files {
		sum.Statements += f.Statements
		sum.Covered += f.Covered
	}
	return sum, nil
}

// keep puts r first and drops what it replaces and what no longer fits.
func (c *coverageReports) keep(r coverageReport) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept, size := []coverageReport{r}, r.Size()
	for _, old := range c.list {
		if old.lang == r.lang && old.root == r.root {
			continue
		}
		if size += old.Size(); size > coverage.MaxContents || len(kept) == maxCoverageReports {
			break
		}
		kept = append(kept, old)
	}
	c.list = kept
}

// Discard drops run id without reading it (it was stopped or did not start).
func (c *CoverageAPI) Discard(id string) {
	if run, ok := c.take(id); ok {
		_ = run.fetch() // removes it in the container
		c.remove(run)
	}
}

// of is the latest report with lines of path.
func (c *coverageReports) of(path string) (coverageReport, bool) {
	c.mu.Lock()
	reports := c.list
	c.mu.Unlock()
	for _, r := range reports {
		if r.Has(path) {
			return r, true
		}
	}
	return coverageReport{}, false
}

// Marks returns the coverage of path's lines in content, its current text.
// Lines changed since the tests ran have none.
func (c *CoverageAPI) Marks(path, content string) []coverage.Mark {
	if r, ok := c.app.coverage.of(path); ok {
		return r.Marks(path, content)
	}
	return []coverage.Mark{}
}

// Clear forgets the reports.
func (c *CoverageAPI) Clear() {
	c.app.coverage.mu.Lock()
	defer c.app.coverage.mu.Unlock()
	c.app.coverage.list = nil
}
