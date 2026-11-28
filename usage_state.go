package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	as "flint/internal/agentsession"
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
	maxLabelSource    = 2000 // bytes of a first message a chat's name is made from
)

// UsageAlert tells the UI that a budget was spent by a turn of a chat.
type UsageAlert struct {
	SessionID string      `json:"sessionId"`
	Alert     usage.Alert `json:"alert"`
	// TaskTitle names the task of a task budget.
	TaskTitle string `json:"taskTitle,omitempty"`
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

// observeUsage records a usage event off the agent's goroutine (the file is
// written once per turn, never while events are being stamped).
func (a *App) observeUsage(e as.Event) {
	if e.Kind == as.KindTurnEnd {
		// Synchronously: the next prompt's gate must see this turn.
		a.usageChats.turnEnded(e.SessionID)
		return
	}
	if e.Kind != as.KindUsage || e.Usage == nil || a.usage == nil {
		return
	}
	c, ok := a.usageChats.get(e.SessionID)
	if !ok {
		return
	}
	go a.recordUsage(e.SessionID, c, e.Usage)
}

func (a *App) recordUsage(sessionID string, c usageChat, u *as.Usage) {
	task := a.taskByFolder(c.cwd)
	project := a.usageProject(c.cwd, task)
	for _, p := range usage.Parts(u) {
		model := p.Model
		if model == "" {
			model = c.model
		}
		err := a.usage.Add(usage.Entry{
			Chat: c.chat, Label: c.label, Project: project, Agent: c.agent, Model: model, Task: task, Usage: p.Usage,
		})
		if err != nil {
			a.logf("usage: %v", err)
		}
	}
	a.emit(eventUsageChanged)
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
		if (cwd == root || strings.HasPrefix(cwd, root+"/")) && len(root) > len(best) {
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
