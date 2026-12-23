package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/agenthost/hostmode"
	"flint/internal/agenttask"
	"flint/internal/cli"
	"flint/internal/feature"
	"flint/internal/git"
	"flint/internal/pathcmp"
	"flint/internal/runconfig"
	"flint/internal/shellenv"
	"flint/internal/testcheck"
	"flint/internal/testrun"
)

// Checking a test against the code without its change (internal/testcheck,
// docs/design/test-check.md): where the copies go, and by which rules a task's
// code runs there.

const (
	// maxTestCheck bounds one check, copies and all.
	maxTestCheck = 15 * time.Minute
	// testCheckLock is the lock in the folder of the copies. The system drops
	// it when Flint dies, so whoever holds it may remove what lies there.
	testCheckLock = "lock"
)

var errTestCheckRuns = errors.New("Flint is checking another test: wait for it, or stop it")

// testChecks are the checks being made, for quitting (their copies are
// removed before Flint ends), and what the last ones gave.
type testChecks struct {
	mu     sync.Mutex
	closed bool
	stop   map[int]context.CancelFunc
	next   int
	wg     sync.WaitGroup
	// reports are the last checks of whole tasks, the oldest first.
	reports []testReport
}

func (c *testChecks) begin(cancel context.CancelFunc) (end func(), err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("Flint is quitting")
	}
	if c.stop == nil {
		c.stop = map[int]context.CancelFunc{}
	}
	id := c.next
	c.next++
	c.stop[id] = cancel
	c.wg.Add(1)
	return func() {
		c.mu.Lock()
		delete(c.stop, id)
		c.mu.Unlock()
		c.wg.Done()
	}, nil
}

func (c *testChecks) close() {
	c.mu.Lock()
	c.closed = true
	for _, stop := range c.stop {
		stop()
	}
	c.mu.Unlock()
	c.wg.Wait()
}

// testCheckPlace takes the folder of the copies for one check, one at a time
// on this computer, after removing what a Flint that crashed left there.
func testCheckPlace() (place string, done func(), err error) {
	root, err := agentCacheRoot()
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Join(root, "test-checks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	release, err := hostmode.AcquireLock(filepath.Join(dir, testCheckLock))
	if errors.Is(err, hostmode.ErrAlreadyRunning) {
		return "", nil, errTestCheckRuns
	}
	if err != nil {
		return "", nil, err
	}
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, e := range entries {
			if e.Name() != testCheckLock {
				err = errors.Join(err, testcheck.RemoveAll(filepath.Join(dir, e.Name())))
			}
		}
	}
	if err == nil {
		place, err = os.MkdirTemp(dir, "check-")
	}
	if err != nil {
		release()
		return "", nil, fmt.Errorf("the folder for the copies: %w", err)
	}
	return realPath(place), func() {
		_ = testcheck.RemoveAll(place) // what cannot go now goes before the next check
		release()
	}, nil
}

// sweepTestChecks removes the copies a Flint that crashed left behind. It is
// run once at the start; without any it touches nothing.
func sweepTestChecks() {
	root, err := agentCacheRoot()
	if err != nil {
		return
	}
	if entries, err := os.ReadDir(filepath.Join(root, "test-checks")); err != nil || len(entries) < 2 {
		return // the lock alone
	}
	if _, done, err := testCheckPlace(); err == nil {
		done()
	}
}

// CheckTest checks one test of a workflow's task (feature.Host).
func (h featureHost) CheckTest(ctx context.Context, taskID, name string, opts feature.RunOptions) (testcheck.Result, error) {
	if name == "" {
		return testcheck.Result{}, errors.New("no test to check")
	}
	task, err := h.a.stepTask(taskID)
	if err != nil {
		return testcheck.Result{}, err
	}
	if opts.Unconfined {
		// As RunConfiguration: the setting may have changed.
		if on, err := scriptUnconfined(); err != nil || !on {
			return testcheck.Result{}, cmp.Or(err, errors.New("tests are not allowed to run without a sandbox here"))
		}
	}
	rep, err := h.a.checkTests(ctx, task, name, opts)
	if err != nil {
		return testcheck.Result{}, err
	}
	return rep.Results[0], nil // a check of one test always has one
}

