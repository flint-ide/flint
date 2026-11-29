package workflows

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"flint/internal/agent"
	"flint/internal/feature"
	"flint/internal/usage"
)

func TestStepModelsReachTheStepChats(t *testing.T) {
	f := newFixture(t)
	v := f.start("feature")
	if got := f.e.taskChatModel(feature.TaskStart{Origin: originPrefix + v.ID, TaskID: v.Task}); got.Model != "strong" || got.From != agent.FromStep {
		t.Errorf("the first step's model = %+v, want strong", got)
	}
	f.taskChat(v.ID, "task-chat-"+v.ID)
	f.finishFirst(v.ID, "RESULT: DONE")
	f.finishChat(v.ID, 1, "RESULT: DONE")
	r := f.finishChat(v.ID, 2, "RESULT: PASS")
	calls := f.h.StepChats()
	if len(calls) != 2 || calls[0].Model != "balanced" || calls[1].Model != "strong" || !calls[1].Reviewer {
		t.Fatalf("step chats = %+v", calls)
	}
	if r.Records[0].Model != "strong" || r.Records[1].Model != "balanced" || r.Records[1].ModelFrom != agent.FromStep || r.Records[3].Model != "" {
		t.Errorf("records = %+v", r.Records)
	}
	if len(r.Chats) != 3 || r.Chats[1].Step != "implement" || r.Chats[1].Model != "balanced" {
		t.Errorf("chats = %+v", r.Chats)
	}
	view := runView(r, "")
	if view.Steps[1].Model != "balanced" || view.Steps[1].ModelUsed != "balanced" || view.Steps[3].Model != "" {
		t.Errorf("view = %+v", view.Steps)
	}
}

func TestUseStepModelsOffLeavesEveryChatOnTheAgentsModel(t *testing.T) {
	f := newFixture(t)
	f.settings(base(func(s *Settings) { s.UseStepModels = false }))
	v := f.start("feature")
	if got := f.e.taskChatModel(feature.TaskStart{Origin: originPrefix + v.ID, TaskID: v.Task}); got.Model != "" {
		t.Errorf("the first step's model = %+v, want none", got)
	}
	f.taskChat(v.ID, "task-chat-"+v.ID)
	f.finishFirst(v.ID, "RESULT: DONE")
	f.finishChat(v.ID, 1, "RESULT: DONE")
	for _, c := range f.h.StepChats() {
		if c.Model != "" || c.Engine != "" {
			t.Errorf("a step chat got a model with the setting off: %+v", c)
		}
	}
	models, err := f.api.StepModels(f.root, "feature", "")
	if err != nil || len(models) != 3 || !models[0].Off || models[0].Model != "" {
		t.Errorf("StepModels = %+v, %v", models, err)
	}
}

func TestStepModelNotApplyingIsLeftOut(t *testing.T) {
	f := newFixture(t)
	f.h.SetChatModel(func(agent, _, model string) (feature.ModelChoice, error) {
		return feature.ModelChoice{Agent: agent, Engine: "codex", From: "settings", Note: model + " has no model on codex"}, nil
	})
	v := f.start("feature")
	f.taskChat(v.ID, "task-chat-"+v.ID)
	f.finishFirst(v.ID, "RESULT: DONE")
	f.finishChat(v.ID, 1, "RESULT: DONE")
	if c := f.h.StepChats()[0]; c.Model != "" {
		t.Errorf("an unmapped tier started a model: %+v", c)
	}
}

