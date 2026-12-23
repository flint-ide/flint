package away

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/progress"
	"flint/internal/usage"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "core.autocrlf=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	write(t, dir, "a.txt", "1\n2\n3\n")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "x")
	return dir
}

var (
	left = time.Unix(1000, 0)
	back = left.Add(10 * time.Minute)
	test = progress.Call{Kind: as.ToolExecute, Title: "Run: go test ./x", Input: "go test ./x"}
)

func TestSinceChat(t *testing.T) {
	dir := repo(t)
	write(t, dir, "before.txt", "the user's own\n")
	l := Leave(left, usage.Totals{CostUSD: 1, InputTokens: 100})
	l.Read(t.Context(), func(context.Context) []string { return []string{dir, filepath.Join(dir, "gone")} })
	l.Wait(t.Context())
	write(t, dir, "a.txt", "1\n2\nthree\nfour\n")
	gitIn(t, dir, "add", "a.txt")
	gitIn(t, dir, "commit", "-q", "-m", "y")
	write(t, dir, "new.txt", "x\n")
	l.TurnEnded()
	l.TurnEnded()
	bad := test
	bad.Failed, bad.Output = true, "--- FAIL: TestLimit (0.01s)\n    a_test.go:1: x\nFAIL"
	l.Called(test)
	l.Called(bad)
	got := l.Since(t.Context(), back, usage.Totals{CostUSD: 1.25, InputTokens: 400, OutputTokens: 50}, nil)
	want := &Since{
		From: left.UnixMilli(), Turns: 2, Steps: []Step{}, FileCount: 2, Added: 3, Deleted: 1,
		Files: []File{{"a.txt", 2, 1, true}, {"new.txt", 1, 0, true}},
		Tests: Tests{Runs: 2, Failed: true, Names: []string{"TestLimit"}}, Tokens: 350, CostUSD: 0.25,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestNothingWorthSaying(t *testing.T) {
	dir := repo(t)
	for name, tc := range map[string]struct {
		after time.Duration
		do    func(l *Left)
		steps []Step
		say   bool
	}{
		"back at once":                       {time.Second, (*Left).TurnEnded, nil, false},
		"nothing happened":                   {time.Hour, func(*Left) {}, nil, false},
		"only read":                          {time.Hour, func(l *Left) { l.Called(progress.Call{Kind: as.ToolRead, Title: "Read a"}) }, nil, false},
		"a file the user changed themselves": {time.Hour, func(*Left) { write(t, dir, "mine.txt", "x\n") }, nil, false},
		"a turn":                             {time.Hour, (*Left).TurnEnded, nil, true},
		"a test run in a turn that goes on":  {time.Hour, func(l *Left) { l.Called(test) }, nil, true},
		"a step":                             {time.Hour, func(*Left) {}, []Step{{Title: "Plan"}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			l := Leave(left, usage.Totals{})
			l.Read(t.Context(), func(context.Context) []string { return []string{dir} })
			l.Wait(t.Context())
			tc.do(l)
			if got := l.Since(t.Context(), left.Add(tc.after), usage.Totals{}, tc.steps); (got != nil) != tc.say {
				t.Errorf("got %+v", got)
			}
		})
	}
}

// A chat that nobody told to read (no turn since) still answers.
func TestSinceWithoutARead(t *testing.T) {
	l := Leave(left, usage.Totals{})
	l.Called(test)
	if got := l.Since(t.Context(), back, usage.Totals{}, nil); got == nil || got.FileCount != 0 {
		t.Errorf("got %+v", got)
	}
}

// A cost that was an estimate during a turn is replaced by the agent's own:
// the difference counts what was spent, not each kind for itself.
func TestSinceCost(t *testing.T) {
	l := Leave(left, usage.Totals{CostUSD: 1, EstimatedUSD: 0.5})
	l.TurnEnded()
	if got := l.Since(t.Context(), back, usage.Totals{CostUSD: 1.75}, nil); got.CostUSD != 0.25 || got.Estimated {
		t.Errorf("settled: %+v", got)
	}
	if got := l.Since(t.Context(), back, usage.Totals{CostUSD: 1}, nil); got.CostUSD != 0 {
		t.Errorf("never less than nothing: %+v", got)
	}
}

func TestListIsBounded(t *testing.T) {
	var s List
	for i := range 2 * maxLeft {
		s.Set(fmt.Sprint(i), Leave(left, usage.Totals{}))
	}
	if len(s.left) != maxLeft || len(s.ids) != maxLeft || s.Get("0") != nil || s.Get(fmt.Sprint(2*maxLeft-1)) == nil {
		t.Errorf("%d kept: %v", len(s.left), s.ids)
	}
	last := fmt.Sprint(2*maxLeft - 1)
	if s.Take(last) == nil || s.Take(last) != nil || len(s.ids) != maxLeft-1 {
		t.Error("taken once")
	}
}
