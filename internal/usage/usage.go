// Package usage records what agent chats consume (tokens, and cost when the
// agent reports it) as daily aggregates per project, agent, model, agent
// task and chat, and answers the Usage panel, the CSV export and the budget
// checks.
//
// Everything stays local: one small JSON file in Flint's config directory,
// written atomically a few seconds after changes and when Flint quits (a
// crash leaves the previous version), bounded by a retention in days and by
// row and chat caps. Costs are only what the agent reported; an estimate
// exists only for models the user gave a price in settings, and is kept
// apart so the UI can label it.
package usage

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	as "flint/internal/agentsession"
)

// Totals is consumption summed over turns. InputTokens includes the cached
// part (CacheReadTokens, CacheWriteTokens) when the agent reports it.
type Totals struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64 `json:"cacheWriteTokens,omitempty"`
	// CostUSD is what the agents reported.
	CostUSD float64 `json:"costUsd"`
	// The unpriced tokens are those of turns whose agent reported no cost:
	// the only ones an estimate applies to. The cache-read part is priced
	// separately (or left out when the model has no cache-read price).
	UnpricedInputTokens     int64 `json:"unpricedInputTokens,omitempty"`
	UnpricedOutputTokens    int64 `json:"unpricedOutputTokens,omitempty"`
	UnpricedCacheReadTokens int64 `json:"unpricedCacheReadTokens,omitempty"`
	// UnpricedCacheWriteTokens is the cache-write part of the unpriced input.
	UnpricedCacheWriteTokens int64 `json:"unpricedCacheWriteTokens,omitempty"`
	// UnpricedCacheWrite1hTokens is the part of UnpricedCacheWriteTokens
	// written with the one-hour lifetime, when the agent reported the split
	// (the rest is priced at the five-minute rate). Rows written before the
	// split existed have none.
	UnpricedCacheWrite1hTokens int64 `json:"unpricedCacheWrite1hTokens,omitempty"`
	Turns                      int   `json:"turns"`
	// CutTurns are turns that ended without the agent's totals (stopped,
	// failed, cut off by a quit): their tokens come from the per-call
	// figures and their cost is estimated.
	CutTurns int `json:"cutTurns,omitempty"`
	// EstimatedUSD prices the unpriced tokens with the built-in list prices
	// or the prices from settings. Computed for answers, never stored.
	EstimatedUSD float64 `json:"estimatedUsd,omitempty"`
}

// Tokens is input plus output.
func (t Totals) Tokens() int64 { return t.InputTokens + t.OutputTokens }

// Spent is the reported cost plus the estimate.
func (t Totals) Spent() float64 { return t.CostUSD + t.EstimatedUSD }

func (t Totals) add(o Totals) Totals {
	return Totals{
		InputTokens:             t.InputTokens + o.InputTokens,
		OutputTokens:            t.OutputTokens + o.OutputTokens,
		CacheReadTokens:         t.CacheReadTokens + o.CacheReadTokens,
		CacheWriteTokens:        t.CacheWriteTokens + o.CacheWriteTokens,
		CostUSD:                 t.CostUSD + o.CostUSD,
		UnpricedInputTokens:     t.UnpricedInputTokens + o.UnpricedInputTokens,
		UnpricedOutputTokens:    t.UnpricedOutputTokens + o.UnpricedOutputTokens,
		UnpricedCacheReadTokens: t.UnpricedCacheReadTokens + o.UnpricedCacheReadTokens,

		UnpricedCacheWriteTokens:   t.UnpricedCacheWriteTokens + o.UnpricedCacheWriteTokens,
		UnpricedCacheWrite1hTokens: t.UnpricedCacheWrite1hTokens + o.UnpricedCacheWrite1hTokens,
		Turns:                      t.Turns + o.Turns,
		CutTurns:                   t.CutTurns + o.CutTurns,
		EstimatedUSD:               t.EstimatedUSD + o.EstimatedUSD,
	}
}

