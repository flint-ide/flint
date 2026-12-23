package testcheck

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"flint/internal/runner"
	"flint/internal/testrun"
)

// Bounds of the runs of a check.
const (
	// maxRunTime bounds one run of the tests, and the caller's context the
	// whole check.
	maxRunTime = 5 * time.Minute
	// maxConsole is how much of the end of a run's console is kept, for a run
	// that ended without results.
	maxConsole = 4 << 10
	maxNodes   = 5000
)

// ran is how one run of a unit's tests ended.
type ran struct {
	nodes   []testrun.Node
	console string
	code    int
	// why says that it did not end by itself or did not start.
	why string
}

// collector takes a run's results. It is the runner's sink: nothing of a
// check reaches the Tests tab or the tools agents read results with.
type collector struct {
	mu      sync.Mutex
	at      map[string]int
	nodes   []testrun.Node
	console []byte
	done    chan runner.Result
}

func (c *collector) Output(_ string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.console = append(c.console, data...)
	if n := len(c.console); n > 2*maxConsole {
		c.console = append([]byte(nil), c.console[n-maxConsole:]...)
	}
}

func (c *collector) Exited(_ string, res runner.Result) { c.done <- res }

func (c *collector) add(nodes []testrun.Node) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, n := range nodes {
		if i, ok := c.at[n.ID]; ok {
			c.nodes[i] = n
		} else if len(c.nodes) < maxNodes {
			c.at[n.ID] = len(c.nodes)
			c.nodes = append(c.nodes, n)
		}
	}
}

// refused is the reason the tests may not be run here at all.
type refused struct{ error }

// execute runs plan, confined when confine is set, until it ends, ctx does or
// limit passes. The error is only ctx's, or that the run may not start.
func execute(ctx context.Context, plan testrun.Plan, tree string, confine func(*testrun.Plan) error, limit time.Duration) (ran, error) {
	parser := plan.NewParser()
	if confine != nil {
		if err := confine(&plan); err != nil {
			return ran{}, refused{err}
		}
	}
	c := &collector{at: map[string]int{}, done: make(chan runner.Result, 1)}
	m := runner.NewManager(c)
	// The copy has no .git: git run in it must not find a repository above.
	env := append([]string{"GIT_CEILING_DIRECTORIES=" + filepath.Dir(tree)}, plan.Env...)
	const id = "test-check"
	if err := m.Start(id, runner.Spec{Steps: plan.Steps, Cwd: plan.Cwd, Env: env, Filter: func(line []byte) []byte {
		shown, nodes := parser.Line(line)
		c.add(nodes)
		if shown == nil {
			return line
		}
		return shown
	}}); err != nil {
		return ran{}, err
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	var res runner.Result
	why := ""
	select {
	case res = <-c.done:
	case <-ctx.Done():
		m.Stop(id)
		<-c.done
		return ran{}, ctx.Err()
	case <-timer.C:
		m.Stop(id)
		res = <-c.done
		why = fmt.Sprintf("the test did not end within %s", limitText(limit))
	}
	c.add(parser.Finish(res.Code, res.Stopped))
	if res.Error != "" {
		why = res.Error
	}
	return ran{nodes: c.nodes, console: string(c.console), code: res.Code, why: why}, nil
}

func limitText(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	}
	return fmt.Sprintf("%d minutes", int(d.Minutes()))
}

// What a run says of one test.
type outcome int

const (
	absent  outcome = iota // it did not run, and nothing says why
	passed                 // it passed, and no result of it failed
	failed                 // one failed, or what is around it did
	skipped                // it was skipped
	broken                 // its package or file did not compile or load
	halted                 // the run did not end by itself
)

// of is what r says of test t in file, and the output of its failure.
func (r ran) of(t testrun.Test, file string) (outcome, string) {
	if r.why != "" {
		return halted, r.console
	}
	byID := make(map[string]testrun.Node, len(r.nodes))
	for _, n := range r.nodes {
		byID[n.ID] = n
	}
	state, output := absent, ""
	for _, n := range r.nodes {
		if !t.Is(n) {
			continue
		}
		switch {
		case n.Status == testrun.Failed:
			return failed, n.Output
		case n.Status == testrun.Passed:
			state, output = passed, ""
		case state == absent && n.Status == testrun.Skipped:
			state, output = skipped, n.Output
			// A hook of its suite that failed: the runner skips what is in it.
			for up, ok := byID[n.Parent]; ok; up, ok = byID[up.Parent] {
				if up.Kind != testrun.KindPackage && up.Status == testrun.Failed {
					return failed, up.Output
				}
			}
		}
	}
	if state != absent {
		return state, output
	}
	for _, n := range r.nodes {
		if t.Inside(n) && n.Status == testrun.Failed {
			return failed, n.Output // the parent stopped before it got to it
		}
	}
	for _, n := range r.nodes {
		if n.Status == testrun.Failed && didNotLoad(n, file) {
			return broken, n.Output
		}
	}
	return absent, r.console
}

// didNotLoad reports whether n is the failure of a package or of a test file
// as a whole. Go says so in its output; a package that failed otherwise (in
// TestMain) says nothing about the test.
func didNotLoad(n testrun.Node, file string) bool {
	if strings.HasSuffix(file, ".go") {
		return n.Kind == testrun.KindPackage && (strings.Contains(n.Output, " [build failed]") || strings.Contains(n.Output, " [setup failed]"))
	}
	// node --test reports a file that does not load as a test called like it.
	return n.Kind == testrun.KindPackage && n.Output != "" || strings.HasSuffix(filepath.ToSlash(n.Name), "/"+filepath.Base(file)) || n.Name == filepath.Base(file)
}

var errNoRunner = errors.New("Flint can run one test only with Go, jest, vitest, node --test or pytest")
