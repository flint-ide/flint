package testcheck

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"flint/internal/git"
	"flint/internal/testrun"
)

// Bounds of what one check looks at.
const (
	// maxTests is how many tests of a change are checked, maxUnits in how
	// many Go packages or test files; Report.Left counts the rest.
	maxTests = 50
	maxUnits = 10
	// maxTestText bounds a test file that is read, maxTestFiles how many are
	// searched for a test by its name.
	maxTestText  = 1 << 20
	maxTestFiles = 20_000
)

// Job is what to check.
type Job struct {
	// Repo is the task's work tree, and Base the ref the task started from.
	Repo *git.Repo
	Base string
	// Checkout is the repository's main checkout, whose installed packages
	// serve a work tree without its own.
	Checkout string
	// Test is the name of the test to check, "" for those the task added or
	// changed.
	Test string
	// Place is an empty private folder for the copies. Nothing the tests can
	// write to may hold it when Confine is set, or they could change the
	// second copy while the first one runs.
	Place string
	// Python finds the interpreter for the project in a folder of the work tree.
	Python func(root string) (string, error)
	// Confine makes a plan run in the sandbox, nil: with the user's rights.
	Confine func(plan *testrun.Plan) error
	// RunTime bounds one run of the tests; 0: maxRunTime.
	RunTime time.Duration
}

// Report is what a check gave.
type Report struct {
	Results []Result `json:"results"`
	// Left is how many changed tests were not checked: there were too many.
	Left int `json:"left,omitempty"`
	// Why says why Flint could tell nothing of the changed tests.
	Why string `json:"why,omitempty"`
}

// unit is what one run covers: the tests of a Go package, or of one file.
type unit struct {
	lang, dir string // dir is relative to the work tree, slash-separated
	file      string // "" for Go
	tests     []found
}

type found struct {
	testrun.Test
	file string
}

// TreeName is the folder of Job.Place every test runs in: the only one Confine
// has to let it write to.
const TreeName = "tree"

// Check runs the job's tests in a copy of the work tree with its change, and
// those that pass again in one without it. The error is ctx's, or says that
// nothing may be run at all; whatever else goes wrong is a Result that says
// Flint could not tell (Report.Why without a named test).
func Check(ctx context.Context, job Job) (Report, error) {
	c := &check{Job: job, tree: filepath.Join(job.Place, TreeName), without: filepath.Join(job.Place, "without")}
	rep, err := c.run(ctx)
	if ctx.Err() != nil {
		return Report{}, ctx.Err()
	}
	var no refused
	switch {
	case err == nil || errors.As(err, &no):
		return rep, err
	case job.Test == "":
		return Report{Results: []Result{}, Why: unknown(Result{}, err.Error()).Why}, nil
	}
	return Report{Results: []Result{unknown(Result{Test: shownName(job.Test)}, err.Error())}}, nil
}

type check struct {
	Job
	// tree is where both copies are run, one after the other: the same path,
	// so that Go's build cache serves the second one. without is where the
	// copy without the change waits.
	tree, without string

	files   []string // of the work tree
	changed []string // since the merge base, sorted
	back    []string // those of changed that are put back
	base    base
}

func (c *check) run(ctx context.Context) (Report, error) {
	if err := c.read(ctx); err != nil {
		return Report{}, err
	}
	units, left, err := c.find(ctx)
	if err != nil {
		return Report{}, err
	}
	if len(units) == 0 {
		return Report{Results: []Result{}}, nil
	}
	if !slices.ContainsFunc(c.back, func(p string) bool { return !prose(p) }) {
		return Report{}, fmt.Errorf("the task changed no code besides tests and dependencies")
	}
	// Both copies are made before any of the task's code runs.
	if err := c.prepare(ctx); err != nil {
		return Report{}, err
	}
	res := map[string]Result{}
	key := func(t found) string { return t.file + "\x00" + t.Run }
	var again []unit
	for _, u := range units {
		got, err := c.judge(ctx, u, withChange)
		if err != nil {
			return Report{}, err
		}
		passed := unit{lang: u.lang, dir: u.dir, file: u.file}
		for i, t := range u.tests {
			res[key(t)] = got[i]
			if got[i].Verdict == "" {
				passed.tests = append(passed.tests, t)
			}
		}
		if len(passed.tests) > 0 {
			again = append(again, passed)
		}
	}
	if len(again) > 0 {
		if err := RemoveAll(c.tree); err != nil {
			return Report{}, err
		}
		if err := os.Rename(c.without, c.tree); err != nil {
			return Report{}, err
		}
	}
	var back []string
	for _, p := range c.back[:min(len(c.back), MaxBack)] {
		back = append(back, shownPath(p))
	}
	for _, u := range again {
		got, err := c.judge(ctx, u, withoutChange)
		if err != nil {
			return Report{}, err
		}
		for i, t := range u.tests {
			got[i].Back, got[i].BackCount = back, len(c.back)
			res[key(t)] = got[i]
		}
	}
	rep := Report{Results: []Result{}, Left: left}
	for _, u := range units {
		for _, t := range u.tests {
			rep.Results = append(rep.Results, res[key(t)])
		}
	}
	return rep, nil
}

