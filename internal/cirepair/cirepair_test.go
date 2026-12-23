package cirepair

import (
	"strings"
	"testing"
	"time"

	"flint/internal/agenttask"
	"flint/internal/git"
	"flint/internal/github"
)

const (
	head = "1111111111111111111111111111111111111111"
	prev = "2222222222222222222222222222222222222222"
)

var now = time.Unix(1_800_000_000, 0)

func loop(edit func(*agenttask.CIRepair)) agenttask.CIRepair {
	l := agenttask.CIRepair{State: agenttask.RepairWatching, Limit: 3, Head: head, Previous: prev, Since: now.Add(-time.Minute).Unix()}
	if edit != nil {
		edit(&l)
	}
	return l
}

func check(name, state, conclusion string, run, job int64) github.Check {
	return github.Check{Name: name, State: state, Conclusion: conclusion, RunID: run, JobID: job}
}

func read(checks ...github.Check) github.BranchChecks {
	bc := github.BranchChecks{PR: &github.PullRequestRef{Number: 1, State: "OPEN", HeadSHA: head}, Checks: checks}
	for _, c := range checks {
		switch c.State {
		case "failure":
			bc.Counts.Failure++
		case "pending":
			bc.Counts.Pending++
		case "success":
			bc.Counts.Success++
		case "skipped":
			bc.Counts.Skipped++
		}
	}
	return bc
}

func TestNext(t *testing.T) {
	ok := check("lint", "success", "SUCCESS", 5, 50)
	bad := check("test", "failure", "FAILURE", 5, 51)
	with := func(bc github.BranchChecks, edit func(*github.PullRequestRef)) github.BranchChecks {
		edit(bc.PR)
		return bc
	}
	for name, tc := range map[string]struct {
		loop   func(*agenttask.CIRepair)
		read   github.BranchChecks
		greens int
		do     Do
		reason string
		green  bool
		runs   int
	}{
		"no pull request":     {read: github.BranchChecks{}, do: Stop, reason: "no pull request"},
		"merged":              {read: with(read(bad), func(p *github.PullRequestRef) { p.State = "MERGED" }), do: Stop, reason: "is merged"},
		"closed":              {read: with(read(bad), func(p *github.PullRequestRef) { p.State = "CLOSED" }), do: Stop, reason: "is closed"},
		"another head":        {read: with(read(bad), func(p *github.PullRequestRef) { p.HeadSHA = strings.Repeat("3", 40) }), do: Stop, reason: "someone pushed"},
		"the old head, early": {read: with(read(bad), func(p *github.PullRequestRef) { p.HeadSHA = prev }), do: Wait},
		"the old head, late": {
			loop: func(l *agenttask.CIRepair) { l.Since = now.Add(-headLag - time.Second).Unix() },
			read: with(read(bad), func(p *github.PullRequestRef) { p.HeadSHA = prev }), do: Stop, reason: "someone pushed",
		},
		"no checks yet":               {read: read(), do: Wait},
		"no checks at all":            {loop: func(l *agenttask.CIRepair) { l.Since = now.Add(-time.Hour).Unix() }, read: read(), do: Stop, reason: "no check ran"},
		"running although one failed": {read: read(bad, check("e2e", "pending", "", 5, 52)), do: Wait},
		"running for a day": {
			loop: func(l *agenttask.CIRepair) { l.Since = now.Add(-24 * time.Hour).Unix() },
			read: read(check("e2e", "pending", "", 5, 52)), do: Stop, reason: "did not finish",
		},
		"green once":      {read: read(ok), greens: 1, do: Wait},
		"green twice":     {read: read(ok), greens: 2, do: Stop, reason: "green", green: true},
		"all skipped":     {read: read(check("x", "skipped", "SKIPPED", 5, 50)), do: Stop, reason: "skipped"},
		"failed":          {read: read(ok, bad), do: Repair, runs: 1},
		"fail-fast":       {read: read(bad, check("test 2", "failure", "CANCELLED", 5, 53)), do: Repair, runs: 1},
		"four runs":       {read: read(bad, check("a", "failure", "FAILURE", 6, 1), check("b", "failure", "FAILURE", 7, 1), check("c", "failure", "FAILURE", 8, 1)), do: Repair, runs: 3},
		"cancelled":       {read: read(check("test", "failure", "CANCELLED", 5, 53)), do: Stop, reason: "was cancelled"},
		"timed out":       {read: read(check("test", "failure", "TIMED_OUT", 5, 53)), do: Stop, reason: "ran out of time"},
		"did not start":   {read: read(check("test", "failure", "STARTUP_FAILURE", 5, 53)), do: Stop, reason: "did not start"},
		"needs a person":  {read: read(check("test", "failure", "ACTION_REQUIRED", 5, 53)), do: Stop, reason: "waits for someone"},
		"another service": {read: read(check("deploy", "failure", "", 0, 0)), do: Stop, reason: "another service"},
		"limit reached":   {loop: func(l *agenttask.CIRepair) { l.Tries = 3 }, read: read(bad), do: Stop, reason: "after 3 tries"},
	} {
		t.Run(name, func(t *testing.T) {
			d := Next(loop(tc.loop), tc.read, tc.greens, now)
			if d.Do != tc.do || !strings.Contains(d.Reason, tc.reason) || d.Green != tc.green || len(d.Runs) != tc.runs {
				t.Errorf("Next = %+v", d)
			}
			if (d.Reason != "") != (d.Do == Stop) {
				t.Errorf("a stop needs a reason, nothing else has one: %+v", d)
			}
		})
	}
}

