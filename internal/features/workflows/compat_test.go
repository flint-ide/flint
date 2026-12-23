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
// keys parallel, artifacts and if were added, and taken again (prompts only) when the step
// instruction gained the rules of a step's turn and a reviewer's tools (and again when
// a reviewer's git moved to Flint's review tools), and again when the built-ins got their model tiers
// (TestBuiltinTiers pins the only difference), and again when records gained SentBack, Duration and
// Started (the old hashes were reproduced with those fields left out of the JSON: nothing else moved), and
// again when the built-ins got their Test step (TestBuiltinShapes; the example's hash did not move).
var compatGolden = map[string]string{
	"bug-fix": "577f42378d06332fee697f57c4db161121ee55ac0d4962a6dbe720feefdd8ca1",
	"feature": "a48528a461820cb43a04af8257d0335b94362e101a0f83728a31c434298d84a2",
	"example": "f6fabda712d1abbe880700815df1a62b99302de49380c10522d01ed884f82573",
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

// TestBuiltinTiers pins the built-ins' model choice: the plan, the
// reproduction and the review decide whether the work is right (strong),
// implementing a written plan is the bulk of the tokens (balanced).
func TestBuiltinTiers(t *testing.T) {
	list, problems := Builtins()
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	want := map[string]map[string]string{
		"feature": {"plan": "strong", "implement": "balanced", "review": "strong", "approve": ""},
		"bug-fix": {"reproduce": "strong", "fix": "balanced", "review": "strong", "approve": ""},
	}
	for _, w := range list {
		tiers, ok := want[w.Name]
		if !ok {
			continue
		}
		for _, s := range w.Steps {
			if s.Model != tiers[s.ID] {
				t.Errorf("%s/%s: model %q, want %q", w.Name, s.ID, s.Model, tiers[s.ID])
			}
		}
	}
}