func TestModelNameNeedsAnAgentOnOneEngine(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.root+"/.flint/workflows/pinned.md", "## Plan\nagent: claude\nmodel: claude-haiku-4-5\n\nPlan it.\n")
	f.h.SetChatModel(func(agent, _, model string) (feature.ModelChoice, error) {
		if model != "" && !agent2tier(model) && agent == "codex" {
			return feature.ModelChoice{}, errors.New("model " + model + " needs an agent that runs on one engine")
		}
		return feature.ModelChoice{Agent: agent, Engine: agent, Model: model, From: "step"}, nil
	})
	if _, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "pinned", Description: "x"}); err != nil {
		t.Fatalf("a name with a pinned agent: %v", err)
	}
	f.h.SetChatModel(func(string, string, string) (feature.ModelChoice, error) {
		return feature.ModelChoice{}, errors.New("model x needs an agent that runs on one engine")
	})
	_, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "pinned", Description: "x"})
	if err == nil || !strings.Contains(err.Error(), "step Plan: model x needs an agent") {
		t.Errorf("err = %v", err)
	}
	// A tier never refuses a start, and a refusing host is not asked.
	if _, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "feature", Description: "x"}); err != nil {
		t.Errorf("tiers refused a start: %v", err)
	}
}

func agent2tier(m string) bool { return agent.IsTier(m) }

func TestRunChatsAreBoundedAndEveryAttemptIsKept(t *testing.T) {
	r := NewRun("0123456789abcdef", "w", []Step{{ID: "a", Title: "A", Kind: KindAgent}}, "x", "claude", "/repo", 1)
	r.Task = "0123456789abcdef"
	r = r.withModel(0, "opus", agent.FromStep).withChat(0, "c1").withChat(0, "c1").withChat(0, "c2")
	if len(r.Chats) != 2 || r.Chats[0].Model != "opus" {
		t.Fatalf("chats = %+v", r.Chats)
	}
	for i := range MaxChats + 5 {
		r = r.withChat(0, "x"+strconv3(i))
	}
	if len(r.Chats) != MaxChats || !r.ChatsCut {
		t.Errorf("%d chats, cut %v", len(r.Chats), r.ChatsCut)
	}
	if err := validRun(r); err != nil {
		t.Errorf("a run with its chats is invalid: %v", err)
	}
}

func strconv3(i int) string {
	return string(rune('a'+i/100)) + string(rune('a'+i/10%10)) + string(rune('a'+i%10))
}

func TestStoredRunWithoutModelsValidates(t *testing.T) {
	r := NewRun("0123456789abcdef", "w", []Step{{ID: "a", Title: "A", Kind: KindAgent}}, "x", "claude", "/repo", 1)
	r.Task = "0123456789abcdef"
	if err := validRun(r); err != nil || r.Chats != nil || r.Records[0].Model != "" {
		t.Errorf("run = %+v, %v", r, err)
	}
	r.Records[0].Model = "--bad"
	if validRun(r) == nil {
		t.Error("a flag as the model of a record is valid")
	}
}

func totals(in, out int64, cost, est float64) usage.Totals {
	return usage.Totals{InputTokens: in, OutputTokens: out, CostUSD: cost, EstimatedUSD: est, Turns: 1}
}

