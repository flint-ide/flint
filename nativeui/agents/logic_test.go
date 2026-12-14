package agents

import (
	"reflect"
	"strings"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/usage"
)

func run(events ...as.Event) *Chat {
	c := &Chat{}
	for _, e := range events {
		c.Apply(e)
	}
	return c
}

type itemSummary struct {
	Type ItemType
	Text string
}

func summary(c *Chat) []itemSummary {
	var out []itemSummary
	for _, it := range c.Items {
		out = append(out, itemSummary{it.Type, it.Text()})
	}
	return out
}

func TestReducerStreamsChunksIntoMessages(t *testing.T) {
	c := run(
		as.Event{Kind: as.KindMessageChunk, Text: "Hel"},
		as.Event{Kind: as.KindMessageChunk, Text: "lo"},
		as.Event{Kind: as.KindThoughtChunk, Text: "hmm"},
		as.Event{Kind: as.KindMessageChunk, Text: "!"},
		as.Event{Kind: as.KindNotice, Text: "refused"},
		as.Event{Kind: as.KindError},
		as.Event{Kind: as.KindUserMessage, Text: "mine"}, // our own echo: nothing new
		as.Event{Kind: as.KindUserMessage, Text: "review", Origin: &as.Origin{Agent: "claude", Role: "lead"}},
	)
	want := []itemSummary{{ItemAssistant, "Hello"}, {ItemThought, "hmm"}, {ItemAssistant, "!"}, {ItemError, "refused"},
		{ItemError, "Unknown error"}, {ItemUser, "review"}}
	if got := summary(c); !reflect.DeepEqual(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	if c.Items[5].From != "claude (lead)" {
		t.Errorf("from %q", c.Items[5].From)
	}
}

func TestReducerMergesToolUpdatesAndSettles(t *testing.T) {
	c := run(
		as.Event{Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: "t1", Title: "Run: go test", Kind: "execute", Status: "pending", Input: "go test"}},
		as.Event{Kind: as.KindToolCallUpdate, ToolCall: &as.ToolCall{ID: "t1", Status: "completed", Output: "ok"}},
		as.Event{Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: "t2", Kind: "edit", Status: "in_progress", Paths: []string{"/p/b.go"}}},
		as.Event{Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "r1"}},
		as.Event{Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "r2"}},
		as.Event{Kind: as.KindPermissionSettled, RequestID: "r1"},
	)
	got := c.Items[0].Call
	if want := (as.ToolCall{ID: "t1", Title: "Run: go test", Kind: "execute", Status: "completed", Input: "go test", Output: "ok"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("merged %+v", got)
	}
	if !c.Items[2].Settled || c.Items[3].Settled || !c.HasOpenQuestion() {
		t.Fatal("settled flags wrong")
	}
	c.Apply(as.Event{Kind: as.KindTurnStart})
	c.Apply(as.Event{Kind: as.KindTurnEnd, StopReason: "cancelled"})
	if c.Busy || c.HasOpenQuestion() || c.Items[1].Call.Status != StoppedToolStatus {
		t.Fatalf("a cancelled turn must settle: busy %v open %v status %q", c.Busy, c.HasOpenQuestion(), c.Items[1].Call.Status)
	}
	if got := c.EditedFiles(); !reflect.DeepEqual(got, []string{"/p/b.go"}) {
		t.Errorf("edited %v", got)
	}
}

func TestReducerUsageAndPlan(t *testing.T) {
	c := &Chat{}
	c.AddUserMessage("fix it", []as.Attachment{{Path: "/p/a.go"}})
	if !c.Busy {
		t.Fatal("a sent message makes the chat busy")
	}
	c.Apply(as.Event{Kind: as.KindPlan, Plan: []as.PlanEntry{{Content: "read", Status: "completed"}}})
	c.Apply(as.Event{Kind: as.KindUsage, Usage: &as.Usage{InputTokens: 100, OutputTokens: 10, CostUSD: 0.01, ContextTokens: 90, ContextWindow: 1000}})
	c.Apply(as.Event{Kind: as.KindTurnEnd, StopReason: "end_turn"})
	c.Apply(as.Event{Kind: as.KindUsage, Usage: &as.Usage{InputTokens: 250, OutputTokens: 20, CostUSD: 0.02}})
	c.Apply(as.Event{Kind: as.KindTurnEnd})
	c.Apply(as.Event{Kind: as.KindTurnEnd})
	want := Totals{InputTokens: 350, OutputTokens: 30, CostUSD: 0.03, ContextTokens: 90, ContextWind: 1000}
	if c.Totals.InputTokens != want.InputTokens || c.Totals.ContextTokens != 90 || c.Totals.ContextWind != 1000 {
		t.Fatalf("totals %+v", c.Totals)
	}
	last := c.Items[len(c.Items)-1]
	if last.Type != ItemEnd || last.Usage != nil {
		t.Fatal("a turn without usage must not repeat the last turn's")
	}
	if len(c.Plan) != 1 || c.Totals.ContextPercent() != 9 {
		t.Errorf("plan %v percent %d", c.Plan, c.Totals.ContextPercent())
	}
	c.AnswerPermission("x", "y") // no such request: nothing breaks
}

