package usage

import (
	"regexp"
	"strings"
)

// Price is what a model costs, in USD per million tokens. CacheRead prices
// cached input; 0 leaves cached tokens out of estimates (they cost a
// fraction of fresh input, so the input price would overstate them).
// CacheWrite prices tokens written to the prompt cache with the five-minute
// lifetime (the one Claude Code uses unless told otherwise) and CacheWrite1h
// those written with the one-hour lifetime (0: the CacheWrite price; only
// the built-in prices have one, settings take a single write price). With
// CacheWrite 0, cache writes are priced as fresh input.
type Price struct {
	In           float64 `json:"in"`
	Out          float64 `json:"out"`
	CacheRead    float64 `json:"cacheRead,omitempty"`
	CacheWrite   float64 `json:"cacheWrite,omitempty"`
	CacheWrite1h float64 `json:"-"` // built-in prices only
}

// Prices maps model names to prices: the user's prices from settings, which
// win over the built-in list (see BuiltinPrices).
type Prices map[string]Price

// builtin is Anthropic's first-party list price per million tokens, by exact
// normalised model id (no prefix matching: a point release the list does not
// name is unpriced, not priced as its parent). Cache writes cost 1.25x the
// input price for the five-minute lifetime and 2x for the one-hour one.
// Haiku 5.5's long-prompt tier (prompts above 100K tokens: input 0.50,
// output 2.50) is not applied: the store does not know the prompt size of a
// call, so its base tier is used. Add a row only for a price that was checked.
var builtin = map[string]Price{
	"claude-fable-5-2":  cached(8, 40, 0.20),
	"claude-mythos-5-2": cached(8, 40, 0.20),
	"claude-fable-5-1":  cached(10, 50, 0.25),
	"claude-mythos-5-1": cached(10, 50, 0.25),
	"claude-fable-5":    cached(10, 50, 1.00),
	"claude-mythos-5":   cached(10, 50, 1.00),
	"claude-opus-5-5":   cached(4, 20, 0.20),
	"claude-opus-5":     cached(5, 25, 0.50),
	"claude-opus-4-8":   cached(5, 25, 0.50),
	"claude-opus-4-7":   cached(5, 25, 0.50),
	"claude-opus-4-6":   cached(5, 25, 0.50),
	"claude-sonnet-5-5": cached(2, 10, 0.10),
	"claude-sonnet-5":   cached(2, 10, 0.20),
	"claude-sonnet-4-6": cached(3, 15, 0.30),
	"claude-haiku-5-5":  cached(0.10, 0.50, 0.01),
	"claude-haiku-4-5":  cached(1, 5, 0.10),
}

// cached is a price whose cache writes follow from the input price.
func cached(in, out, read float64) Price {
	return Price{In: in, Out: out, CacheRead: read, CacheWrite: in * 1.25, CacheWrite1h: in * 2}
}

// aliases are the short names Flint's model tiers pass to Claude Code
// (agent.DefaultTiers), mapped to the id this Claude Code resolves them to.
// Claude Code itself reports full ids, so these only price a row recorded
// under the requested name; update them when the tiers' models change.
var aliases = map[string]string{
	"opus":   "claude-opus-5-5",
	"sonnet": "claude-sonnet-5-5",
	"haiku":  "claude-haiku-5-5",
}

// BuiltinPrices is a copy of the built-in list, by model id.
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
// the normalised name, then the built-in price of the normalised name (or of
// the id a documented alias stands for). Nothing else matches.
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
	if id, ok := aliases[n]; ok {
		n = id
		if pr, ok := p.exact(n); ok {
			return pr, true
		}
	}
	pr, ok := builtin[n]
	return pr, ok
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
	write1h := min(t.UnpricedCacheWrite1hTokens, write)
	write5m := write - write1h
	if pr.CacheWrite == 0 { // priced as fresh input
		fresh, write5m, write1h = fresh+write, 0, 0
	}
	price1h := pr.CacheWrite1h
	if price1h == 0 {
		price1h = pr.CacheWrite
	}
	usd = float64(fresh)*pr.In + float64(t.UnpricedOutputTokens)*pr.Out +
		float64(write5m)*pr.CacheWrite + float64(write1h)*price1h
	if read > 0 {
		if pr.CacheRead > 0 {
			usd += float64(read) * pr.CacheRead
		} else {
			cacheLeftOut = true
		}
	}
	return usd / 1e6, true, cacheLeftOut
}
