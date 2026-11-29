package usage

import (
	"regexp"
	"strings"
)

// Price is what a model costs, in USD per million tokens. CacheRead prices
// cached input; 0 leaves cached tokens out of estimates (they cost a
// fraction of fresh input, so the input price would overstate them).
// CacheWrite prices tokens written to the prompt cache; 0 prices them as
// fresh input.
type Price struct {
	In         float64 `json:"in"`
	Out        float64 `json:"out"`
	CacheRead  float64 `json:"cacheRead,omitempty"`
	CacheWrite float64 `json:"cacheWrite,omitempty"`
}

// Prices maps model names to prices: the user's prices from settings, which
// win over the built-in list (see BuiltinPrices).
type Prices map[string]Price

// builtin is Anthropic's first-party list price per million tokens, by model
// id prefix (longest match at a "-" boundary wins). Cache write is the
// one-hour price, the cache Claude Code writes. A model that is not here is
// unpriced, never guessed: add a row only for a price that was checked.
var builtin = map[string]Price{
	"claude-fable-5-2":  {In: 8, Out: 40, CacheRead: 0.20, CacheWrite: 16},
	"claude-mythos-5-2": {In: 8, Out: 40, CacheRead: 0.20, CacheWrite: 16},
	"claude-fable-5-1":  {In: 10, Out: 50, CacheRead: 1, CacheWrite: 20},
	"claude-mythos-5-1": {In: 10, Out: 50, CacheRead: 1, CacheWrite: 20},
	"claude-fable-5":    {In: 10, Out: 50, CacheRead: 1, CacheWrite: 20},
	"claude-opus-5-5":   {In: 4, Out: 20, CacheRead: 0.20, CacheWrite: 8},
	"claude-opus-5":     {In: 5, Out: 25, CacheRead: 0.50, CacheWrite: 10},
	"claude-opus-4-8":   {In: 5, Out: 25, CacheRead: 0.50, CacheWrite: 10},
	"claude-opus-4-7":   {In: 5, Out: 25, CacheRead: 0.50, CacheWrite: 10},
	"claude-opus-4-6":   {In: 5, Out: 25, CacheRead: 0.50, CacheWrite: 10},
	"claude-sonnet-5-5": {In: 2, Out: 10, CacheRead: 0.10, CacheWrite: 4},
	"claude-sonnet-5":   {In: 2, Out: 10, CacheRead: 0.20, CacheWrite: 4},
	"claude-sonnet-4-6": {In: 3, Out: 15, CacheRead: 0.30, CacheWrite: 6},
	"claude-haiku-5-5":  {In: 0.10, Out: 0.50, CacheRead: 0.01, CacheWrite: 0.20},
	"claude-haiku-4-5":  {In: 1, Out: 5, CacheRead: 0.10, CacheWrite: 2},
}

// BuiltinPrices is a copy of the built-in list, by model id prefix.
func BuiltinPrices() Prices {
	out := make(Prices, len(builtin))
	for k, v := range builtin {
		out[k] = v
	}
	return out
}

var dateSuffix = regexp.MustCompile(`[-@]\d{8}$`)

// normalize reduces a model name to the id the list is keyed by: lower
// case, without a provider prefix ("us.anthropic.claude-…"), a "[1m]" style
// suffix or a date suffix.
func normalize(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.Index(m, "claude-"); i > 0 {
		m = m[i:]
	}
	if i := strings.IndexByte(m, '['); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	return dateSuffix.ReplaceAllString(m, "")
}

func (p Prices) exact(model string) (Price, bool) {
	if pr, ok := p[model]; ok {
		return pr, true
	}
	for name, pr := range p {
		if strings.EqualFold(strings.TrimSpace(name), model) {
			return pr, true
		}
	}
	return Price{}, false
}

// lookup finds model's price: the user's price for the exact name, then for
// the normalised name, then the longest built-in prefix of the normalised
// name that ends at a "-" boundary.
func (p Prices) lookup(model string) (Price, bool) {
	if strings.TrimSpace(model) == "" {
		return Price{}, false
	}
	if pr, ok := p.exact(model); ok {
		return pr, true
	}
	n := normalize(model)
	if pr, ok := p.exact(n); ok {
		return pr, true
	}
	for cut := n; cut != ""; {
		if pr, ok := builtin[cut]; ok {
			return pr, true
		}
		i := strings.LastIndexByte(cut, '-')
		if i < 0 {
			break
		}
		cut = cut[:i]
	}
	return Price{}, false
}

// estimate prices t's unpriced tokens for model; ok is false without a
// price, cacheLeftOut when cached tokens had no cache-read price.
func (p Prices) estimate(model string, t Totals) (usd float64, ok, cacheLeftOut bool) {
	if t.UnpricedInputTokens+t.UnpricedOutputTokens == 0 {
		return 0, false, false
	}
	pr, ok := p.lookup(model)
	if !ok {
		return 0, false, false
	}
	read := min(t.UnpricedCacheReadTokens, t.UnpricedInputTokens)
	write := min(t.UnpricedCacheWriteTokens, t.UnpricedInputTokens-read)
	fresh := t.UnpricedInputTokens - read - write
	if pr.CacheWrite == 0 { // priced as fresh input
		fresh, write = fresh+write, 0
	}
	usd = float64(fresh)*pr.In + float64(t.UnpricedOutputTokens)*pr.Out + float64(write)*pr.CacheWrite
	if read > 0 {
		if pr.CacheRead > 0 {
			usd += float64(read) * pr.CacheRead
		} else {
			cacheLeftOut = true
		}
	}
	return usd / 1e6, true, cacheLeftOut
}