// checkTests checks the test called name of the task, or with "" those it
// added or changed. It runs the task's code by the rules of its tests: only in
// trusted folders, and in the sandbox when opts asks for it or a confined
// agent works in the worktree, whatever opts says. An error means that nothing
// was checked.
func (a *App) checkTests(ctx context.Context, task agenttask.Task, name string, opts feature.RunOptions) (testcheck.Report, error) {
	fail := func(err error) (testcheck.Report, error) { return testcheck.Report{}, err }
	if err := a.checkStepFolder("the checkout", task.Checkout); err != nil {
		return fail(err)
	}
	if err := a.checkStepFolder("the worktree", task.Worktree); err != nil {
		return fail(err)
	}
	sb := opts.Sandbox
	if sb == nil && a.sandboxedWorktree(task.Worktree) {
		sb = &feature.Sandbox{Network: feature.NetworkLoopback}
	}
	if sb == nil {
		if c, err := a.containerFor(task.Worktree); err != nil {
			return fail(err)
		} else if c != nil {
			return fail(errors.New("the task's tests run in a dev container, which does not have the copies this check needs"))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, maxTestCheck)
	defer cancel()
	end, err := a.testChecks.begin(cancel)
	if err != nil {
		return fail(err)
	}
	defer end()
	place, done, err := testCheckPlace()
	if err != nil {
		return fail(err)
	}
	defer done()
	repo, err := git.Open(ctx, task.Worktree)
	if err != nil {
		return fail(err)
	}
	if !pathcmp.Same(realPath(repo.Root), realPath(task.Worktree)) {
		return fail(errors.New("the task's worktree is not a git checkout"))
	}
	shellenv.Wait() // PATH from the login shell, to find the runner
	box := &testCheckBox{app: a, place: place, sandbox: sb}
	defer box.close()
	job := testcheck.Job{
		Repo: repo, Base: git.HeadRef(task.Base), Checkout: task.Checkout, Test: name, Place: place, Python: a.pythonForTests,
	}
	if sb != nil {
		job.Confine = box.confine
	}
	rep, err := testcheck.Check(ctx, job)
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("the check took longer than %d minutes", int(maxTestCheck.Minutes()))
	}
	return rep, err
}

// testCheckBox is the sandbox of one check: made at its first run, for the
// folder both copies run in, and kept for the others, so that they share its
// build cache.
type testCheckBox struct {
	app     *App
	place   string
	sandbox *feature.Sandbox
	made    *stepSandbox
}

func (b *testCheckBox) confine(plan *testrun.Plan) error {
	if b.made == nil {
		sb, err := b.app.stepSandbox(filepath.Join(b.place, testcheck.TreeName), *b.sandbox)
		if err != nil {
			return err
		}
		b.made = sb
		for _, w := range sb.policy.Write {
			if pathcmp.Within(w, b.place) {
				return fmt.Errorf("the sandbox lets tests write to %s, where Flint keeps the copy without the change, so the result could be forged", w)
			}
		}
	}
	launch, _, err := b.made.confine(runconfig.Launch{Steps: plan.Steps, Cwd: plan.Cwd, Env: plan.Env})
	if err != nil {
		return err
	}
	plan.Steps = launch.Steps
	return nil
}

func (b *testCheckBox) close() {
	if b.made != nil {
		b.made.cleanup()
	}
}

// ---- a task's changed tests ----

const (
	// eventTestsChecked: a check of a task's changed tests ended (its id).
	eventTestsChecked = "tasks:testschecked"
	// maxTestReports bounds the tasks whose last check is kept, in memory.
	maxTestReports = 20
)

// testReport is what the last check of a task's changed tests gave, and the
// code it was made on.
type testReport struct {
	task, code string
	report     testcheck.Report
}

func (c *testChecks) keep(r testReport) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reports = slices.DeleteFunc(c.reports, func(o testReport) bool { return o.task == r.task })
	c.reports = append(c.reports, r)
	c.reports = slices.Clone(c.reports[max(0, len(c.reports)-maxTestReports):])
}

func (c *testChecks) of(task string) (testReport, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.reports, func(r testReport) bool { return r.task == task })
	if i < 0 {
		return testReport{}, false
	}
	return c.reports[i], true
}

// TaskTestCheck is whether the tests a task added or changed fail without its
// change.
type TaskTestCheck struct {
	Tests []testcheck.Shown `json:"tests"`
	// Left counts the changed tests past the bound of one check.
	Left int `json:"left"`
	// Why says why Flint could tell nothing, Stale why this may no longer
	// hold; "" otherwise.
	Why   string `json:"why"`
	Stale string `json:"stale"`
}

