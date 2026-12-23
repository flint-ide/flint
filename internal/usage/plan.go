package usage

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	as "flint/internal/agentsession"
)

// What is used of the plan an engine is signed in with: the last figure each
// engine reported about each of its usage windows. Flint only repeats what it
// was told during a turn, with its age. It asks nobody, and a window nobody
// reported is not shown as a number.

const (
	maxPlanWindows = 24 // remembered, over all engines
	// planKept is how long after its last report a window is forgotten: more
	// than the longest window (a week), so one the plan no longer has goes.
	planKept = 14 * 24 * time.Hour
	// planGuess is the life of a figure whose engine says neither when its
	// window starts again nor how long it is.
	planGuess = 5 * time.Hour
)

// planWindow is the last report of one window.
type planWindow struct {
	Engine   string   `json:"engine"`
	ID       string   `json:"id"`
	Minutes  int      `json:"minutes,omitempty"`
	Scope    string   `json:"scope,omitempty"`
	Used     *float64 `json:"used,omitempty"`
	ResetsAt int64    `json:"resetsAt,omitempty"`
	Status   string   `json:"status,omitempty"`
	// At is when the engine reported it (unix seconds).
	At int64 `json:"at"`
	// Warned is until when the user is not told about it again.
	Warned int64 `json:"warned,omitempty"`
}

// PlanWindow is a window as the UI and the command line show it.
type PlanWindow struct {
	Engine string `json:"engine"`
	// Name is "5-hour", "weekly", "weekly (Opus)".
	Name string `json:"name"`
	// Used is the part used in whole percent, null when the engine did not
	// say. It is what was used at ReportedAt, not now.
	Used *int `json:"used"`
	// ResetsAt (unix seconds) is when it starts again, 0 when not reported.
	ResetsAt   int64 `json:"resetsAt"`
	ReportedAt int64 `json:"reportedAt"`
	// Reached: the provider refused more in it.
	Reached bool `json:"reached"`
	// Low: nearly used up, by the threshold of usage.planWarnPercent.
	Low bool `json:"low"`
	// Over: it started again since the report, so nothing is known of the
	// new one.
	Over bool `json:"over"`
}

// ReportPlan records what an engine said and returns the windows it made low
// now, each once until it starts again. warnAt is usage.planWarnPercent; 0
// warns of nothing. changed: what PlanWindows answers is different, apart
// from the age.
func (s *Store) ReportPlan(p *as.PlanLimits, warnAt int) (low []PlanWindow, changed bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	at := now
	if t := time.Unix(p.At, 0); p.At > 0 && t.Before(now) {
		at = t
	}
	for _, r := range p.Windows {
		i := slices.IndexFunc(s.f.Plan, func(w planWindow) bool { return w.Engine == p.Engine && w.ID == r.ID })
		if i < 0 {
			if r.Used == nil && r.Status == "" {
				continue // there is such a window; how it stands was not said
			}
			s.f.Plan = append(s.f.Plan, planWindow{Engine: p.Engine, ID: r.ID})
			i = len(s.f.Plan) - 1
		}
		w := &s.f.Plan[i]
		if at.Unix() < w.At {
			continue // an older report, handed on late
		}
		before, wasAt := *w, w.At
		w.merge(r, at)
		if v := w.view(now, warnAt); v.Low && now.Unix() >= w.Warned {
			w.Warned = w.end().Unix()
			low = append(low, v)
		}
		if *w == before {
			continue
		}
		a, b := before.view(now, warnAt), w.view(now, warnAt)
		a.ReportedAt, b.ReportedAt = 0, 0
		if wasAt == 0 || !a.equal(b) {
			changed = true
		}
		s.dirty = true
	}
	if over := len(s.f.Plan) - maxPlanWindows; over > 0 {
		slices.SortStableFunc(s.f.Plan, func(a, b planWindow) int { return cmp.Compare(a.At, b.At) })
		s.f.Plan = s.f.Plan[over:]
	}
	if s.dirty {
		err = s.changed()
	}
	return low, changed, err
}

func (w PlanWindow) equal(o PlanWindow) bool {
	if (w.Used == nil) != (o.Used == nil) || w.Used != nil && *w.Used != *o.Used {
		return false
	}
	w.Used, o.Used = nil, nil
	return w == o
}