func TestRepairable(t *testing.T) {
	lines := []string{"--- FAIL: TestX", "FAIL"}
	for name, tc := range map[string]struct {
		job  Job
		want string
	}{
		"a test":         {Job{Name: "test", Step: "go test", Lines: lines}, ""},
		"no log":         {Job{Name: "test", Step: "go test"}, "no log"},
		"no step":        {Job{Name: "test", Lines: lines}, "without a failed step"},
		"set up":         {Job{Name: "test", Step: "Set up job", Lines: lines}, "before or after"},
		"checkout":       {Job{Name: "test", Step: "Run actions/checkout@v4", Lines: lines}, "before or after"},
		"cache save":     {Job{Name: "test", Step: "Post Run actions/cache@v4", Lines: lines}, "before or after"},
		"runner lost":    {Job{Name: "test", Step: "go test", Lines: []string{"ok", "The runner has received a shutdown signal. This can happen when…"}}, "went away"},
		"runner stopped": {Job{Name: "test", Step: "go test", Lines: []string{"##[error]The operation was canceled."}}, "went away"},
	} {
		got := Repairable(tc.job)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestSignature(t *testing.T) {
	job := func(lines ...string) []Job {
		return []Job{{Workflow: "CI", Name: "test", Step: "go test", Lines: lines}}
	}
	base := Signature(job("=== RUN TestA", "--- FAIL: TestA (0.02s)", "    a_test.go:41: got 3", "ok other 1.2s"))
	for name, same := range map[string][]Job{
		"another duration": job("=== RUN TestA", "--- FAIL: TestA (1.40s)", "    a_test.go:41: got 3", "ok other 9.9s"),
		"another line":     job("--- FAIL: TestA (0.02s)", "    a_test.go:44: got 3"),
		"another order":    job("    a_test.go:41: got 3", "--- FAIL: TestA (0.02s)"),
	} {
		if Signature(same) != base {
			t.Errorf("%s: another signature", name)
		}
	}
	for name, other := range map[string][]Job{
		"another test":     job("--- FAIL: TestB (0.02s)", "    a_test.go:41: got 3"),
		"a numbered test":  job("--- FAIL: TestA2 (0.02s)", "    a_test.go:41: got 3"),
		"one more failure": job("--- FAIL: TestA (0.02s)", "    a_test.go:41: got 3", "--- FAIL: TestB (0.02s)"),
		"another step":     {{Workflow: "CI", Name: "test", Step: "go vet", Lines: []string{"--- FAIL: TestA (0.02s)", "    a_test.go:41: got 3"}}},
	} {
		if Signature(other) == base {
			t.Errorf("%s: the same signature", name)
		}
	}
	if Signature(job("nothing looks like an error")) == Signature(job("something else entirely")) {
		t.Error("without error lines the whole excerpt counts")
	}
}

func TestNeedsUser(t *testing.T) {
	files := func(paths ...string) (out []git.FileStat) {
		for _, p := range paths {
			out = append(out, git.FileStat{Path: p})
		}
		return out
	}
	for name, tc := range map[string]struct {
		files   []git.FileStat
		outside []string
		want    string
	}{
		"code":         {files("a.go", "a_test.go", "go.mod"), nil, ""},
		"a workflow":   {files("a.go", ".github/workflows/ci.yml"), nil, "decides what CI does"},
		"an action":    {files(".github/actions/setup/action.yml"), nil, "decides what CI does"},
		"a hook":       {files(".husky/pre-push"), nil, "tools and agents"},
		"instructions": {files("docs/CLAUDE.md"), nil, "tools and agents"},
		"out of scope": {files("a.go", "web/b.ts"), []string{"web/b.ts"}, "web/b.ts, outside"},
	} {
		got := NeedsUser(tc.files, tc.outside)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestDelay(t *testing.T) {
	for _, tc := range []struct {
		poll, unchanged int
		want            time.Duration
	}{
		{30, 0, 30 * time.Second},
		{30, 1, 45 * time.Second},
		{30, 1000, 4 * time.Minute},
		{3600, 5, time.Hour}, // never sooner than the user's interval
	} {
		if got := Delay(tc.poll, tc.unchanged); got != tc.want {
			t.Errorf("Delay(%d, %d) = %s, want %s", tc.poll, tc.unchanged, got, tc.want)
		}
	}
}
