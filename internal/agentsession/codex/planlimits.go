package codex

import (
	"cmp"
	"strings"
	"unicode"

	"flint/internal/agentsession"
)

// mainLimit is the id of the plan's own limit; others are for one model or
// feature and carry a name.
const mainLimit = "codex"

// planLimits is what a rate limit update says about the plan's windows, nil
// when it names none.
func planLimits(n rateLimitsNotification) *agentsession.PlanLimits {
	r := n.RateLimits
	limit := cmp.Or(plain(r.LimitID), mainLimit)
	scope := ""
	if limit != mainLimit {
		scope = cmp.Or(plain(r.LimitName), limit)
	}
	out := &agentsession.PlanLimits{Engine: "codex"}
	for _, w := range []struct {
		id string
		w  *rateLimitWindow
	}{{"primary", r.Primary}, {"secondary", r.Secondary}} {
		if w.w == nil {
			continue
		}
		p := agentsession.PlanWindow{ID: limit + "/" + w.id, Scope: scope, Minutes: max(w.w.Minutes, 0), ResetsAt: max(w.w.ResetsAt, 0)}
		if u := w.w.UsedPercent; u != nil && *u >= 0 {
			p.Used = u
			// Which window refuses is not said; it is the one that is full.
			if r.Reached != "" && *u >= 100 {
				p.Status = agentsession.PlanReached
			}
		}
		out.Windows = append(out.Windows, p)
	}
	if len(out.Windows) == 0 {
		return nil
	}
	return out
}

// plain is a server's name on one line, without control characters.
func plain(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40])
	}
	return s
}
