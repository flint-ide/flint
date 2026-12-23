// Package cirepair decides what the loop that repairs a pull request's CI
// does next (docs/design/ci-repair.md): from one read of the checks, from the
// logs of what failed, and from the commit the agent made. It decides only;
// the app reads, prompts, pushes and keeps the state (tasks_ci_repair.go).
//
// The loop runs without the user, so every doubt ends it: a failure is handed
// to the agent only when it is plainly the change's own.
package cirepair

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"flint/internal/agenttask"
	"flint/internal/cilog"
	"flint/internal/git"
	"flint/internal/github"
	"flint/internal/risk"
)

const (
	// maxRuns bounds the workflow runs one try is about, as Fix CI does.
	maxRuns = 3
	// noChecksAfter: a head without any check for this long has no CI.
	noChecksAfter = 10 * time.Minute
	// maxWatch: checks that did not settle for this long are not waited for.
	maxWatch = 12 * time.Hour
	// headLag is how long GitHub may still answer with the head from before
	// Flint's own push.
	headLag = 2 * time.Minute
	// greenReads are the reads in a row that must find every check passed: a
	// workflow may register after a quicker one has already passed.
	greenReads = 2
)

// Do is what the loop does after a read of the checks.
type Do int

const (
	Wait   Do = iota // read again later
	Stop             // Decision.Reason says why
	Repair           // read the logs of Decision.Runs for the agent
)

// Decision is the answer of Next.
type Decision struct {
	Do     Do
	Reason string
	// Green: the loop stops because everything passed.
	Green bool
	Runs  []Run
}

// Run is a GitHub Actions run with the jobs of it that failed.
type Run struct {
	ID   int64
	Jobs []int64
}

func stop(format string, args ...any) Decision {
	return Decision{Do: Stop, Reason: fmt.Sprintf(format, args...)}
}

// Green reports a read in which every check passed and at least one ran.
func Green(bc github.BranchChecks) bool {
	return bc.Counts.Failure == 0 && bc.Counts.Pending == 0 && bc.Counts.Success > 0
}

// Next decides on one read of the pull request's checks. greens counts the
// reads in a row, this one included, for which Green held.
func Next(l agenttask.CIRepair, bc github.BranchChecks, greens int, now time.Time) Decision {
	since := now.Sub(time.Unix(l.Since, 0))
	switch {
	case bc.PR == nil:
		return stop("the branch has no pull request any more")
	case bc.PR.State != "OPEN":
		return stop("the pull request is %s", strings.ToLower(bc.PR.State))
	case bc.PR.HeadSHA != l.Head && bc.PR.HeadSHA == l.Previous && since < headLag:
		return Decision{}
	case bc.PR.HeadSHA != l.Head:
		return stop("someone pushed to the branch meanwhile")
	case since > maxWatch:
		return stop("the checks did not finish in %d hours", int(maxWatch.Hours()))
	case len(bc.Checks) == 0 && since > noChecksAfter:
		return stop("no check ran for the pull request")
	case len(bc.Checks) == 0, bc.Counts.Pending > 0:
		return Decision{}
	case Green(bc):
		if greens < greenReads {
			return Decision{}
		}
		return Decision{Do: Stop, Reason: "CI is green", Green: true}
	case bc.Counts.Failure == 0:
		return stop("every check was skipped")
	}
	runs, outside := failures(bc.Checks)
	switch {
	case len(runs) == 0:
		return stop("%s: that is not for the agent to fix", outside)
	case l.Tries >= l.Limit:
		return stop("CI still fails after %s", tries(l.Tries))
	}
	return Decision{Do: Repair, Runs: runs}
}

func tries(n int) string {
	if n == 1 {
		return "1 try"
	}
	return fmt.Sprintf("%d tries", n)
}

// failures are the runs whose failure may be the change's own; outside says
// what the first other failed check was.
func failures(checks []github.Check) (runs []Run, outside string) {
	for _, c := range checks {
		if c.State != "failure" {
			continue
		}
		if why := notTheChange(c); why != "" {
			if outside == "" {
				outside = why
			}
			continue
		}
		i := slices.IndexFunc(runs, func(r Run) bool { return r.ID == c.RunID })
		if i < 0 {
			if len(runs) == maxRuns {
				continue // the next push runs it again
			}
			i = len(runs)
			runs = append(runs, Run{ID: c.RunID})
		}
		runs[i].Jobs = append(runs[i].Jobs, c.JobID)
	}
	return runs, outside
}

