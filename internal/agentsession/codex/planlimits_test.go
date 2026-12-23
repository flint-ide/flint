package codex

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestPlanLimits(t *testing.T) {
	for _, tc := range []struct {
		name, params string
		want         []string // id minutes (scope) used reset status
	}{
		{"both windows", `{"limitId":"codex","limitName":null,"primary":{"usedPercent":42,"windowDurationMins":300,"resetsAt":1700000000},"secondary":{"usedPercent":5,"windowDurationMins":10080,"resetsAt":1700500000}}`,
			[]string{"codex/primary 300 42 1700000000 ", "codex/secondary 10080 5 1700500000 "}},
		{"a sparse update", `{"limitId":null,"primary":null,"secondary":{"usedPercent":6,"windowDurationMins":null,"resetsAt":null}}`,
			[]string{"codex/secondary 0 6 0 "}},
		{"a limit of one model", `{"limitId":"codex_other","limitName":"gpt-x\u001b[1m","primary":{"usedPercent":10,"windowDurationMins":60}}`,
			[]string{"codex_other/primary 60 (gpt-x[1m) 10 0 "}},
		{"reached: the full window", `{"rateLimitReachedType":"rate_limit_reached","primary":{"usedPercent":100,"windowDurationMins":300},"secondary":{"usedPercent":60,"windowDurationMins":10080}}`,
			[]string{"codex/primary 300 100 0 reached", "codex/secondary 10080 60 0 "}},
		{"no window", `{"limitId":"codex","credits":{"hasCredits":true}}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var n rateLimitsNotification
			if err := json.Unmarshal([]byte(`{"rateLimits":`+tc.params+`}`), &n); err != nil {
				t.Fatal(err)
			}
			var got []string
			if l := planLimits(n); l != nil {
				for _, w := range l.Windows {
					scope := ""
					if w.Scope != "" {
						scope = "(" + w.Scope + ") "
					}
					got = append(got, fmt.Sprintf("%s %d %s%.0f %d %s", w.ID, w.Minutes, scope, *w.Used, w.ResetsAt, w.Status))
				}
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}
