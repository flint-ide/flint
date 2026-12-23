package usage

import (
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
)

func pct(v float64) *float64 { return &v }

// window is one report of Claude Code's 5-hour window.
func window(used *float64, resets time.Time, status string) *as.PlanLimits {
	w := as.PlanWindow{ID: "five_hour", Minutes: 300, Used: used, Status: status}
	if !resets.IsZero() {
		w.ResetsAt = resets.Unix()
	}
	return &as.PlanLimits{Engine: "claude", Windows: []as.PlanWindow{w}}
}

// lines are the windows in words, at the store's time.
func lines(s *Store, warnAt int) string {
	var out []string
	for _, w := range s.PlanWindows(warnAt) {
		out = append(out, PlanLine(w, s.now()))
	}
	return strings.Join(out, "\n")
}

func TestPlanLines(t *testing.T) {
	start := day("2026-11-02 10:00")
	at := func(h float64) time.Time { return start.Add(time.Duration(h * float64(time.Hour))) }
	type report struct {
		at float64 // hours after start
		p  *as.PlanLimits
	}
	for _, tc := range []struct {
		name    string
		reports []report
		look    float64
		want    string
	}{
		{"a figure", []report{{0, window(pct(82.9), at(4), "")}}, 0.05, "5-hour window: 82% used, resets 14:00 (reported 3 min ago)"},
		{"only that there is a window", []report{{0, window(nil, at(4), "")}}, 0, ""},
		{"a warning without a figure", []report{{0, window(nil, at(4), as.PlanLow)}}, 0, "5-hour window: nearly used up, resets 14:00 (reported just now)"},
		{"a later warning replaces the old figure", []report{{0, window(pct(70), at(4), "")}, {1, window(nil, at(4), as.PlanLow)}}, 1, "5-hour window: nearly used up, resets 14:00 (reported just now)"},
		{"no news keeps the figure and its age", []report{{0, window(pct(70), at(4), "")}, {1, window(nil, at(4), "")}}, 1, "5-hour window: 70% used, resets 14:00 (reported 1 h ago)"},
		{"refused", []report{{0, window(pct(100), at(4), as.PlanReached)}}, 0, "5-hour window: used up, resets 14:00 (reported just now)"},
		{"past its reset", []report{{0, window(pct(82), at(4), "")}}, 4, "5-hour window: started again, not reported since"},
		{"without a reset, after its length", []report{{0, window(pct(82), time.Time{}, "")}}, 5, "5-hour window: started again, not reported since"},
		{"the next window with nothing said of it", []report{{0, window(pct(82), at(4), "")}, {5, window(nil, at(9), "")}}, 5, "5-hour window: started again, not reported since"},
		{"the next window", []report{{0, window(pct(82), at(4), "")}, {5, window(pct(1), at(9), "")}}, 5, "5-hour window: 1% used, resets 19:00 (reported just now)"},
		{"forgotten", []report{{0, window(pct(82), at(4), "")}}, 24 * 15, ""},
		{"a week", []report{{0, &as.PlanLimits{Engine: "codex", Windows: []as.PlanWindow{{ID: "codex/secondary", Minutes: 10080, Scope: "gpt-x", Used: pct(12), ResetsAt: at(72).Unix()}}}}}, 50,
			"weekly (gpt-x) window: 12% used, resets Thu 5 Nov 10:00 (reported 2 days ago)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c, _ := newStore(t, "2026-11-02 10:00")
			for _, r := range tc.reports {
				c.t = at(r.at)
				_, _, err := s.ReportPlan(r.p, 80)
				must(t, err)
			}
			c.t = at(tc.look)
			if got := lines(s, 80); got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestPlanWarnsOncePerWindow(t *testing.T) {
	s, c, path := newStore(t, "2026-11-02 10:00")
	reset := c.t.Add(4 * time.Hour)
	report := func(used float64, resets time.Time, warnAt int) int {
		t.Helper()
		low, _, err := s.ReportPlan(window(pct(used), resets, ""), warnAt)
		must(t, err)
		return len(low)
	}
	if n := report(79.9, reset, 80); n != 0 {
		t.Error("warned below the threshold")
	}
	if n := report(95, reset, 0); n != 0 {
		t.Error("warned with the warning off")
	}
	if n := report(80, reset, 80); n != 1 {
		t.Error("no warning at the threshold")
	}
	if n := report(90, reset.Add(time.Minute), 80); n != 0 {
		t.Error("warned twice in one window")
	}
	s = openAt(t, path, c, 90)
	if n := report(91, reset, 80); n != 0 {
		t.Error("warned again after a restart")
	}
	c.t = reset.Add(time.Hour)
	if n := report(85, reset.Add(5*time.Hour), 80); n != 1 {
		t.Error("no warning in the next window")
	}
}

func TestPlanChangedOnlyWhenItLooksDifferent(t *testing.T) {
	s, c, _ := newStore(t, "2026-11-02 10:00")
	reset := c.t.Add(4 * time.Hour)
	for i, step := range []struct {
		used float64
		want bool
	}{{10.1, true}, {10.1, false}, {10.6, false}, {11, true}} {
		c.t = c.t.Add(time.Minute)
		_, changed, err := s.ReportPlan(window(pct(step.used), reset, ""), 80)
		must(t, err)
		if changed != step.want {
			t.Errorf("report %d (%v%%): changed = %v", i, step.used, changed)
		}
	}
}

// The background host hands on what was said while no window was open.
func TestPlanReportsHandedOnLate(t *testing.T) {
	s, c, _ := newStore(t, "2026-11-02 10:00")
	reset := c.t.Add(4 * time.Hour)
	late := func(used float64, ago time.Duration) {
		t.Helper()
		p := window(pct(used), reset, "")
		p.At = c.t.Add(-ago).Unix()
		_, _, err := s.ReportPlan(p, 80)
		must(t, err)
	}
	late(30, 20*time.Minute)
	if got, want := lines(s, 80), "5-hour window: 30% used, resets 14:00 (reported 20 min ago)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	late(20, time.Hour)
	if got, want := lines(s, 80), "5-hour window: 30% used, resets 14:00 (reported 20 min ago)"; got != want {
		t.Errorf("an older report won: %q", got)
	}
}

func TestPlanWindowsAreBounded(t *testing.T) {
	s, c, _ := newStore(t, "2026-11-02 10:00")
	for i := range 3 * maxPlanWindows {
		c.t = c.t.Add(time.Second)
		p := &as.PlanLimits{Engine: "codex", Windows: []as.PlanWindow{{ID: strings.Repeat("x", i+1), Minutes: 60, Used: pct(1)}}}
		_, _, err := s.ReportPlan(p, 80)
		must(t, err)
	}
	if n := len(s.PlanWindows(80)); n != maxPlanWindows {
		t.Errorf("%d windows kept", n)
	}
}
