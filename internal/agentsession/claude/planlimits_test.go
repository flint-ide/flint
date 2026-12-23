package claude

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"flint/internal/agentsession"
)

func TestPlanLimits(t *testing.T) {
	event := func(info string) string { return `{"type":"rate_limit_event","rate_limit_info":` + info + `}` }
	for _, tc := range []struct {
		name, line string
		want       []string // id minutes scope used reset status
	}{
		{"only the status", event(`{"status":"allowed","rateLimitType":"five_hour"}`), []string{"five_hour 300 - 0 "}},
		{"the documented warning", event(`{"status":"allowed_warning","rateLimitType":"five_hour","utilization":0.9,"resetsAt":1700000000}`), []string{"five_hour 300 90 1700000000 low"}},
		{"refused", event(`{"status":"rejected","rateLimitType":"seven_day","resetsAt":1700000000}`), []string{"seven_day 10080 - 1700000000 reached"}},
		{"every window", event(`{"status":"allowed","rateLimitType":"five_hour","unifiedWindows":{
			"seven_day":{"utilization":0.25,"resetsAt":1700500000,"status":"allowed"},
			"five_hour":{"utilization":0.5,"resetsAt":1700000000,"status":"allowed"},
			"seven_day_opus":{"utilization":1.02,"resetsAt":1700500000,"status":"rejected"}}}`),
			[]string{"five_hour 300 50 1700000000 ", "seven_day 10080 25 1700500000 ", "seven_day_opus 10080 (Opus) 102 1700500000 reached"}},
		{"a window of a later version", event(`{"status":"allowed","unifiedWindows":{"thirty_day":{"utilization":0.1}}}`), []string{"thirty_day 0 (thirty day) 10 0 "}},
		{"paid credits are no window", event(`{"status":"rejected","rateLimitType":"overage"}`), nil},
		{"a name that cannot be shown", event(`{"status":"allowed","unifiedWindows":{"<b>\u0007":{"utilization":0.1}}}`), nil},
		{"no type and no windows", event(`{"status":"allowed"}`), nil},
		{"another shape", event(`"soon"`), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			if l := planLimits([]byte(tc.line)); l != nil {
				if l.Engine != "claude" {
					t.Errorf("engine %q", l.Engine)
				}
				for _, w := range l.Windows {
					used, scope := "-", ""
					if w.Used != nil {
						used = fmt.Sprintf("%.0f", *w.Used)
					}
					if w.Scope != "" {
						scope = "(" + w.Scope + ") "
					}
					got = append(got, fmt.Sprintf("%s %d %s%s %d %s", w.ID, w.Minutes, scope, used, w.ResetsAt, w.Status))
				}
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

func TestPlanLimitsWindowsAreBounded(t *testing.T) {
	var ws []string
	for i := range 100 {
		ws = append(ws, fmt.Sprintf(`"w%d":{"utilization":0.1}`, i))
	}
	l := planLimits([]byte(`{"rate_limit_info":{"unifiedWindows":{` + strings.Join(ws, ",") + `}}}`))
	if l == nil || len(l.Windows) != maxPlanWindows {
		t.Fatalf("%+v", l)
	}
}

// A rate limit event becomes one event of its own kind, in and out of a turn.
func TestRateLimitEventIsReported(t *testing.T) {
	got := replay(t, [][]byte{[]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour"}}`)})
	if len(got) != 1 || got[0].Kind != agentsession.KindPlanLimits || got[0].PlanLimits == nil || got[0].PlanLimits.At == 0 {
		t.Fatalf("%+v", got)
	}
	// The background host sends events as JSON.
	var back agentsession.Event
	if data, err := json.Marshal(got[0]); err != nil || json.Unmarshal(data, &back) != nil || !reflect.DeepEqual(back, got[0]) {
		t.Errorf("came back as %+v", back)
	}
}
