package workflows

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"flint/internal/cli"
	"flint/internal/testcheck"
)

// Does the test an agent named as evidence fail without the change
// (docs/design/test-check.md)? Only the user asks, at the gate; the answer
// stands beside the criterion and decides nothing. What an agent writes only
// chooses the test's name: the result comes from Host.CheckTest.

// TestCheck is what Flint's check of a criterion's test gave.
type TestCheck struct {
	Result testcheck.Result `json:"result"`
	// At is when it was made (unix seconds), Code the code of the worktree
	// while it was.
	At   int64      `json:"at"`
	Code *CodeState `json:"code,omitempty"`
}

var (
	errTestChecking = errors.New("Flint is checking a test of this run now")
	errNoTestNamed  = errors.New("no test is named as evidence for this criterion")
	errLeftGate     = errors.New("the check was stopped")
)

// testVisit is a check being made for the evidence of criterion.
type testVisit struct {
	criterion int
	cancel    context.CancelFunc
}

// testStep is a step that works in the repository of the test ev names: the
// script step that ran it, or else the step by that named it.
func (r Run) testStep(by int, ev Evidence, tests func(m int) testsRead) int {
	if m, _, _ := r.namedTest(ev.Text, tests); m >= 0 {
		return m
	}
	return by
}

// testing is the criterion whose test is being checked for run id, 0: none.
func (e *engine) testing(id string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if v := e.testChecks[id]; v != nil {
		return v.criterion
	}
	return 0
}

// stopTestCheck ends the check being made for run id, if any.
func (e *engine) stopTestCheck(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if v := e.testChecks[id]; v != nil {
		v.cancel()
	}
}