func taskTestCheck(rep testcheck.Report, stale string) TaskTestCheck {
	out := TaskTestCheck{Tests: []testcheck.Shown{}, Left: rep.Left, Why: rep.Why, Stale: stale}
	for _, r := range rep.Results {
		out.Tests = append(out.Tests, r.Show(""))
	}
	return out
}

// taskCode identifies the code of the task's worktree: what it changed since
// its base, committed or not.
func (t *TaskAPI) taskCode(ctx context.Context, task agenttask.Task) (string, error) {
	return with(t.git, task.Worktree, gitTimeout, func(run context.Context, r *git.Repo) (string, error) {
		run, cancel := context.WithCancel(run)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		mb, ok := r.MergeBase(run, "HEAD", git.HeadRef(task.Base))
		if !ok {
			return "", errors.New("git could not compare the worktree with its base")
		}
		paths, err := r.ChangedPaths(run, mb, taskChangesLimit)
		if err != nil {
			return "", err
		}
		ids, err := r.ContentIDs(run, paths)
		if err != nil {
			return "", err
		}
		h := sha256.New()
		fmt.Fprintf(h, "%s\x00", mb)
		for _, p := range paths {
			fmt.Fprintf(h, "%s\x00%s\x00", p, ids[p])
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	})
}

// CheckTests checks whether each test the task added or changed fails without
// the task's change, and keeps the result until Flint quits (TestCheck). It
// returns when the check is over; the end of ctx stops it.
func (t *TaskAPI) CheckTests(ctx context.Context, id string) (TaskTestCheck, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return TaskTestCheck{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(t.app.ctx, cancel)()
	code, err := t.taskCode(ctx, task)
	if err != nil {
		return TaskTestCheck{}, err
	}
	rep, err := t.app.checkTests(ctx, task, "", feature.RunOptions{})
	if err != nil {
		return TaskTestCheck{}, err
	}
	t.app.testChecks.keep(testReport{task: id, code: code, report: rep})
	t.app.emit(eventTestsChecked, id)
	return taskTestCheck(rep, ""), nil
}

// TestCheck is what the last CheckTests of the task gave, nil when there was
// none since Flint started.
func (t *TaskAPI) TestCheck(ctx context.Context, id string) (*TaskTestCheck, error) {
	r, ok := t.app.testChecks.of(id)
	if !ok {
		return nil, nil
	}
	task, err := t.liveTask(id)
	if err != nil {
		return nil, err
	}
	stale := ""
	if now, err := t.taskCode(ctx, task); err != nil {
		stale = "Flint could not compare the code: " + err.Error()
	} else if now != r.code {
		stale = "the code changed since"
	}
	out := taskTestCheck(r.report, stale)
	return &out, nil
}

// cliTestCheck is the panel's button, or one test by its name.
func (t *TaskAPI) cliTestCheck(ctx context.Context, c *cli.Call) (cli.Result, error) {
	var out TaskTestCheck
	if name := c.Arg(1); name != "" {
		task, err := t.liveTask(c.Arg(0))
		if err != nil {
			return cli.Result{}, err
		}
		rep, err := t.app.checkTests(ctx, task, name, feature.RunOptions{})
		if err != nil {
			return cli.Result{}, err
		}
		out = taskTestCheck(rep, "")
	} else {
		var err error
		if out, err = t.CheckTests(ctx, c.Arg(0)); err != nil {
			return cli.Result{}, err
		}
	}
	return cli.Result{Text: testCheckText(out), JSON: out}, nil
}

func testCheckText(c TaskTestCheck) string {
	switch {
	case c.Why != "":
		return "Could not tell whether the changed tests fail without the change: " + c.Why
	case len(c.Tests) == 0:
		return "The task added or changed no test Flint can find"
	}
	var b strings.Builder
	for i, r := range c.Tests {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(r.Test)
		if r.File != "" {
			b.WriteString(" (" + r.File + ")")
		}
		b.WriteString("\n  " + r.Text)
	}
	if c.Left > 0 {
		fmt.Fprintf(&b, "\n%d more changed tests were not checked: one check takes the first ones", c.Left)
	}
	return b.String()
}