// read asks git what the task changed.
func (c *check) read(ctx context.Context) error {
	mb, ok := c.Repo.MergeBase(ctx, "HEAD", c.Base)
	if !ok {
		return fmt.Errorf("git could not compare the worktree with its base")
	}
	changed, err := c.Repo.ChangedPaths(ctx, mb, maxChanged)
	switch {
	case errors.Is(err, git.ErrTooManyChanged):
		return fmt.Errorf("the task changed more than %d files", maxChanged)
	case err != nil:
		return err
	}
	c.changed = changed
	for _, p := range changed {
		if !kept(p) {
			c.back = append(c.back, p)
		}
	}
	if c.base, err = readBase(ctx, c.Repo, mb, changed); err != nil {
		return err
	}
	if c.files, err = c.Repo.WorkFiles(ctx); err != nil {
		return err
	}
	return nil
}

// prepare makes both copies.
func (c *check) prepare(ctx context.Context) error {
	for _, tree := range []string{c.tree, c.without} {
		if err := copyTree(ctx, c.Repo.Root, c.files, tree); err != nil {
			return err
		}
		if tree == c.without {
			if err := putBack(tree, c.back, c.base); err != nil {
				return err
			}
		}
		// Links lead to where the copy will run.
		if err := linkModules(tree, c.tree, c.files, c.Repo.Root, c.Checkout); err != nil {
			return err
		}
	}
	return nil
}

// find is the tests to check, by what one run covers, and how many of the
// changed ones are left out.
func (c *check) find(ctx context.Context) ([]unit, int, error) {
	root, err := os.OpenRoot(c.Repo.Root)
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	if c.Test != "" {
		t, err := c.named(ctx, root)
		if err != nil {
			return nil, 0, err
		}
		return units([]found{t}), 0, nil
	}
	var tests []found
	for _, p := range c.changed {
		if testrun.FileLang(p) == "" {
			continue
		}
		var before []string
		for _, t := range testrun.TestsIn(p, c.base.text(p)) {
			before = append(before, t.Text)
		}
		for _, t := range testrun.TestsIn(p, readText(root, p)) {
			if !slices.Contains(before, t.Text) {
				tests = append(tests, found{t, p})
			}
		}
	}
	all := len(tests)
	us := units(tests[:min(all, maxTests)])
	us = us[:min(len(us), maxUnits)]
	n := 0
	for _, u := range us {
		n += len(u.tests)
	}
	return us, all - n, nil
}

// named finds the one test called c.Test. One the task changed comes before
// another of the same name.
func (c *check) named(ctx context.Context, root *os.Root) (found, error) {
	file, name := testrun.NameFile(c.Test)
	var all, changed []found
	n := 0
	for _, p := range c.files {
		lang := testrun.FileLang(p)
		if lang == "" || file != "" && p != file && !strings.HasSuffix(p, "/"+file) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return found{}, err
		}
		if n++; n > maxTestFiles {
			return found{}, fmt.Errorf("the repository has more than %d test files", maxTestFiles)
		}
		for _, t := range testrun.TestsIn(p, readText(root, p)) {
			got, ok := t.Called(lang, name)
			if !ok {
				continue
			}
			if all = append(all, found{got, p}); slices.Contains(c.changed, p) {
				changed = append(changed, found{got, p})
			}
		}
	}
	list := changed
	if len(list) == 0 {
		list = all
	}
	var files []string
	for _, t := range list {
		files = append(files, t.file)
	}
	files = slices.Compact(files)
	switch {
	case len(list) == 0:
		return found{}, fmt.Errorf("no Go, jest, vitest, node --test or pytest test of the worktree is written with this name")
	case len(files) > 1:
		return found{}, fmt.Errorf("%d tests have this name (%s): name the one", len(files), strings.Join(files[:min(len(files), 3)], ", "))
	}
	return list[0], nil
}

// readText is a test file's text, "" when it is not a regular file of a size
// a person writes.
func readText(root *os.Root, p string) string {
	rel := filepath.FromSlash(p)
	if info, err := root.Lstat(rel); err != nil || !info.Mode().IsRegular() || info.Size() > maxTestText {
		return ""
	}
	f, err := root.Open(rel)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTestText))
	if err != nil {
		return ""
	}
	return string(b)
}