func TestFormats(t *testing.T) {
	for _, tt := range []struct {
		n    float64
		want string
	}{{999, "999"}, {1234, "1.2k"}, {12345, "12k"}, {1_500_000, "1.5M"}} {
		if got := FormatTokens(tt.n); got != tt.want {
			t.Errorf("FormatTokens(%v) = %q", tt.n, got)
		}
	}
	if FormatCost(0.42) != "$0.420" || FormatCost(1.2) != "$1.20" {
		t.Error("FormatCost")
	}
	if grouped(1234567) != "1,234,567" || grouped(12) != "12" {
		t.Error("grouped")
	}
	if got := UsageLine(&as.Usage{InputTokens: 10, OutputTokens: 5, CostUSD: 0.01}, "max_tokens"); got != "max tokens · 15 tokens · $0.010" {
		t.Errorf("UsageLine %q", got)
	}
	if UsageLine(nil, "end_turn") != "" {
		t.Error("an ordinary end without usage shows nothing")
	}
	p := &as.Profile{Tools: []string{"read", "web"}, AutoApprove: []string{}, MaxTurns: 20, DailyUSD: 3}
	if got := ProfileSummary(p); got != "read-only · no commands · asks for everything · 20 turns · $3/day" {
		t.Errorf("ProfileSummary %q", got)
	}
	if got := ProfileSummary(&as.Profile{Scope: []string{"internal/api/**"}, DailyTokens: 2_000_000}); got != "edit tools: internal/api/** (commands not scoped) · 2M tokens/day" {
		t.Errorf("ProfileSummary %q", got)
	}
	tot := usage.Totals{InputTokens: 1000, OutputTokens: 234, CostUSD: 1.2, EstimatedUSD: 0.4, Turns: 2}
	if CostLabel(tot) != "$1.20 + ~$0.400 est." || TotalsLabel(usage.Totals{InputTokens: 5}) != "5 tokens" {
		t.Errorf("CostLabel %q", CostLabel(tot))
	}
	if !strings.Contains(TotalsTooltip(tot), "Turns: 2") {
		t.Error("TotalsTooltip")
	}
	if got := BarHeights([]float64{0, 1, 100}); !reflect.DeepEqual(got, []float64{0, 2, 100}) {
		t.Errorf("BarHeights %v", got)
	}
	if ShortDay("2026-11-01") != "Nov 1" || ShortDay("x") != "x" || ProjectName("/a/b") != "b" {
		t.Error("ShortDay/ProjectName")
	}
	al := usage.Alert{Scope: "agent", Key: "agent/reviewer", Kind: "tokens", Limit: 2000, Spent: 2500}
	if got := AlertText(al, ""); got != "Daily budget of reviewer reached: 2.5k of 2.0k tokens" {
		t.Errorf("AlertText %q", got)
	}
	if !IsPaused([]usage.Alert{al}, false) || IsPaused([]usage.Alert{{Scope: "day"}}, false) {
		t.Error("IsPaused")
	}
	if CutTurnsNote(1) == "" || CutTurnsNote(0) != "" {
		t.Error("CutTurnsNote")
	}
}

