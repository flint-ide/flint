package claude

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"flint/internal/agentsession"
)

// rateLimitEvent is what a rate_limit_event says about the plan's windows.
// The top-level fields are about the window that limits the session now (the
// documented part). unifiedWindows, in newer versions, has every window
// ("five_hour", "seven_day") on every change; it is not documented yet, so an
// event without it still counts. A session on an API key sends neither.
type rateLimitEvent struct {
	Info struct {
		rateLimitWindow
		Type    string                     `json:"rateLimitType"`
		Windows map[string]rateLimitWindow `json:"unifiedWindows"`
	} `json:"rate_limit_info"`
}

type rateLimitWindow struct {
	Status      string   `json:"status"`      // allowed | allowed_warning | rejected
	Utilization *float64 `json:"utilization"` // a fraction; over 1 past the cap
	ResetsAt    int64    `json:"resetsAt"`    // unix seconds
}

// maxPlanWindows bounds the windows read from one event.
const maxPlanWindows = 8

// planWindows are the windows Claude Code names. One it adds later is shown
// under its own name; "overage" is paid credits, not a window of the plan.
var planWindows = map[string]agentsession.PlanWindow{
	"five_hour":                  {Minutes: 5 * 60},
	"seven_day":                  {Minutes: 7 * 24 * 60},
	"seven_day_opus":             {Minutes: 7 * 24 * 60, Scope: "Opus"},
	"seven_day_sonnet":           {Minutes: 7 * 24 * 60, Scope: "Sonnet"},
	"seven_day_overage_included": {Minutes: 7 * 24 * 60, Scope: "one model"},
}

// planLimits reads a rate_limit_event, nil when it says nothing.
func planLimits(line []byte) *agentsession.PlanLimits {
	var ev rateLimitEvent
	if json.Unmarshal(line, &ev) != nil {
		return nil
	}
	windows := ev.Info.Windows
	if _, ok := windows[ev.Info.Type]; !ok && ev.Info.Type != "" {
		windows = maps.Clone(windows)
		if windows == nil {
			windows = map[string]rateLimitWindow{}
		}
		windows[ev.Info.Type] = ev.Info.rateLimitWindow
	}
	out := &agentsession.PlanLimits{Engine: AgentName}
	for _, id := range slices.Sorted(maps.Keys(windows)) {
		w, known := planWindows[id]
		if id == "overage" || !known && !plainName(id) || len(out.Windows) == maxPlanWindows {
			continue
		}
		if !known {
			w.Scope = strings.ReplaceAll(id, "_", " ")
		}
		r := windows[id]
		w.ID, w.ResetsAt = id, max(r.ResetsAt, 0)
		if r.Utilization != nil && *r.Utilization >= 0 {
			used := *r.Utilization * 100
			w.Used = &used
		}
		switch r.Status {
		case "allowed_warning":
			w.Status = agentsession.PlanLow
		case "rejected":
			w.Status = agentsession.PlanReached
		}
		out.Windows = append(out.Windows, w)
	}
	if len(out.Windows) == 0 {
		return nil
	}
	return out
}

// plainName: a window's name that can be shown as it is.
func plainName(id string) bool {
	return id != "" && len(id) <= 40 && !strings.ContainsFunc(id, func(r rune) bool {
		return r != '_' && (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
}