// checkTest checks the test named for criterion n of the gate run id waits at,
// and records what it gave. It returns when that is done; ctx, stopTestCheck
// and the run leaving the gate end it.
func (e *engine) checkTest(ctx context.Context, id string, n int) error {
	r, ok := e.get(id)
	switch {
	case !ok:
		return errNoRun
	case !atGate(r):
		return errNotAtGate
	case !e.host.Trusted(r.Dir):
		return errors.New("the folder is in Restricted Mode")
	}
	by, ev, ok := r.reported(n)
	if !ok || ev.Kind != evidenceTest {
		return errNoTestNamed
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(e.baseCtx(), cancel)()
	v := &testVisit{criterion: n, cancel: cancel}
	e.mu.Lock()
	i := e.index(id)
	switch {
	case e.closed || i < 0 || !atGate(e.runs[i]) || e.runs[i].Current != r.Current:
		e.mu.Unlock()
		return errNotAtGate
	case e.testChecks[id] != nil:
		e.mu.Unlock()
		return errTestChecking
	}
	e.testChecks[id] = v
	e.wg.Add(1)
	e.mu.Unlock()
	defer e.wg.Done()
	e.host.Emit(EventChanged, id)
	defer func() {
		e.mu.Lock()
		if e.testChecks[id] == v {
			delete(e.testChecks, id)
		}
		e.mu.Unlock()
		e.host.Emit(EventChanged, id)
	}()

	m := r.testStep(by, ev, func(m int) testsRead { return e.stepTests(r, m) })
	code := e.watchWorktree(ctx, r, m)
	res, err := e.host.CheckTest(ctx, r.workTask(m), ev.Text, e.scriptOptions())
	switch {
	case ctx.Err() != nil:
		return errLeftGate
	case err != nil:
		return err
	}
	check := &TestCheck{Result: res, At: e.now(), Code: code()}
	_, err = e.change(id, func(now Run) (Run, error) {
		if e.testChecks[id] != v || by >= len(now.Records) { // e.mu is held
			return now, errLeftGate
		}
		k := slices.IndexFunc(now.Records[by].Evidence, func(o Evidence) bool { return o.Criterion == n && o.Kind == ev.Kind && o.Text == ev.Text })
		if k < 0 {
			return now, errLeftGate
		}
		now = now.clone()
		now.Records[by].Evidence = slices.Clone(now.Records[by].Evidence)
		now.Records[by].Evidence[k].TestCheck = check
		return now.logged(e.now(), by, cli.Cut(fmt.Sprintf("Flint checked the test %q without the change: %s", res.Test, res.Text()), maxCheckWhy)), nil
	})
	return err
}

// tested adds to the row of ev, reported by step by, the test Flint can check
// and what its last check gave.
func (g *GateEvidence) tested(r Run, by int, ev Evidence, src sources) {
	if ev.Kind != evidenceTest {
		return
	}
	g.Test, g.Testing = ev.Text, src.testing == ev.Criterion
	if c := ev.TestCheck; c != nil {
		m := r.testStep(by, ev, src.tests)
		shown := c.Result.Show(staleCode(c.Code, func(base string) (codeRead, error) { return src.code(m, base) }))
		g.TestCheck = &shown
	}
}

// CheckTest checks whether the test named for a criterion of the gate run id
// waits at fails without the run's change. It returns when the check is over;
// StopTestCheck ends it.
func (a *API) CheckTest(id string, criterion int) error {
	err := a.engine.checkTest(a.engine.baseCtx(), id, criterion)
	if errors.Is(err, errLeftGate) {
		return nil // the user's own doing, and nothing to say
	}
	return err
}

// StopTestCheck ends the check CheckTest makes for run id.
func (a *API) StopTestCheck(id string) { a.engine.stopTestCheck(id) }

// testCriteria are the criteria of r a test is named for, n alone when it is
// not 0.
func (r Run) testCriteria(n int) []int {
	var out []int
	for i := range r.Criteria {
		if _, ev, ok := r.reported(i + 1); ok && ev.Kind == evidenceTest && (n == 0 || n == i+1) {
			out = append(out, i+1)
		}
	}
	return out
}

// testCheckCommand is the row's button on the command line.
func (a *API) testCheckCommand() cli.Command {
	return cli.Command{
		Path: "run testcheck", Summary: "Check whether the tests named as evidence fail without the change", Kind: cli.Acts, Waits: true,
		Args: []cli.Arg{{Name: "run", Max: 64}, {Name: "criterion", Optional: true, Max: 64}},
		Help: "For a run that waits at an approval: runs the test an agent named for a criterion (all of them without a\n" +
			"number) in a copy of the worktree, once with the task's change and once with its code back as it was, and\n" +
			"shows the run. The result stands beside the criterion and approves or blocks nothing.",
		Run: func(ctx context.Context, c *cli.Call) (cli.Result, error) {
			r, err := a.run(c.Arg(0))
			if err != nil {
				return cli.Result{}, err
			}
			if !atGate(r) {
				return cli.Result{}, errNotAtGate
			}
			n := 0
			if s := c.Arg(1); s != "" {
				if n, err = strconv.Atoi(s); err != nil || n < 1 || n > len(r.Criteria) {
					return cli.Result{}, fmt.Errorf("%q is not the number of a criterion of this run", s)
				}
			}
			list := r.testCriteria(n)
			if len(list) == 0 {
				return cli.Result{}, errNoTestNamed
			}
			for _, k := range list {
				if err := a.engine.checkTest(ctx, r.ID, k); err != nil {
					return cli.Result{}, err
				}
			}
			return a.runShow(ctx, c)
		},
	}
}

// testCheckCLIText is the line of run show under a criterion with a checked
// test, and how it failed.
func testCheckCLIText(g GateEvidence) string {
	switch {
	case g.Testing:
		return "      Flint is checking whether this test fails without the change.\n"
	case g.TestCheck == nil:
		return ""
	}
	s := "      " + g.TestCheck.Text
	if g.TestCheck.Stale != "" {
		s += " (out of date: " + g.TestCheck.Stale + ")"
	}
	return s + "\n"
}

// validTestCheck checks a stored one: only evidence that names a test has it.
func validTestCheck(ev Evidence) error {
	c := ev.TestCheck
	if c == nil {
		return nil
	}
	if ev.Kind != evidenceTest || c.At < 0 || !c.Result.Valid() {
		return errors.New("invalid check of a test")
	}
	return validCode(c.Code)
}
