package main

import (
	"slices"
	"time"

	"flint/internal/agent"
	"flint/internal/config"
	"flint/internal/usage"
)

// UsageAPI answers the Usage panel, the budget warning of a chat and the CSV
// export. Everything comes from usage.json; nothing leaves the machine.
type UsageAPI struct {
	app *App
}

// UsageView is the panel's data plus the task titles it shows.
type UsageView struct {
	Summary usage.Summary `json:"summary"`
	// TaskTitles names the tasks in the summary (id → title) that still exist.
	TaskTitles map[string]string `json:"taskTitles"`
}

// Summary returns today / 7 / 30-day totals, the daily chart, breakdowns and
// top chats for q.
func (u *UsageAPI) Summary(q usage.Query) UsageView {
	s := u.app.currentSettings().Usage
	sum := u.app.usage.Summary(q, s.Prices)
	titles := map[string]string{}
	for _, g := range sum.Tasks {
		if t := u.app.taskTitle(g.Key, usage.ScopeTask); t != "" {
			titles[g.Key] = t
		}
	}
	for _, c := range sum.Chats {
		if c.Task != "" && titles[c.Task] == "" {
			if t := u.app.taskTitle(c.Task, usage.ScopeTask); t != "" {
				titles[c.Task] = t
			}
		}
	}
	return UsageView{Summary: sum, TaskTitles: titles}
}

// PlanStatus is what is known of the plans behind the engines.
type PlanStatus struct {
	// Windows are the usage windows the engines reported during a turn.
	Windows []usage.PlanWindow `json:"windows"`
	// Silent are the installed engines that reported none: on an API key, or
	// no turn ran yet.
	Silent []string `json:"silent"`
}

// Plan returns the last figures the engines reported about their plans.
// Nobody is asked: they come with an agent's own turns.
func (u *UsageAPI) Plan() PlanStatus {
	s := u.app.currentSettings()
	st := PlanStatus{Windows: u.app.usage.PlanWindows(s.Usage.PlanWarnPercent), Silent: []string{}}
	for _, k := range agent.Available(s.AgentConfigs()) {
		if !slices.ContainsFunc(st.Windows, func(w usage.PlanWindow) bool { return w.Engine == string(k) }) {
			st.Silent = append(st.Silent, string(k))
		}
	}
	return st
}

// LowPlan says which plan windows behind these agents are nearly used up, one
// a line, "" for none: shown before many turns are started.
func (u *UsageAPI) LowPlan(agents []string) string {
	return u.app.lowPlanNote(agents[:min(len(agents), maxPlanAgents)]...)
}

// maxPlanAgents bounds the agents one LowPlan asks about.
const maxPlanAgents = 100

// BudgetStatus is what a chat's header warns about.
type BudgetStatus struct {
	// Alerts are the spent budgets that concern the chat: today's, and its
	// task's when it runs in one.
	Alerts []usage.Alert `json:"alerts"`
	// Pause: new turns are refused while a not-overridden alert is listed.
	// An agent's own budget (scope "agent") pauses whatever Pause says.
	Pause bool `json:"pause"`
}

// Budget reports the spent budgets for the chat session sessionID.
func (u *UsageAPI) Budget(sessionID string) BudgetStatus {
	s := u.app.currentSettings().Usage
	task, limits := "", s.Limits()
	if c, ok := u.app.usageChats.get(sessionID); ok {
		task, limits = u.app.taskByFolder(c.cwd), c.limits(s)
	}
	alerts := u.app.usage.Over(limits, task, s.Prices)
	if alerts == nil {
		alerts = []usage.Alert{}
	}
	return BudgetStatus{Alerts: alerts, Pause: s.PauseOverBudget}
}

// Override lets sessionID's chat (and every chat today) start turns although
// a budget is spent, for another budget's worth: "Continue anyway" in the
// warning.
func (u *UsageAPI) Override(sessionID string) error {
	s := u.app.currentSettings().Usage
	task, limits := "", s.Limits()
	if c, ok := u.app.usageChats.get(sessionID); ok {
		task, limits = u.app.taskByFolder(c.cwd), c.limits(s)
	}
	if err := u.app.usage.Override(limits, task, s.Prices); err != nil {
		return err
	}
	u.app.emit(eventUsageChanged)
	u.app.startQueuedTasks() // queued agent tasks the budget held back
	return nil
}

// CSV returns the daily aggregates matching q as CSV.
func (u *UsageAPI) CSV(q usage.Query) (string, error) {
	data, err := u.app.usage.CSV(q, u.app.currentSettings().Usage.Prices)
	return string(data), err
}

// ExportCSV asks where to save the daily aggregates matching q as CSV and
// writes them; it returns the path, "" when cancelled.
func (u *UsageAPI) ExportCSV(q usage.Query) (string, error) {
	data, err := u.app.usage.CSV(q, u.app.currentSettings().Usage.Prices)
	if err != nil {
		return "", err
	}
	path, err := u.app.pickSaveFile("Export usage as CSV", "flint-usage-"+time.Now().Format("2006-01-02")+".csv")
	if err != nil || path == "" {
		return "", err
	}
	return path, config.WriteFileAtomic(path, data, 0o600)
}
