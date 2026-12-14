package github

import (
	"encoding/json"
	"strconv"
	"strings"

	gh "flint/internal/github"
	"flint/nativeui/shell"
)

// The CI of the current branch's pull request (store/ci.ts, CIWidget.tsx).
// GitHub has no push channel to a desktop app, so checks are read when a
// branch starts being followed, on a refresh, after a check out here, and,
// only while some check is still running, again after
// settings.ci.pollSeconds, backing off while nothing changes. Agent tasks'
// pull requests (followed in the web UI for the Agent Tasks panel) belong to
// the agents area.

// ciEntry is what store/ci.ts keeps for a followed branch.
type ciEntry struct {
	root, branch string
	data         *gh.BranchChecks
	state        Rollup
	err          string
	loading      bool
	unchanged    int // reads in a row that found the same checks
	failures     int // failed reads in a row
	sig          string
	stop         func()
}

// CI is the current branch's entry: root, branch, checks (nil before the
// first read), state and error.
func (a *Area) CI() (root, branch string, data *gh.BranchChecks, state Rollup, err string, ok bool) {
	e := a.ci
	if e == nil {
		return "", "", nil, RollupNone, "", false
	}
	return e.root, e.branch, e.data, e.state, e.err, true
}

// followCurrent follows the active project's branch: its checks are read
// now (ci.ts follow('current', …)).
func (a *Area) followCurrent() {
	root := a.currentRoot()
	a.ciRoot = root
	if root == "" {
		a.forgetCI()
		return
	}
	a.RefreshCI()
}

func (a *Area) forgetCI() {
	if a.ci != nil && a.ci.stop != nil {
		a.ci.stop()
	}
	a.ci = nil
	a.ciSeq++ // drops reads under way
}

// RefreshCI reads the current branch and its pull request's checks again.
// The branch is read first each time: a change of branch starts a new
// entry, as ci.ts does when git reports one.
func (a *Area) RefreshCI() {
	root := a.ciRoot
	if root == "" {
		return
	}
	if a.ci != nil {
		if a.ci.stop != nil {
			a.ci.stop()
			a.ci.stop = nil
		}
		a.ci.loading = true
	}
	a.ciSeq++
	seq := a.ciSeq
	type read struct {
		branch string
		data   gh.BranchChecks
	}
	shell.Go(a.s, func() (read, error) {
		branch, err := a.b.Branch(root)
		if err != nil || branch == "" {
			return read{}, err
		}
		data, err := a.b.BranchChecks(root, branch)
		return read{branch, data}, err
	}, func(r read, err error) {
		if seq != a.ciSeq {
			return
		}
		if r.branch == "" && err == nil { // detached, or not a repository
			a.forgetCI()
			return
		}
		e := a.ci
		if e == nil || e.root != root || (r.branch != "" && e.branch != r.branch) {
			if e != nil && e.stop != nil {
				e.stop()
			}
			e = &ciEntry{root: root, branch: r.branch, state: RollupNone}
			a.ci = e
		}
		e.loading = false
		if err != nil {
			e.failures++
			e.err = err.Error()
		} else {
			raw, _ := json.Marshal(r.data.Counts)
			sig := string(raw)
			if r.data.PR != nil {
				sig += r.data.PR.HeadSHA
			}
			if sig == e.sig {
				e.unchanged++
			} else {
				e.unchanged = 0
			}
			e.sig, e.failures, e.err = sig, 0, ""
			d := r.data
			e.data, e.state = &d, CIStateOf(&d)
		}
		a.scheduleCI(e)
	})
}

// scheduleCI polls again only while checks are running, backing off on
// failed reads and stopping after a few in a row (ci.ts schedule). The
// native window doesn't follow its focus yet, so it polls as a focused
// window does.
func (a *Area) scheduleCI(e *ciEntry) {
	pending := e.data != nil && e.data.PR != nil && e.data.Counts.Pending > 0
	d, ok := PollDelay(a.b.CIPollSeconds(), pending, e.unchanged, e.failures, true, false)
	if !ok {
		return
	}
	e.stop = a.After(d, func() {
		if a.ci == e {
			e.stop = nil
			a.RefreshCI()
		}
	})
}

// RerunFailed re-runs a run's failed jobs on GitHub; Go asks first
// (ci.ts rerunFailedJobs).
func (a *Area) RerunFailed(root string, runID int64, label string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.RerunFailed(root, runID) }, func(_ struct{}, err error) {
		if err != nil {
			msg := err.Error()
			switch {
			case IsSignInError(msg):
				a.RequestSignIn()
			case !strings.Contains(msg, "cancelled"):
				a.s.Toast(msg, shell.ToastError)
			}
			return
		}
		a.s.Toast("Re-running the failed jobs of "+label, shell.ToastInfo)
		if a.ci != nil && a.ci.root == root {
			a.RefreshCI()
		}
	})
}

// installCIStatus adds the status bar's CI items (CIWidget.tsx): "CI: Sign
// in" when reading failed for want of an account, else the pull request's
// rollup, which opens it. The active project is checked each frame, since
// no event says the active tab changed.
func (a *Area) installCIStatus() {
	// CIWidget.tsx shows ✓, ✗ or ● before "CI"; the status bar's icons
	// have none of them, so a dot in the state's colour stands for it.
	a.s.AddStatusItem(shell.BarItem{ID: "github.ci", Side: shell.Right, Order: 30, Icon: "dot",
		Text: func() string {
			if root := a.currentRoot(); root != a.ciRoot {
				a.ciRoot = root
				a.followCurrent()
			}
			e := a.ci
			switch {
			case e == nil:
				return ""
			case (e.data == nil || e.data.PR == nil) && IsSignInError(e.err):
				return "CI: Sign in"
			case e.data == nil || e.data.PR == nil || e.state == RollupNone:
				return ""
			}
			return "CI"
		},
		Color: func() string {
			if e := a.ci; e != nil && e.data != nil && e.data.PR != nil {
				return e.state.ColorVar()
			}
			return ""
		},
		Tooltip: func() string {
			e := a.ci
			if e == nil {
				return ""
			}
			if e.data == nil || e.data.PR == nil {
				if IsSignInError(e.err) {
					return "Sign in to GitHub to follow this branch's pull request checks"
				}
				return ""
			}
			pr := e.data.PR
			lines := []string{"#" + strconv.Itoa(pr.Number) + " " + pr.Title, ChecksSummary(e.data.Counts)}
			for _, c := range e.data.Checks {
				if c.State == "failure" {
					lines = append(lines, "✗ "+CheckName(c))
				}
			}
			return strings.Join(append(lines, "Click to open the pull request"), "\n")
		},
		OnClick: func() {
			e := a.ci
			switch {
			case e == nil:
			case e.data != nil && e.data.PR != nil:
				a.OpenPullRequest(e.root, e.data.PR.Number, e.data.PR.Title)
			case IsSignInError(e.err):
				a.RequestSignIn()
			}
		},
	})
}