func TestRowsOrderAndStates(t *testing.T) {
	busy := &Chat{Busy: true}
	waiting := &Chat{Busy: true, Items: []*Item{{Type: ItemPermission}}}
	done := run(as.Event{Kind: as.KindTurnEnd, StopReason: "end_turn"})
	failed := run(as.Event{Kind: as.KindTurnEnd, StopReason: "error"})
	first := &Chat{}
	first.AddUserMessage("  fix   the\nlogin  ", nil)
	rows := Rows(ListInput{
		Chats: []ChatInput{
			{ID: "a", Agent: "claude", Cwd: "/p", Chat: busy},
			{ID: "b", Agent: "codex", Cwd: "/p", Chat: waiting},
			{ID: "c", Agent: "claude", Cwd: "/q/", Chat: done},
			{ID: "d", Agent: "claude", Cwd: "/w/t1", Chat: failed},
			{ID: "e", Agent: "claude", Cwd: "/p", Chat: first, Dormant: true},
		},
		Tasks:     []TaskView{{ID: "t1", Title: "Task one", Worktree: "/w/t1", State: "working"}, {ID: "t2", Title: "Queued", Agent: "codex", Worktree: "/w/t2", State: "queued", Blocked: "budget"}},
		Unseen:    []string{"c"},
		Settled:   []string{"a"},
		Terminals: []TerminalAgentInput{{ID: "x", Title: "claude", Cwd: "/p", State: "waiting"}, {ID: "y", State: "idle"}},
	})
	var got []string
	for _, r := range rows {
		got = append(got, r.Key+"="+string(r.State))
	}
	want := []string{"chat:b=waiting", "term:x=waiting", "chat:d=failed", "chat:c=finished-unseen", "chat:a=working", "task:t2=queued", "chat:e=idle"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows %v\nwant %v", got, want)
	}
	if rows[2].Kind != RowTask || rows[2].Title != "Task one" || !rows[4].Hidden || rows[6].Title != "fix the login" {
		t.Errorf("rows %+v", rows)
	}
	if AttentionCount(rows) != 4 {
		t.Errorf("attention %d", AttentionCount(rows))
	}
	if r, ok := FirstNeedingAttention(rows); !ok || r.SessionID != "b" {
		t.Error("first needing attention")
	}
	if StateHint(StateQueued, RowTask, "budget") != "budget" || StateHint(StateWaiting, RowTerminal, "") != terminalWaitingHint {
		t.Error("hints")
	}
	if got := NextUnseen([]string{"a", "gone"}, []string{"b", "c"}, "c", []string{"a", "b", "c"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("NextUnseen %v", got)
	}
	if TaskChatState("working", "finished", true) != StateFinishedUnseen || TaskChatState("waiting", "working", false) != StateWaiting {
		t.Error("TaskChatState")
	}
}

func TestTaskHelpers(t *testing.T) {
	ts := []TaskView{
		{ID: "1", Group: "g", Agent: "claude", CreatedAt: 2, State: "working"},
		{ID: "2", Title: "solo", State: "finished"},
		{ID: "3", Group: "g", Agent: "claude", CreatedAt: 1, State: "queued"},
		{ID: "4", Joint: "j", Lead: false},
		{ID: "5", Joint: "j", Lead: true},
		{ID: "6", Group: "lonely"},
	}
	rows := GroupRows(ts)
	var shape []string
	for _, r := range rows {
		var ids []string
		for _, t := range r.Tasks {
			ids = append(ids, t.ID)
		}
		shape = append(shape, r.Group+r.Joint+":"+strings.Join(ids, ","))
	}
	if want := []string{"g:3,1", ":2", "j:5,4", ":6"}; !reflect.DeepEqual(shape, want) {
		t.Fatalf("groups %v", shape)
	}
	if l := AttemptLabels([]TaskView{ts[0], ts[2]}); l["3"] != "claude #2" {
		t.Errorf("labels %v", l)
	}
	if GroupSummary([]TaskView{ts[0], ts[2], {Stale: true}}) != "1 working · 1 queued · 1 stale" {
		t.Error(GroupSummary([]TaskView{ts[0], ts[2], {Stale: true}}))
	}
	if JointLead(ts[3], ts).ID != "5" {
		t.Error("JointLead")
	}
	if got := PlanAgents([]string{"claude", "codex", "claude", ""}, 2); !reflect.DeepEqual(got, []string{"claude", "codex", "claude", "codex"}) {
		t.Errorf("PlanAgents %v", got)
	}
	if PlanProblem(nil) == "" || PlanProblem(make([]string, 7)) == "" || PlanProblem([]string{"a"}) != "" {
		t.Error("PlanProblem")
	}
	if PlanNote([]string{"a", "b", "c", "d"}, 3) == "" || PlanNote([]string{"a"}, 3) != "" {
		t.Error("PlanNote")
	}
	a := ActionsOf(TaskView{State: "finished", Ahead: 2})
	if !a.Open || !a.Merge || !a.PR || a.StartNow {
		t.Errorf("actions %+v", a)
	}
	if q := ActionsOf(TaskView{State: "queued"}); q.Open || !q.StartNow {
		t.Errorf("queued actions %+v", q)
	}
	d, b := RemoveQuestions(RemoveInfo{Changes: 2, Unmerged: -1})
	if !strings.Contains(d, "2 uncommitted") || !strings.Contains(b, "could not tell") {
		t.Errorf("RemoveQuestions %q %q", d, b)
	}
	if RemoveJointNote(RemoveInfo{JointTasks: 1, StopsJointChat: true}) == "" || RemoveJointNote(RemoveInfo{}) != "" {
		t.Error("RemoveJointNote")
	}
	if FormatChanges(1, 3, 2, true) != "1 file +3 −2" || FormatChanges(0, 0, 0, true) != "no changes" || FormatChanges(0, 0, 0, false) != "" {
		t.Error("FormatChanges")
	}
	if FormatTaskUsage(TaskView{Tokens: 12000, CostUSD: 0.42}) != "12k tokens · $0.420" {
		t.Error(FormatTaskUsage(TaskView{Tokens: 12000, CostUSD: 0.42}))
	}
	if got := TasksTouchedBy([]string{"/w/t1/a.go"}, []TaskView{{ID: "x", Worktree: "/w/t1"}, {ID: "y", Worktree: "/w/t"}}); !reflect.DeepEqual(got, []string{"x"}) {
		t.Errorf("touched %v", got)
	}
	if !strings.Contains(FailurePrompt(TaskView{Title: "T", State: "failed", Error: "boom"}), "boom") {
		t.Error("FailurePrompt")
	}
}