func TestRunCost(t *testing.T) {
	steps := []Step{{ID: "plan", Title: "Plan", Kind: KindAgent}, {ID: "impl", Title: "Implement", Kind: KindAgent}, {ID: "test", Title: "Test", Kind: KindScript, Run: "t"}}
	r := NewRun("0123456789abcdef", "w", steps, "x", "claude", "/repo", 1)
	r = r.withChat(0, "p1").withChat(1, "i1").withChat(1, "i2") // implement took two attempts
	u := usage.TaskUsage{
		Chats: map[string]usage.Totals{
			"p1": totals(100, 10, 1, 0), "i1": totals(200, 20, 0, 0.5), "i2": totals(300, 30, 2, 0),
			"user": totals(5, 5, 0.25, 0), // a chat the user opened in the worktree
		},
		ChatModels: map[string][]string{"p1": {"opus"}, "i1": {"sonnet"}, "i2": {"sonnet", "haiku"}},
		Total:      totals(605, 65, 3.25, 0.5),
		Estimated:  true,
	}
	got := runCost(r, u)
	if len(got.Steps) != 2 || got.Steps[0].Step != "plan" || got.Steps[1].Step != "impl" {
		t.Fatalf("steps = %+v", got.Steps)
	}
	impl := got.Steps[1]
	if impl.Totals.InputTokens != 500 || impl.Totals.Spent() != 2.5 || !impl.Estimated || impl.Chats != 2 || !slices.Equal(impl.Models, []string{"sonnet", "haiku"}) {
		t.Errorf("implement = %+v", impl)
	}
	if got.Steps[0].Estimated || got.Steps[0].Totals.CostUSD != 1 {
		t.Errorf("plan = %+v", got.Steps[0])
	}
	if got.Other.InputTokens != 5 || got.Other.CostUSD != 0.25 || got.Other.EstimatedUSD != 0 {
		t.Errorf("other = %+v", got.Other)
	}
	if got.Total.InputTokens != 605 || !got.Estimated || got.Unpriced || got.Partial {
		t.Errorf("total = %+v", got)
	}
	// A run that forgot its oldest chats says so.
	r.ChatsCut = true
	if !runCost(r, u).Partial {
		t.Error("a cut run is not partial")
	}
	// A run stored before Run.Chats existed: the records' latest chats.
	old := NewRun("0123456789abcdef", "w", steps, "x", "claude", "/repo", 1)
	old.Records[0].Chat, old.Records[1].Chat = "p1", "i2"
	if got := runCost(old, u); len(got.Steps) != 2 || got.Steps[1].Totals.InputTokens != 300 || got.Other.InputTokens != 205 {
		t.Errorf("old run = %+v", got)
	}
	// Nothing used: empty lists, not nil.
	if got := runCost(r, usage.TaskUsage{}); got.Steps == nil || got.Total.Tokens() != 0 {
		t.Errorf("empty = %+v", got)
	}
}

func TestAPIRunCostAndCLIText(t *testing.T) {
	f := newFixture(t)
	v := f.start("feature")
	f.taskChat(v.ID, "task-chat-"+v.ID)
	f.finishFirst(v.ID, "RESULT: DONE")
	f.h.SetTaskUsage(v.Task, usage.TaskUsage{
		Chats:      map[string]usage.Totals{"task-chat-" + v.ID: totals(412000, 38000, 0, 3.1)},
		ChatModels: map[string][]string{"task-chat-" + v.ID: {"claude-opus-4"}},
		Total:      totals(412000, 38000, 0, 3.1), Estimated: true,
	})
	cost, err := f.api.RunCost(v.ID)
	if err != nil || len(cost.Steps) < 1 || cost.Steps[0].Step != "plan" || cost.Steps[0].Totals.InputTokens != 412000 {
		t.Fatalf("cost = %+v, %v", cost, err)
	}
	if _, err := f.api.RunCost("nope"); err == nil {
		t.Error("an unknown run has a cost")
	}
	view, _ := f.api.viewOf(v.ID)
	text := costText(view, cost)
	for _, want := range []string{"Cost:", "Plan", "claude-opus-4", "in 412k, out 38k, ~$3.10", "Total", "~ marks an estimate"} {
		if !strings.Contains(text, want) {
			t.Errorf("cost text lacks %q:\n%s", want, text)
		}
	}
	if costText(view, RunCost{}) != "" {
		t.Error("nothing spent printed a cost")
	}
	for _, c := range []struct {
		t    usage.Totals
		want string
	}{
		{totals(1, 2, 0, 0), "in 1, out 2, $0.00"},
		{totals(1500000, 2000, 1.5, 0), "in 1.5M, out 2k, $1.50"},
		{totals(1, 2, 1, 0.5), "in 1, out 2, ~$1.50"},
	} {
		if got := totalsText(c.t); got != c.want {
			t.Errorf("totalsText = %q, want %q", got, c.want)
		}
	}
}
