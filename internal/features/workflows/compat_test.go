package workflows

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

// compatTrace is everything a workflow without the keys parallel,
// artifacts and if shows of itself: its resolved steps, and a run taken
// through its usual paths (each prompt, the run after every transition). Its
// hash was taken before those keys existed (compatGolden), so a change that
// alters what such a workflow does fails here.
func compatTrace(t *testing.T, w Workflow, find func(string) (Workflow, bool)) string {
	t.Helper()
	steps, err := Resolve(w, find)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	put := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		h.Write(raw)
		h.Write([]byte{'\n'})
	}
	put(steps)
	now := int64(100)
	tick := func() int64 { now++; return now }
	// A run where every check fails once (sent back), then passes.
	r := NewRun("0123456789abcdef", w.Name, steps, "Add a --verbose flag", "claude", "/repo", tick())
	r.Task = "0000000000000001"
	failedOnce := map[int]bool{}
	for guard := 0; !r.Over() && guard < 200; guard++ {
		if _, ok := r.Next(); ok {
			r = r.Started(tick())
		}
		put(r)
		if r.State == StateWaiting {
			r, err = r.Approve(tick())
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		step := r.Steps[r.Current]
		if step.Kind == KindAgent || step.Kind == KindReview {
			put(StepPrompt(r, true))
		}
		if step.OnFail != "" && !failedOnce[r.Current] {
			failedOnce[r.Current] = true
			r = r.Failed("it exited with code 1", "FAIL: TestX", true, 3, tick())
			continue
		}
		r = r.Passed("RESULT: DONE", tick())
	}
	put(r)
	// The user's actions on a failed step.
	f := NewRun("0123456789abcdef", w.Name, steps, "Fix it", "", "/repo", tick()).Started(tick())
	f = f.Passed("RESULT: DONE", tick())
	f = f.Started(tick())
	f = f.Failed("The agent could not finish this step.", "RESULT: BLOCKED", false, 3, tick())
	put(f)
	for _, act := range []func(Run, int64) (Run, error){Run.Retry, Run.Skip} {
		next, err := act(f, tick())
		put(next)
		put(err != nil)
	}
	put(f.Interrupted(tick()))
	stopped, _ := f.Stop("", tick())
	put(stopped)
	put(f.Held(LimitAgent, "usage limit reached", 0, tick()))
	put(f.Fallback("codex", tick()))
	put(Actions(f))
	return hex.EncodeToString(h.Sum(nil))
}

// compatGolden are compatTrace's hashes of the built-ins and the design's example, taken before the
// keys parallel, artifacts and if were added.
var compatGolden = map[string]string{
	"bug-fix": "c488f9319eea48a5e4c2956674bcf8a33633966832a29bd56e58c5491241a2a6",
	"feature": "21b6221dd7c399e8019eb0f6ab1b7da1dc31c809a0b80e0f44dca71d2b99ea2d",
	"example": "2dfc9e02277faae3ffff073e0effa5a3be9198a6e1cc64c69e9fe47dcd91d38d",
}

func TestBuiltinsBehaveAsBefore(t *testing.T) {
	list, problems := Builtins()
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	example, err := Parse("example", []byte(designExample))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range append(list, example) {
		got := compatTrace(t, w, Find(list))
		if want, ok := compatGolden[w.Name]; !ok || got != want {
			t.Errorf("%s: trace %s, want %s", w.Name, got, want)
		}
	}
}
