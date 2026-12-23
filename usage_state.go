package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/pathcmp"
	"flint/internal/redact"
	"flint/internal/settings"
	"flint/internal/usage"
)

// Usage of agent chats is recorded in Go as it arrives (usage.json in the
// config directory, internal/usage): every "usage" event of a bound chat is
// one turn, added to its day × project × agent × model × task row. Then the
// budgets are checked; a newly spent one is announced once ("usage:alert").

const (
	eventUsageChanged = "usage:changed"
	eventUsageAlert   = "usage:alert"
	eventPlanLow      = "usage:plan" // a window of an engine's plan is nearly used up (PlanAlert)
	maxLabelSource    = 2000         // bytes of a first message a chat's name is made from
)

// UsageAlert tells the UI that a budget was spent by a turn of a chat.
type UsageAlert struct {
	SessionID string      `json:"sessionId"`
	Alert     usage.Alert `json:"alert"`
	// TaskTitle names the task of a task budget.
	TaskTitle string `json:"taskTitle,omitempty"`
}

// PlanAlert tells the UI, once per window, that a window of the plan behind a
// chat's engine is nearly used up.
type PlanAlert struct {
	SessionID string           `json:"sessionId"`
	Window    usage.PlanWindow `json:"window"`
}

// usageChat is what a chat session's usage is recorded under.
type usageChat struct {
	chat  string // the chat's id: the session it started as (resumes may fork)
	agent string
	cwd   string
	model string
	label string // its first message
	// profile is a defined agent's profile (its turn limit and budget); nil
	// for none.
	profile *as.Profile
	edits   bool // its agent may edit files
	// turnsBefore are the turns usage.json holds for chat when it was bound
	// (a resumed chat's earlier turns).
	turnsBefore int
}

// limits are the usage budgets of settings s for chat c: with its defined
// agent's own daily budget when its profile has one.
func (c usageChat) limits(s settings.Usage) usage.Limits {
	return agentLimits(s.Limits(), c.agent, c.profile)
}

// agentLimits adds the daily budget of profile p (nil: none) of agent to l.
func agentLimits(l usage.Limits, agent string, p *as.Profile) usage.Limits {
	if p == nil || p.DailyUSD == 0 && p.DailyTokens == 0 {
		return l
	}
	return l.ForAgent(agent, p.DailyUSD, p.DailyTokens)
}

// usageChats maps live session ids to their chats.
type usageChats struct {
	mu    sync.Mutex
	chats map[string]usageChat
	// turns counts each chat's turns since Flint started, from its first
	// bind's turnsBefore, at every turn_end: the turns that report no usage
	// (an error, a cancel) count for max-turns too, and a turn counts before
	// the next prompt, whenever its usage is written.
	turns map[string]int
}

func (u *usageChats) bind(sessionID string, c usageChat) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.chats == nil {
		u.chats, u.turns = map[string]usageChat{}, map[string]int{}
	}
	u.chats[sessionID] = c
	if _, ok := u.turns[c.chat]; !ok {
		u.turns[c.chat] = c.turnsBefore
	}
}

// turnEnded counts a turn of sessionID's chat.
func (u *usageChats) turnEnded(sessionID string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if c, ok := u.chats[sessionID]; ok {
		u.turns[c.chat]++
	}
}

// turnCount is how many turns chat had: those counted since Flint started
// or, when more, recorded (stored) in usage.json.
func (u *usageChats) turnCount(chat string, stored int) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return max(u.turns[chat], stored)
}

func (u *usageChats) get(sessionID string) (usageChat, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	c, ok := u.chats[sessionID]
	return c, ok
}

// prompted names a chat after its first message (its start, with
// credentials removed: the name is kept in usage.json).
func (u *usageChats) prompted(sessionID, text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if c, ok := u.chats[sessionID]; ok && c.label == "" {
		if len(text) > maxLabelSource {
			text = text[:maxLabelSource]
		}
		c.label = redact.Secrets(text)
		u.chats[sessionID] = c
	}
}

func (u *usageChats) unbind(sessionID string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.chats, sessionID)
}

// openUsage loads usage.json; a broken file only costs its history.
func (a *App) openUsage() {
	store, err := usage.Open(filepath.Join(a.configDir, usage.FileName), a.settings.Usage.RetentionDays)
	if err != nil {
		a.logf("usage: %v", err)
	}
	store.OnError = func(err error) { a.logf("usage: %v", err) }
	a.usage = store
}

// closeUsage writes what the last seconds recorded (writes are batched).
func (a *App) closeUsage() {
	if err := a.usage.Close(); err != nil {
		a.logf("usage: %v", err)
	}
}