// sub removes o from t field by field, never below zero (EstimatedUSD is
// not stored and is left alone).
func (t Totals) sub(o Totals) Totals {
	d := func(a, b int64) int64 { return max(a-b, 0) }
	return Totals{
		InputTokens:                d(t.InputTokens, o.InputTokens),
		OutputTokens:               d(t.OutputTokens, o.OutputTokens),
		CacheReadTokens:            d(t.CacheReadTokens, o.CacheReadTokens),
		CacheWriteTokens:           d(t.CacheWriteTokens, o.CacheWriteTokens),
		CostUSD:                    max(t.CostUSD-o.CostUSD, 0),
		UnpricedInputTokens:        d(t.UnpricedInputTokens, o.UnpricedInputTokens),
		UnpricedOutputTokens:       d(t.UnpricedOutputTokens, o.UnpricedOutputTokens),
		UnpricedCacheReadTokens:    d(t.UnpricedCacheReadTokens, o.UnpricedCacheReadTokens),
		UnpricedCacheWriteTokens:   d(t.UnpricedCacheWriteTokens, o.UnpricedCacheWriteTokens),
		UnpricedCacheWrite1hTokens: d(t.UnpricedCacheWrite1hTokens, o.UnpricedCacheWrite1hTokens),
		Turns:                      int(d(int64(t.Turns), int64(o.Turns))),
		CutTurns:                   int(d(int64(t.CutTurns), int64(o.CutTurns))),
		EstimatedUSD:               t.EstimatedUSD,
	}
}

func totals(in, out, cacheRead, cacheWrite, write1h int, cost float64, turns int) Totals {
	nonNeg := func(n int) int64 { return int64(max(n, 0)) }
	t := Totals{
		InputTokens:      nonNeg(in),
		OutputTokens:     nonNeg(out),
		CacheReadTokens:  min(nonNeg(cacheRead), nonNeg(in)),
		CacheWriteTokens: nonNeg(cacheWrite),
		Turns:            turns,
	}
	if cost > 0 && !math.IsInf(cost, 0) {
		t.CostUSD = cost
	} else {
		t.UnpricedInputTokens, t.UnpricedOutputTokens, t.UnpricedCacheReadTokens, t.UnpricedCacheWriteTokens = t.InputTokens, t.OutputTokens, t.CacheReadTokens, t.CacheWriteTokens
		t.UnpricedCacheWrite1hTokens = min(nonNeg(write1h), t.CacheWriteTokens)
	}
	return t
}

// FromEvent is one turn's usage event as totals.
func FromEvent(u *as.Usage) Totals {
	if u == nil {
		return Totals{}
	}
	return totals(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.CacheWrite1hTokens, u.CostUSD, 1)
}

// Part is the share of a turn one model used.
type Part struct {
	Model string
	Usage Totals
}

// Parts splits a turn by model when the agent reported that (the turn is
// counted once, for the model listed first), else it is one part for
// u.Model ("" when unknown).
func Parts(u *as.Usage) []Part {
	if u == nil {
		return nil
	}
	if len(u.Models) == 0 {
		return []Part{{Model: u.Model, Usage: FromEvent(u)}}
	}
	out := make([]Part, 0, len(u.Models))
	for i, m := range u.Models {
		turns := 0
		if i == 0 {
			turns = 1
		}
		out = append(out, Part{Model: m.Model, Usage: totals(m.InputTokens, m.OutputTokens, m.CacheReadTokens, m.CacheWriteTokens, m.CacheWrite1hTokens, m.CostUSD, turns)})
	}
	return out
}

// Entry is one model's part of one turn of one chat.
type Entry struct {
	Chat    string // the chat's id
	Label   string // what the chat is about (its first message), shown in Top chats
	Project string // the project folder (a task's main checkout)
	Agent   string
	Model   string
	Task    string // the agent task id, "" for chats outside tasks
	Usage   Totals
}

// Bounds of stored strings.
const (
	maxField = 512 // project paths, model and agent names, ids
	maxLabel = 80  // runes of a chat's label
)

// clean keeps strings printable (control characters become spaces) and
// bounded: they come from agents, prompts and paths.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// label is the first line of a message, single-spaced and cut to maxLabel runes.
func label(s string) string {
	s = clean(strings.Join(strings.Fields(clean(s, 16*maxLabel)), " "), 4*maxLabel)
	if r := []rune(s); len(r) > maxLabel {
		return string(r[:maxLabel-1]) + "…"
	}
	return s
}