// units groups tests by what one run covers, in their order.
func units(tests []found) []unit {
	var out []unit
	for _, t := range tests {
		u := unit{lang: testrun.FileLang(t.file), dir: path.Dir(t.file)}
		if u.lang != testrun.LangGo {
			u.file = t.file
		}
		i := slices.IndexFunc(out, func(o unit) bool { return o.lang == u.lang && o.dir == u.dir && o.file == u.file })
		if i < 0 {
			i, out = len(out), append(out, u)
		}
		if !slices.ContainsFunc(out[i].tests, func(o found) bool { return o.file == t.file && o.Run == t.Run }) {
			out[i].tests = append(out[i].tests, t)
		}
	}
	return out
}

// plan is the unit's run in c.tree.
func (c *check) plan(u unit) (testrun.Plan, error) {
	abs := func(p string) string { return filepath.Join(c.Repo.Root, filepath.FromSlash(p)) }
	req := testrun.Request{Lang: u.lang, Dirs: []string{abs(u.dir)}}
	if u.file != "" {
		req.File = abs(u.file)
	}
	for _, t := range u.tests {
		req.Tests = append(req.Tests, t.Run)
	}
	if u.lang == testrun.LangPy {
		for _, p := range c.back {
			if path.Ext(p) == ".py" {
				req.Related = append(req.Related, abs(p))
			}
		}
	}
	plan, err := testrun.PlanCopy(req, c.Repo.Root, c.tree, testrun.Tools{Python: c.Python})
	if err == nil && plan.Format == testrun.FormatPlain {
		err = errNoRunner
	}
	return plan, err
}

// judge runs the unit in c.tree, a second time when a test failed, and gives
// each of its tests what say makes of both outcomes (the first one twice
// without a second run). An empty verdict means it is not decided yet.
func (c *check) judge(ctx context.Context, u unit, say func(first, second outcome, r ran) Result) ([]Result, error) {
	out := make([]Result, len(u.tests))
	fill := func(i int, r Result) {
		r.Test, r.File = shownName(u.tests[i].Name), shownPath(u.tests[i].file)
		out[i] = r
	}
	plan, err := c.plan(u)
	if err != nil {
		for i := range out {
			fill(i, unknown(Result{}, err.Error()))
		}
		return out, nil
	}
	limit := cmp.Or(c.RunTime, maxRunTime)
	first, err := execute(ctx, plan, c.tree, c.Confine, limit)
	if err != nil {
		return nil, err
	}
	second := first
	if slices.ContainsFunc(u.tests, func(t found) bool { o, _ := first.of(t.Test, t.file); return o == failed }) {
		if second, err = execute(ctx, plan, c.tree, c.Confine, limit); err != nil {
			return nil, err
		}
	}
	for i, t := range u.tests {
		o, output := first.of(t.Test, t.file)
		o2, _ := second.of(t.Test, t.file)
		r := say(o, o2, first)
		if r.Verdict != "" && r.Verdict != Passes {
			r.Output = clean(output, c.tree)
		}
		fill(i, r)
	}
	return out, nil
}

// needsMore is why a test may fail in the copy though it passes in the work tree.
const needsMore = " (the copy has no files git ignores, such as generated code or .env, and no .git)"

// withChange: the test must pass with the change, or failing without it means
// nothing.
func withChange(first, second outcome, r ran) Result {
	switch {
	case r.code == testrun.PyElsewhere:
		return unknown(Result{}, "the test imports the project's code from somewhere else than the worktree: install it from a folder on the path, or in editable mode")
	case first == passed:
		return Result{}
	case first == failed && second == passed:
		return unknown(Result{}, "the test is flaky: with the change it failed once and passed once")
	case first == failed:
		return unknown(Result{}, "it also fails with the change, in a copy of the worktree"+needsMore)
	case first == broken:
		return unknown(Result{}, "it does not compile or load with the change either, in a copy of the worktree"+needsMore)
	}
	return unknown(Result{}, neither(first, r)+", with the change")
}

func withoutChange(first, second outcome, r ran) Result {
	switch {
	case first == passed:
		return Result{Verdict: Passes}
	case first == broken:
		return Result{Verdict: Broken}
	case first == failed && second == passed:
		return unknown(Result{}, "the test is flaky: without the change it failed once and passed once")
	case first == failed:
		return Result{Verdict: Fails}
	}
	return unknown(Result{}, neither(first, r)+", without the change")
}

// neither says how a test neither passed nor failed.
func neither(o outcome, r ran) string {
	switch o {
	case halted:
		return r.why
	case skipped:
		return "the test was skipped"
	}
	return "the test did not run"
}