// observeUsage counts an agent event's usage. Synchronously, on the event
// goroutine: the store only changes memory under its lock (the file is
// written by its timer), the next prompt's gate must see this turn, and a
// turn's calls must be applied in order before its totals.
//
//	usage_call: one model call's tokens, added as unpriced tokens
//	usage:      the turn's totals, replacing what its calls added
//	turn_end:   a turn that got no totals keeps its calls, counted as cut
//	plan_limits: what is used of the plan's windows, as the engine says
func (a *App) observeUsage(e as.Event) {
	switch e.Kind {
	case as.KindTurnEnd:
		a.usageChats.turnEnded(e.SessionID)
		a.endUsageTurn(e.SessionID)
	case as.KindUsageCall:
		a.recordUsageCall(e)
	case as.KindUsage:
		a.settleUsage(e)
	case as.KindPlanLimits:
		a.recordPlan(e)
	}
}

// recordPlan keeps what an engine reported about its plan's windows and tells
// the UI when one becomes nearly used up. Any chat's report counts, also one
// Flint keeps no usage for: the windows belong to the account.
func (a *App) recordPlan(e as.Event) {
	if e.PlanLimits == nil || a.usage == nil {
		return
	}
	low, changed, err := a.usage.ReportPlan(e.PlanLimits, a.currentSettings().Usage.PlanWarnPercent)
	if err != nil {
		a.logf("usage: %v", err)
	}
	if changed {
		a.emit(eventUsageChanged)
	}
	for _, w := range low {
		a.emit(eventPlanLow, PlanAlert{SessionID: e.SessionID, Window: w})
	}
}

// lowPlanNote says which plan windows behind these agents (names as the user
// picks them) are nearly used up, "" for none: for what starts a lot of work.
// A name that is no agent, or one of the user's own programs, has none.
func (a *App) lowPlanNote(agents ...string) string {
	if a.usage == nil {
		return ""
	}
	low := slices.DeleteFunc(a.usage.PlanWindows(a.currentSettings().Usage.PlanWarnPercent), func(w usage.PlanWindow) bool { return !w.Low })
	if len(low) == 0 {
		return ""
	}
	engines := map[string]bool{}
	view := a.agentView()
	for _, name := range agents {
		if name == "" {
			name = view.preferred
		}
		if run, ok, err := view.native(name); ok && err == nil {
			engines[string(run.kind)] = true
		}
	}
	var lines []string
	for _, w := range low {
		if engines[w.Engine] {
			lines = append(lines, usage.EngineTitle(w.Engine)+", "+usage.PlanLine(w, time.Now()))
		}
	}
	return strings.Join(lines, "\n")
}

// usageEntry is the entry of chat c's usage u for model: attributed to its
// project, agent and task, the model "" falling back to the chat's.
func (a *App) usageEntry(c usageChat, model string, u usage.Totals) usage.Entry {
	task := a.taskByFolder(c.cwd)
	if model == "" {
		model = c.model
	}
	return usage.Entry{
		Chat: c.chat, Label: c.label, Project: a.usageProject(c.cwd, task), Agent: c.agent, Model: model, Task: task, Usage: u,
	}
}

func (a *App) recordUsageCall(e as.Event) {
	if e.Usage == nil || a.usage == nil {
		return
	}
	c, ok := a.usageChats.get(e.SessionID)
	if !ok {
		return
	}
	u := e.Usage
	t := usage.FromEvent(&as.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, CacheWrite1hTokens: u.CacheWrite1hTokens})
	if err := a.usage.AddCall(e.SessionID, a.usageEntry(c, u.Model, t)); err != nil {
		a.logf("usage: %v", err)
	}
}

func (a *App) settleUsage(e as.Event) {
	if e.Usage == nil || a.usage == nil {
		return
	}
	c, ok := a.usageChats.get(e.SessionID)
	if !ok {
		return
	}
	a.settleTurn(e.SessionID, c, e.Usage)
	a.announceUsage(e.SessionID, c)
}

// recordUsage settles a turn's totals and announces what they spent.
func (a *App) recordUsage(sessionID string, c usageChat, u *as.Usage) {
	a.settleTurn(sessionID, c, u)
	a.usageSettled(sessionID, c)
}

// settleTurn stores a turn's totals in place of its per-call usage.
func (a *App) settleTurn(sessionID string, c usageChat, u *as.Usage) {
	var entries []usage.Entry
	for _, p := range usage.Parts(u) {
		entries = append(entries, a.usageEntry(c, p.Model, p.Usage))
	}
	if _, err := a.usage.Settle(sessionID, entries); err != nil {
		a.logf("usage: %v", err)
	}
}

// endUsageTurn closes a session's running ledger when it ends without
// totals; a no-op after settleUsage.
func (a *App) endUsageTurn(sessionID string) {
	if a.usage == nil {
		return
	}
	if !a.usage.Running(sessionID) {
		return
	}
	c, ok := a.usageChats.get(sessionID)
	if err := a.usage.EndTurn(sessionID); err != nil {
		a.logf("usage: %v", err)
	}
	if ok {
		a.announceUsage(sessionID, c)
	}
}

// announceUsage runs usageSettled off the event goroutine (it takes
// settings and may write).
func (a *App) announceUsage(sessionID string, c usageChat) {
	a.usageAnnounce.Add(1)
	go func() {
		defer a.usageAnnounce.Done()
		a.usageSettled(sessionID, c)
	}()
}