// notTheChange says why a failed check says nothing about the change, "" when
// it may.
func notTheChange(c github.Check) string {
	name := fmt.Sprintf("%q", c.Name)
	switch {
	case c.RunID == 0 || c.JobID == 0:
		return "the check " + name + " is another service's, whose log Flint cannot read"
	case c.Conclusion == "FAILURE":
		return ""
	case c.Conclusion == "TIMED_OUT":
		return "the check " + name + " ran out of time"
	case c.Conclusion == "ACTION_REQUIRED":
		return "the check " + name + " waits for someone on GitHub"
	case c.Conclusion == "STARTUP_FAILURE":
		return "the check " + name + " did not start"
	}
	return "the check " + name + " was cancelled"
}

// Job is a failed job as the logs tell it.
type Job struct {
	Workflow, Name, Step string
	Lines                []string
}

// runnerSteps are the steps of a job that are the runner's, not the
// workflow's author's, and foreign steps fetch rather than test.
var runnerSteps = []string{"set up job", "initialize containers", "stop containers", "complete job"}
var runnerPrefixes = []string{"post ", "run actions/checkout", "run actions/setup-", "run actions/cache"}

// lostRunner are what GitHub writes when the machine went away, in lower case.
var lostRunner = []string{
	"the runner has received a shutdown signal",
	"lost communication with the server",
	"the operation was canceled",
	"no space left on device",
	"the job was not acquired by runner",
}

// Repairable says why a failed job is not for the agent ("" when it is).
func Repairable(j Job) string {
	step := strings.ToLower(j.Step)
	switch {
	case len(j.Lines) == 0:
		return fmt.Sprintf("GitHub has no log of the failed job %q", j.Name)
	case j.Step == "":
		return fmt.Sprintf("the job %q failed without a failed step", j.Name)
	case slices.Contains(runnerSteps, step), slices.ContainsFunc(runnerPrefixes, func(p string) bool { return strings.HasPrefix(step, p) }):
		return fmt.Sprintf("the job %q failed in the step %q, before or after the project's own", j.Name, j.Step)
	}
	for _, l := range j.Lines {
		l = strings.ToLower(l)
		if slices.ContainsFunc(lostRunner, func(p string) bool { return strings.Contains(l, p) }) {
			return fmt.Sprintf("the runner of the job %q went away", j.Name)
		}
	}
	return ""
}

// volatile is what differs between two runs of one failure: durations,
// counts, line numbers, addresses and hashes. A number that is part of a name
// (TestCase2) stays.
var volatile = regexp.MustCompile(`\b(0x[0-9a-fA-F]+|[0-9a-f]{7,64}|\d[\d.,:]*(ns|µs|ms|s|m|h)?)\b`)

// Signature identifies a failure: the jobs, their steps and their error lines
// in any order, without what changes from run to run.
func Signature(jobs []Job) string {
	var all []string
	for _, j := range jobs {
		lines := slices.DeleteFunc(slices.Clone(j.Lines), func(l string) bool { return !cilog.IsErrorLine(l) })
		if len(lines) == 0 {
			lines = j.Lines
		}
		for _, l := range lines {
			all = append(all, strings.Join([]string{j.Workflow, j.Name, j.Step, strings.TrimSpace(volatile.ReplaceAllString(l, "#"))}, "\x1f"))
		}
	}
	slices.Sort(all)
	sum := sha256.Sum256([]byte(strings.Join(slices.Compact(all), "\n")))
	return hex.EncodeToString(sum[:8])
}

// NeedsUser says which of the files the agent changed are not Flint's to
// push ("" for none): files that run by themselves, and files outside, the
// ones beyond where the task was meant to work.
func NeedsUser(files []git.FileStat, outside []string) string {
	for _, f := range files {
		switch risk.Sensitivity(f.Path, nil) {
		case risk.AreaCI:
			return fmt.Sprintf("the agent changed %s, which decides what CI does: read it and push it yourself", f.Path)
		case risk.AreaTools:
			return fmt.Sprintf("the agent changed %s, which tools and agents run or read: read it and push it yourself", f.Path)
		}
	}
	if len(outside) > 0 {
		return fmt.Sprintf("the agent changed %s, outside where this task was meant to work: read it and push it yourself", outside[0])
	}
	return ""
}

// Delay is the wait before the next read: the setting, half as much again for
// every read in a row that found nothing new or failed, up to eight
// times that or half an hour.
func Delay(pollSeconds, unchanged int) time.Duration {
	d := float64(pollSeconds) * float64(time.Second)
	limit := max(d, min(8*d, float64(30*time.Minute)))
	for range unchanged {
		if d *= 1.5; d >= limit {
			return time.Duration(limit)
		}
	}
	return time.Duration(d)
}