// merge takes report r, made at at. A figure it leaves out keeps its value and its age,
// unless the window started again meanwhile.
func (w *planWindow) merge(r as.PlanWindow, at time.Time) {
	later := w.ResetsAt > 0 && r.ResetsAt > w.ResetsAt+max(int64(r.Minutes)*30, 3600)
	if later || !at.Before(w.end()) {
		w.Used, w.ResetsAt, w.At = nil, 0, at.Unix()
	}
	w.Minutes, w.Scope, w.Status = cmp.Or(r.Minutes, w.Minutes), r.Scope, r.Status
	w.ResetsAt = cmp.Or(r.ResetsAt, w.ResetsAt)
	if r.Used != nil || r.Status != "" {
		// "Nearly used up" without a figure replaces an older figure, whose
		// age would otherwise be told wrong.
		w.Used, w.At = r.Used, at.Unix()
	}
}

// end is when the window starts again, as far as the engine said.
func (w planWindow) end() time.Time {
	if w.ResetsAt > 0 {
		return time.Unix(w.ResetsAt, 0)
	}
	if w.Minutes > 0 {
		return time.Unix(w.At, 0).Add(time.Duration(w.Minutes) * time.Minute)
	}
	return time.Unix(w.At, 0).Add(planGuess)
}

func (w planWindow) view(now time.Time, warnAt int) PlanWindow {
	v := PlanWindow{Engine: w.Engine, Name: w.name(), ResetsAt: w.ResetsAt, ReportedAt: w.At}
	if !now.Before(w.end()) || w.Used == nil && w.Status == "" {
		v.Over = true
		return v
	}
	v.Reached = w.Status == as.PlanReached
	if w.Used != nil {
		// Rounded down: "100%" is said when it is.
		used := int(math.Floor(min(*w.Used, 999)))
		v.Used = &used
	}
	if warnAt > 0 {
		v.Low = v.Reached || v.Used != nil && *v.Used >= warnAt || v.Used == nil && w.Status == as.PlanLow
	}
	return v
}

func (w planWindow) name() string {
	n := ""
	switch m := w.Minutes; {
	case m == 0:
		return w.Scope
	case m == 7*24*60:
		n = "weekly"
	case m == 24*60:
		n = "daily"
	case m%(24*60) == 0:
		n = fmt.Sprintf("%d-day", m/(24*60))
	case m%60 == 0:
		n = fmt.Sprintf("%d-hour", m/60)
	default:
		n = fmt.Sprintf("%d-minute", m)
	}
	if w.Scope != "" {
		n += " (" + w.Scope + ")"
	}
	return n
}

// PlanWindows are the windows the engines reported, by engine, the shortest
// first.
func (s *Store) PlanWindows(warnAt int) []PlanWindow {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	kept := prunePlan(s.f.Plan, now)
	slices.SortStableFunc(kept, func(a, b planWindow) int {
		return cmp.Or(cmp.Compare(a.Engine, b.Engine), cmp.Compare(a.Minutes, b.Minutes), cmp.Compare(a.Scope, b.Scope))
	})
	out := make([]PlanWindow, len(kept))
	for i, w := range kept {
		out[i] = w.view(now, warnAt)
	}
	return out
}

// prunePlan are the windows of ws an engine spoke of lately.
func prunePlan(ws []planWindow, now time.Time) []planWindow {
	var out []planWindow
	for _, w := range ws {
		if now.Sub(time.Unix(w.At, 0)) < planKept {
			out = append(out, w)
		}
	}
	return out
}

// EngineTitle is an engine's name in a sentence.
func EngineTitle(engine string) string {
	switch engine {
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex"
	}
	return engine
}

// PlanLine says a window in words: "5-hour window: 82% used, resets 14:05
// (reported 3 min ago)".
func PlanLine(w PlanWindow, now time.Time) string {
	var b strings.Builder
	b.WriteString(w.Name + " window: ")
	switch {
	case w.Over:
		return b.String() + "started again, not reported since"
	case w.Reached:
		b.WriteString("used up")
	case w.Used != nil:
		fmt.Fprintf(&b, "%d%% used", *w.Used)
	default:
		b.WriteString("nearly used up")
	}
	if w.ResetsAt > 0 {
		at := time.Unix(w.ResetsAt, 0).In(now.Location())
		layout := "15:04"
		if at.Sub(now) > 20*time.Hour {
			layout = "Mon 2 Jan 15:04"
		}
		b.WriteString(", resets " + at.Format(layout))
	}
	return b.String() + " (reported " + ago(now.Sub(time.Unix(w.ReportedAt, 0))) + ")"
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}