// usageSettled tells the UI the numbers changed and announces the budgets a
// turn's usage spent. Per-call usage does not: budgets are checked when a
// turn settles and at the next prompt (usageGate), which sees every call.
func (a *App) usageSettled(sessionID string, c usageChat) {
	a.emit(eventUsageChanged)
	task := a.taskByFolder(c.cwd)
	s := a.currentSettings().Usage
	alerts, err := a.usage.Fire(c.limits(s), task, s.Prices)
	if err != nil {
		a.logf("usage: %v", err)
	}
	for _, al := range alerts {
		a.emit(eventUsageAlert, UsageAlert{SessionID: sessionID, Alert: al, TaskTitle: a.taskTitle(al.Key, al.Scope)})
	}
}

// usageProject is the project a chat's usage counts for: a task's main
// checkout, else the open workspace folder holding cwd, else cwd.
func (a *App) usageProject(cwd, task string) string {
	if task != "" {
		if _, t, ok := a.taskStore().Find(task); ok && t.Checkout != "" {
			return t.Checkout
		}
	}
	best := ""
	for _, root := range a.projectRoots() {
		if pathcmp.Within(root, cwd) && len(root) > len(best) {
			best = root
		}
	}
	if best != "" {
		return best
	}
	return cwd
}

func (a *App) taskTitle(id, scope string) string {
	if scope != usage.ScopeTask {
		return ""
	}
	if _, t, ok := a.taskStore().Find(id); ok {
		return t.Title
	}
	return ""
}

// usageGate refuses a new turn while a budget is spent, when the user asked
// for that in settings and has not chosen to continue; and, whatever that
// setting says, when a defined agent's chat reached its profile's turn
// limit or the agent's own daily budget is spent (agentGate).
func (a *App) usageGate(sessionID string) error {
	if a.usage == nil {
		return nil
	}
	c, ok := a.usageChats.get(sessionID)
	if !ok {
		return nil
	}
	s := a.currentSettings().Usage
	if err := a.agentGate(s, c.agent, c.chat, c.profile); err != nil {
		return err
	}
	if !s.PauseOverBudget {
		return nil
	}
	blocked := a.usage.Blocked(s.Limits(), a.taskByFolder(c.cwd), s.Prices)
	if len(blocked) == 0 {
		return nil
	}
	return fmt.Errorf("paused: %s. Choose Continue anyway in the budget warning above the chat, or raise the budget in Settings ▸ Usage", describeAlert(blocked[0]))
}

// agentGate refuses a turn of agent's chat (the id it started as; "" for
// one that does not exist yet) under profile p (nil: none): the chat
// reached max-turns, or the agent's daily budget is spent and not
// overridden. Its own budget always pauses the agent, whatever
// usage.pauseOverBudget says (setting it is asking for the pause), and only
// that agent. workflows.LimitKind recognises both wordings as a hold
// (TestUsageGateIsAWorkflowHold).
func (a *App) agentGate(s settings.Usage, agent, chat string, p *as.Profile) error {
	if p == nil || a.usage == nil {
		return nil
	}
	if p.MaxTurns > 0 && chat != "" && a.usageChats.turnCount(chat, a.usage.Turns(chat)) >= p.MaxTurns {
		turns := "turns"
		if p.MaxTurns == 1 {
			turns = "turn"
		}
		return fmt.Errorf("paused: this chat reached %s's limit of %d %s. Start a new chat with %s, or raise max-turns in its definition", agent, p.MaxTurns, turns, agent)
	}
	if p.DailyUSD == 0 && p.DailyTokens == 0 {
		return nil
	}
	l := agentLimits(usage.Limits{CountCacheReads: s.CountCacheReads}, agent, p)
	for _, al := range a.usage.Blocked(l, "", s.Prices) {
		if al.Scope == usage.ScopeAgent {
			key := "daily-usd"
			if al.Kind == usage.KindTokens {
				key = "daily-tokens"
			}
			return fmt.Errorf("paused: %s. Choose Continue anyway in the budget warning above the chat, or raise %s in its definition", describeAlert(al), key)
		}
	}
	return nil
}

// describeAlert is one line about a spent budget.
func describeAlert(al usage.Alert) string {
	what := "today's budget"
	switch al.Scope {
	case usage.ScopeTask:
		what = "this task's budget"
	case usage.ScopeAgent:
		_, agent, _ := strings.Cut(al.Key, "/")
		what = agent + "'s daily budget"
	}
	if al.Kind == usage.KindTokens {
		return fmt.Sprintf("%s of %.0f tokens is spent (%.0f)", what, al.Limit, al.Spent)
	}
	est := ""
	if al.Estimated {
		est = ", partly estimated"
	}
	return fmt.Sprintf("%s of $%.2f is spent ($%.2f%s)", what, al.Limit, al.Spent, est)
}
