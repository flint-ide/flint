package agents

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/usage"
)

// Labels and numbers, ported from lib/usage.ts, lib/usageView.ts and
// lib/agentDefs.ts (profileSummary, profileDetails).

// FormatTokens: 1234 → "1.2k", 1_500_000 → "1.5M" (formatTokens).
func FormatTokens(n float64) string {
	switch {
	case n < 1000:
		return strconv.Itoa(int(math.Round(n)))
	case n < 1_000_000:
		d := 0
		if n < 10_000 {
			d = 1
		}
		return strconv.FormatFloat(n/1000, 'f', d, 64) + "k"
	}
	return strconv.FormatFloat(n/1_000_000, 'f', 1, 64) + "M"
}

// FormatCost: "$0.420", "$1.20" (formatCost).
func FormatCost(usd float64) string {
	d := 2
	if usd < 1 {
		d = 3
	}
	return "$" + strconv.FormatFloat(usd, 'f', d, 64)
}

// grouped writes n with thousands separators ("12,345"), as
// toLocaleString('en-US') does.
func grouped(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// HasUsage: anything was used (hasUsage).
func (t Totals) HasUsage() bool {
	return float64(t.InputTokens+t.OutputTokens)+t.CostUSD > 0
}

// ContextPercent is the context fill in whole percent, -1 when unknown
// (contextPercent).
func (t Totals) ContextPercent() int {
	if t.ContextWind <= 0 || t.ContextTokens <= 0 {
		return -1
	}
	return min(100, int(math.Round(float64(t.ContextTokens)/float64(t.ContextWind)*100)))
}

// Tooltip are the details behind the chat's compact usage (usageTooltip).
func (t Totals) Tooltip() string {
	lines := []string{
		"Input: " + grouped(int64(t.InputTokens)) + " tokens (incl. cache)",
		"Output: " + grouped(int64(t.OutputTokens)) + " tokens",
	}
	if t.CostUSD > 0 {
		lines = append(lines, "Cost: "+FormatCost(t.CostUSD))
	}
	if p := t.ContextPercent(); p >= 0 {
		lines = append(lines, fmt.Sprintf("Context: %s / %s tokens (%d%%)", grouped(int64(t.ContextTokens)), grouped(int64(t.ContextWind)), p))
	}
	return strings.Join(lines, "\n")
}

// UsageLine is the line under a turn: its stop reason when it did not end
// normally, its tokens and cost; "" for none (ChatItems.tsx UsageLine).
func UsageLine(u *as.Usage, stopReason string) string {
	var parts []string
	if stopReason != "end_turn" {
		parts = append(parts, strings.Replace(stopReason, "_", " ", 1))
	}
	if u != nil && (u.InputTokens != 0 || u.OutputTokens != 0) {
		parts = append(parts, strconv.Itoa(u.InputTokens+u.OutputTokens)+" tokens")
	}
	if u != nil && u.CostUSD != 0 {
		parts = append(parts, "$"+strconv.FormatFloat(u.CostUSD, 'f', 3, 64))
	}
	return strings.Join(parts, " · ")
}

// --- profiles (lib/agentDefs.ts) ---

func hasTool(p *as.Profile, t string) bool {
	if t == "read" || p.Tools == nil {
		return true
	}
	for _, x := range p.Tools {
		if x == t {
			return true
		}
	}
	return false
}

func money(usd float64) string {
	if usd == math.Trunc(usd) {
		return "$" + strconv.FormatFloat(usd, 'f', 0, 64)
	}
	return "$" + strconv.FormatFloat(usd, 'f', 2, 64)
}

func compactTokens(n int64) string {
	f := func(v float64, unit string) string {
		if v == math.Trunc(v) {
			return strconv.FormatFloat(v, 'f', 0, 64) + unit
		}
		return strconv.FormatFloat(v, 'f', 1, 64) + unit
	}
	switch {
	case n >= 1_000_000:
		return f(math.Round(float64(n)/100_000)/10, "M")
	case n >= 1000:
		return f(math.Round(float64(n)/100)/10, "k")
	}
	return strconv.FormatInt(n, 10)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ProfileSummary is one line about a defined agent's profile for the chat
// header; "" for none (profileSummary).
func ProfileSummary(p *as.Profile) string {
	if p == nil {
		return ""
	}
	var parts []string
	commands := hasTool(p, "commands")
	if p.Tools != nil {
		if !hasTool(p, "edit") {
			if commands {
				parts = append(parts, "no edit tools")
			} else {
				parts = append(parts, "read-only")
			}
		}
		if !commands {
			parts = append(parts, "no commands")
		}
		if !hasTool(p, "web") {
			parts = append(parts, "no web")
		}
	}
	if len(p.Scope) > 0 && hasTool(p, "edit") {
		s := "edit tools: " + strings.Join(p.Scope, ", ")
		if p.OutsideScope == "refuse" {
			s += " only"
		}
		if commands {
			s += " (commands not scoped)"
		}
		parts = append(parts, s)
	}
	switch {
	case p.ApproveNone:
		parts = append(parts, "asks for everything")
	case p.AutoApprove != nil && len(p.AutoApprove) > 0:
		parts = append(parts, "auto-approves "+strings.Join(p.AutoApprove, ", "))
	case p.AutoApprove != nil:
		parts = append(parts, "asks for everything")
	}
	switch {
	case p.NoFlintTools:
		parts = append(parts, "no Flint tools")
	case p.FlintTools != nil:
		n := len(p.FlintTools)
		parts = append(parts, fmt.Sprintf("%d %s", n, plural(n, "Flint tool", "Flint tools")))
	}
	if p.MaxTurns > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", p.MaxTurns, plural(p.MaxTurns, "turn", "turns")))
	}
	if p.DailyUSD > 0 {
		parts = append(parts, money(p.DailyUSD)+"/day")
	}
	if p.DailyTokens > 0 {
		parts = append(parts, compactTokens(p.DailyTokens)+" tokens/day")
	}
	return strings.Join(parts, " · ")
}

// --- usage panel (lib/usageView.ts) ---

func tokensOf(t usage.Totals) float64 { return float64(t.InputTokens + t.OutputTokens) }

// spentOf is the money spent, reported plus estimated.
func spentOf(t usage.Totals) float64 { return t.CostUSD + t.EstimatedUSD }

func hasUnpricedTokens(t usage.Totals) bool {
	return t.UnpricedInputTokens+t.UnpricedOutputTokens > 0 && !(t.EstimatedUSD > 0)
}

// CostLabel: "$1.20", "~$0.40 est.", "$1.20 + ~$0.40 est.", or "" when no
// cost is known (costLabel).
func CostLabel(t usage.Totals) string {
	est := t.EstimatedUSD
	switch {
	case t.CostUSD > 0 && est > 0:
		return FormatCost(t.CostUSD) + " + ~" + FormatCost(est) + " est."
	case est > 0:
		return "~" + FormatCost(est) + " est."
	case t.CostUSD > 0:
		return FormatCost(t.CostUSD)
	}
	return ""
}

// TotalsLabel: "12.3k tokens · $0.120" (totalsLabel).
func TotalsLabel(t usage.Totals) string {
	tokens := FormatTokens(tokensOf(t)) + " tokens"
	if c := CostLabel(t); c != "" {
		return tokens + " · " + c
	}
	return tokens
}

func cutTurnsLine(n int) string {
	return fmt.Sprintf("%d %s ended without the agent's totals", n, plural(n, "turn", "turns"))
}

// CutTurnsNote is the panel's sentence about stopped or cut-off turns.
func CutTurnsNote(n int) string {
	if n <= 0 {
		return ""
	}
	turns := fmt.Sprintf("%d turns were", n)
	its := "their"
	if n == 1 {
		turns, its = "1 turn was", "its"
	}
	return turns + " stopped or cut off: " + its + " tokens are counted from each model call and the cost is estimated. "
}

// TotalsTooltip are the details of totals (totalsTooltip).
func TotalsTooltip(t usage.Totals) string {
	in := "Input: " + grouped(int64(t.InputTokens)) + " tokens"
	if t.CacheReadTokens != 0 || t.CacheWriteTokens != 0 {
		in += " (cache read " + grouped(int64(t.CacheReadTokens)) + ", written " + grouped(int64(t.CacheWriteTokens)) + ")"
	}
	lines := []string{in, "Output: " + grouped(int64(t.OutputTokens)) + " tokens", "Turns: " + strconv.Itoa(t.Turns)}
	if t.CostUSD > 0 {
		lines = append(lines, "Reported cost: "+FormatCost(t.CostUSD))
	}
	if t.EstimatedUSD > 0 {
		lines = append(lines, "Estimated from list prices or your prices: ~"+FormatCost(t.EstimatedUSD))
	}
	if t.CutTurns > 0 {
		lines = append(lines, cutTurnsLine(t.CutTurns))
	}
	if hasUnpricedTokens(t) {
		lines = append(lines, "Some tokens have no reported cost and no price in Settings › Usage")
	}
	return strings.Join(lines, "\n")
}

// chartCost: the chart shows money when any is known in the range, else
// tokens (chartMetric).
func chartCost(days []usage.DayTotals) bool {
	for _, d := range days {
		if spentOf(d.Totals) > 0 {
			return true
		}
	}
	return false
}

func metricValue(t usage.Totals, cost bool) float64 {
	if cost {
		return spentOf(t)
	}
	return tokensOf(t)
}

func metricLabel(v float64, cost bool) string {
	if cost {
		return FormatCost(v)
	}
	return FormatTokens(v)
}

// BarHeights are bar heights in percent of the largest value; a non-zero
// value is at least 2 % so it shows (barHeights).
func BarHeights(values []float64) []float64 {
	top := 0.0
	for _, v := range values {
		top = max(top, v)
	}
	out := make([]float64, len(values))
	if top <= 0 {
		return out
	}
	for i, v := range values {
		if v > 0 {
			out[i] = max(2, v/top*100)
		}
	}
	return out
}

// ProjectName is the last element of a folder path (projectName).
func ProjectName(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 && i < len(path)-1 {
		return path[i+1:]
	}
	return path
}

// ShortDay: "Nov 1" for "2026-11-01" (shortDay; the web UI uses the
// browser's locale, here it is English).
func ShortDay(day string) string {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return day
	}
	return t.Format("Jan 2")
}

// AlertText is one line about a spent budget (alertText).
func AlertText(a usage.Alert, taskTitle string) string {
	what := "Daily budget"
	switch a.Scope {
	case "task":
		what = "Task budget"
		if taskTitle != "" {
			what += " of “" + taskTitle + "”"
		}
	case "agent":
		what = "Daily budget of " + a.Key[strings.IndexByte(a.Key, '/')+1:]
	}
	if a.Kind == "tokens" {
		return what + " reached: " + FormatTokens(a.Spent) + " of " + FormatTokens(a.Limit) + " tokens"
	}
	s := what + " reached: " + FormatCost(a.Spent) + " of " + FormatCost(a.Limit)
	if a.Estimated {
		s += " (partly estimated)"
	}
	return s
}

// IsPaused: new turns are paused by the alerts (isPaused).
func IsPaused(alerts []usage.Alert, pause bool) bool {
	for _, a := range alerts {
		if !a.Overridden && (pause || a.Scope == "agent") {
			return true
		}
	}
	return false
}
