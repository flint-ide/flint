package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"flint/internal/agenttask"
	"flint/internal/cli"
	"flint/internal/git"
	"flint/internal/risk"
	"flint/internal/runner"
	"flint/internal/testrun"
)

// eventCoverageLoaded: a run the command line started wrote its coverage (a
// CoverageSummary).
const eventCoverageLoaded = "coverage:loaded"

// ReviewOrder lists the files a task changed (those Changes lists) by where a
// person is needed, with the reason for each (internal/risk). It reads their
// texts, so it is asked only for a task whose changes are shown, and ends with
// ctx.
func (t *TaskAPI) ReviewOrder(ctx context.Context, id string) ([]risk.File, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return nil, err
	}
	return with(t.git, task.Worktree, gitTimeout, func(run context.Context, r *git.Repo) ([]risk.File, error) {
		run, cancel := context.WithCancel(run)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		st, err := r.DiffStat(run, task.Base, taskChangesLimit)
		if err != nil {
			return nil, err
		}
		texts, err := r.ChangeTexts(run, st.MergeBase, st.Files)
		if err != nil {
			return nil, err
		}
		return t.app.riskOrder(run, task, st.Files, texts)
	})
}

// riskOrder assesses files of task, whose texts were read.
func (a *App) riskOrder(ctx context.Context, task agenttask.Task, files []git.FileStat, texts map[string]git.ChangeText) ([]risk.File, error) {
	changes := make([]risk.Change, len(files))
	for i, f := range files {
		x, ok := texts[f.Path]
		if !ok {
			x.Unread = "changed while Flint read it"
		}
		c := risk.Change{
			Path: f.Path, OrigPath: f.OrigPath, New: x.New, Deleted: x.Deleted, ModeChanged: x.ModeChanged,
			Before: x.Before, After: x.After, Unread: x.Unread,
		}
		a.coverChange(&c, filepath.Join(task.Worktree, filepath.FromSlash(f.Path)))
		changes[i] = c
	}
	return risk.Order(ctx, changes, a.currentSettings().AgentTasks.SensitivePaths)
}

// coverChange adds what the tests ran of the file at path. Only a run on
// exactly this text counts.
func (a *App) coverChange(c *risk.Change, path string) {
	if c.Deleted || testrun.SourceLang(path) == "" || risk.IsTest(c.Path) {
		c.Tests = risk.TestsNone
		return
	}
	c.Tests = risk.TestsUnknown
	report, ok := a.coverage.of(path)
	if !ok || c.Unread != "" {
		return
	}
	marks, exact := report.Exact(path, c.After)
	if !exact { // a commit's text, which git may write with CRLF into the work tree
		marks, exact = report.Exact(path, strings.ReplaceAll(c.After, "\n", "\r\n"))
	}
	if !exact {
		return
	}
	if c.Marks, c.Tests = marks, risk.TestsMeasured; report.partial {
		c.Tests = risk.TestsPartial
	}
}

// cliCoverage runs what the panel's button for unmeasured files runs, in the
// same Tests tab, and waits for it. When the client goes away the run is
// stopped.
func (t *TaskAPI) cliCoverage(ctx context.Context, c *cli.Call) (cli.Result, error) {
	task, err := t.liveTask(c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	api := &CoverageAPI{app: t.app, git: t.git}
	reqs, err := api.Changed(task.Worktree, task.Base, "")
	if err != nil {
		return cli.Result{}, err
	}
	out := coverageResult{Runs: []coverageRunResult{}}
	for _, req := range reqs {
		run, err := api.runAdopted(ctx, task.Worktree, req)
		if err != nil {
			return cli.Result{}, err
		}
		out.Runs = append(out.Runs, run)
	}
	order, err := t.ReviewOrder(ctx, task.ID)
	if err != nil {
		return cli.Result{}, err
	}
	for _, f := range order {
		out.Lines += f.Tests.Lines
		out.Ran += f.Tests.Ran
		if f.Tests.State == risk.TestsUnknown {
			out.Unknown++
		}
	}
	text := fmt.Sprintf("%d of %d changed lines tested", out.Ran, out.Lines)
	if out.Unknown > 0 {
		text += fmt.Sprintf(", %d file(s) not measured", out.Unknown)
	}
	for _, run := range out.Runs {
		if run.Code != 0 {
			text += fmt.Sprintf("\n%s: some tests failed (exit code %d)", run.Title, run.Code)
		}
	}
	return cli.Result{Text: text, JSON: out}, nil
}

// runAdopted runs req with coverage in a Tests tab the UI adopts, waits for its
// end and loads the report.
func (c *CoverageAPI) runAdopted(ctx context.Context, root string, req testrun.Request) (coverageRunResult, error) {
	a, id := c.app, "cli-"+randomID()
	ended := a.runEvents.await(id)
	a.emit(eventRunAdopt, RunAdopt{ID: id, Kind: "tests", Title: "Coverage", Root: root, Request: &req, Coverage: true})
	title, err := c.StartTests(id, req)
	if err != nil {
		a.runEvents.failed(id, err)
		return coverageRunResult{}, err
	}
	defer c.Discard(id) // unless it was loaded
	var res runner.Result
	select {
	case res = <-ended:
	case <-ctx.Done():
		a.runs.Stop(id)
		return coverageRunResult{}, ctx.Err()
	}
	switch {
	case res.Stopped:
		return coverageRunResult{}, errors.New("the tests were stopped")
	case res.Error != "":
		return coverageRunResult{}, errors.New(res.Error)
	}
	sum, err := c.Load(id)
	if err != nil {
		return coverageRunResult{}, fmt.Errorf("%s wrote no coverage (exit code %d; the output is in Flint's Tests tab): %w", title, res.Code, err)
	}
	a.emit(eventCoverageLoaded, sum)
	return coverageRunResult{Title: title, Code: res.Code}, nil
}

// coverageResult is what flint task coverage prints with --json.
type coverageResult struct {
	// Runs are the test runs, one per project with changes.
	Runs []coverageRunResult `json:"runs"`
	// Lines are the changed lines with code to run, Ran those a test ran.
	Lines int `json:"lines"`
	Ran   int `json:"ran"`
	// Unknown is how many changed files were not measured.
	Unknown int `json:"unknown"`
}

type coverageRunResult struct {
	Title string `json:"title"`
	// Code is the exit code of the tests.
	Code int `json:"code"`
}
