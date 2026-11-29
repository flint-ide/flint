package usage

import "testing"

func TestBuiltinPriceReproducesClaudeCodesCost(t *testing.T) {
	// testdata/tasks.out.jsonl of the Claude driver: Haiku 5.5, total_cost_usd 0.00487324.
	tot := Totals{
		InputTokens: 10 + 177214 + 12453, OutputTokens: 1219, CacheReadTokens: 177214, CacheWriteTokens: 12453,
		UnpricedInputTokens: 10 + 177214 + 12453, UnpricedOutputTokens: 1219,
		UnpricedCacheReadTokens: 177214, UnpricedCacheWriteTokens: 12453, UnpricedCacheWrite1hTokens: 12453, // usage.cache_creation.ephemeral_1h_input_tokens
	}
	got, ok, left := Prices(nil).estimate("claude-haiku-5-5", tot)
	if !ok || left || !near(got, 0.00487324) {
		t.Errorf("estimate = %v ok=%v leftOut=%v, want 0.00487324", got, ok, left)
	}
}

func TestPriceLookup(t *testing.T) {
	user := Prices{"My-Model": {In: 1, Out: 2}, "claude-opus-5-5": {In: 99, Out: 99}}
	tests := []struct {
		name   string
		prices Prices
		model  string
		in     float64 // 0: unpriced
	}{
		{"longest prefix", nil, "claude-opus-5-5", 4},
		{"unknown point release is unpriced", nil, "claude-opus-5-1", 0},
		{"unknown family member is unpriced", nil, "claude-opus-4-5", 0},
		{"mythos 5", nil, "claude-mythos-5", 10},
		{"alias", nil, "sonnet", 2},
		{"alias with context suffix", nil, "opus[1m]", 4},
		{"user price for an alias target", user, "opus", 99},
		{"undocumented alias", nil, "best", 0},
		{"boundary", nil, "claude-opus-5x", 0},
		{"provider prefix", nil, "us.anthropic.claude-sonnet-5-5", 2},
		{"context suffix", nil, "claude-opus-5-5[1m]", 4},
		{"date suffix", nil, "claude-haiku-4-5-20251001", 1},
		{"at date suffix", nil, "claude-haiku-4-5@20251001", 1},
		{"case", nil, "Claude-Haiku-5-5", 0.10},
		{"unknown", nil, "gpt-5", 0},
		{"empty", nil, "", 0},
		{"user exact name wins", user, "claude-opus-5-5", 99},
		{"user name ignores case", user, "my-model", 1},
		{"user wins on the normalised name", user, "claude-opus-5-5[1m]", 99},
		{"table still applies", user, "claude-haiku-5-5", 0.10},
	}
	for _, tt := range tests {
		pr, ok := tt.prices.lookup(tt.model)
		if ok != (tt.in != 0) || pr.In != tt.in {
			t.Errorf("%s: lookup(%q) = %+v, %v; want input price %v", tt.name, tt.model, pr, ok, tt.in)
		}
	}
}

func TestEstimateKinds(t *testing.T) {
	tot := Totals{UnpricedInputTokens: 1_000_000, UnpricedOutputTokens: 1_000_000, UnpricedCacheReadTokens: 500_000, UnpricedCacheWriteTokens: 200_000}
	tests := []struct {
		name  string
		price Price
		usd   float64
		left  bool
	}{
		{"all four kinds", Price{In: 1, Out: 10, CacheRead: 0.1, CacheWrite: 2}, 0.3 + 10 + 0.05 + 0.4, false},
		{"no cache write price: writes cost as input", Price{In: 1, Out: 10, CacheRead: 0.1}, 0.5 + 10 + 0.05, false},
		{"no cache read price: reads left out", Price{In: 1, Out: 10, CacheWrite: 2}, 0.3 + 10 + 0.4, true},
	}
	for _, tt := range tests {
		got, ok, left := Prices{"m": tt.price}.estimate("m", tot)
		if !ok || left != tt.left || !near(got, tt.usd) {
			t.Errorf("%s: %v ok=%v left=%v, want %v left=%v", tt.name, got, ok, left, tt.usd, tt.left)
		}
	}
	if _, ok, _ := Prices(nil).estimate("gpt-5", tot); ok {
		t.Error("an unknown model has no estimate")
	}
}

func TestBuiltinTable(t *testing.T) {
	tests := []struct {
		model                  string
		in, out, read, w5, w1h float64
	}{
		{"claude-fable-5-2", 8, 40, 0.20, 10, 16},
		{"claude-mythos-5-2", 8, 40, 0.20, 10, 16},
		{"claude-fable-5-1", 10, 50, 0.25, 12.5, 20},
		{"claude-fable-5", 10, 50, 1, 12.5, 20},
		{"claude-opus-5-5", 4, 20, 0.20, 5, 8},
		{"claude-opus-5", 5, 25, 0.50, 6.25, 10},
		{"claude-opus-4-6", 5, 25, 0.50, 6.25, 10},
		{"claude-sonnet-5-5", 2, 10, 0.10, 2.5, 4},
		{"claude-sonnet-5", 2, 10, 0.20, 2.5, 4},
		{"claude-sonnet-4-6", 3, 15, 0.30, 3.75, 6},
		{"claude-haiku-5-5", 0.10, 0.50, 0.01, 0.125, 0.2},
		{"claude-haiku-4-5", 1, 5, 0.10, 1.25, 2},
	}
	for _, tt := range tests {
		pr, ok := Prices(nil).lookup(tt.model)
		want := Price{In: tt.in, Out: tt.out, CacheRead: tt.read, CacheWrite: tt.w5, CacheWrite1h: tt.w1h}
		if !ok || !near(pr.In, want.In) || !near(pr.Out, want.Out) || !near(pr.CacheRead, want.CacheRead) || !near(pr.CacheWrite, want.CacheWrite) || !near(pr.CacheWrite1h, want.CacheWrite1h) {
			t.Errorf("%s = %+v, want %+v", tt.model, pr, want)
		}
	}
	if len(builtin) != len(tests)+4 { // + mythos 5-1 and 5, opus 4-7 and 4-8
		t.Errorf("table has %d models, the verified list %d", len(builtin), len(tests)+4)
	}
}

func TestEstimateSplitsCacheWritesByLifetime(t *testing.T) {
	pr := Prices{"m": {In: 1, Out: 10, CacheRead: 0.1, CacheWrite: 1.25, CacheWrite1h: 2}}
	tot := Totals{UnpricedInputTokens: 1_000_000, UnpricedCacheWriteTokens: 600_000, UnpricedCacheWrite1hTokens: 200_000}
	got, ok, _ := pr.estimate("m", tot)
	if want := 0.4 + 0.4*1.25 + 0.2*2; !ok || !near(got, want) {
		t.Errorf("split: %v, want %v", got, want)
	}
	tot.UnpricedCacheWrite1hTokens = 0 // no split: everything at the five-minute rate
	got, _, _ = pr.estimate("m", tot)
	if want := 0.4 + 0.6*1.25; !near(got, want) {
		t.Errorf("unsplit: %v, want %v", got, want)
	}
	// A settings price has one write price for both lifetimes.
	got, _, _ = Prices{"m": {In: 1, CacheWrite: 3}}.estimate("m", Totals{UnpricedInputTokens: 1_000_000, UnpricedCacheWriteTokens: 1_000_000, UnpricedCacheWrite1hTokens: 500_000})
	if !near(got, 3) {
		t.Errorf("settings price: %v, want 3", got)
	}
}

func TestBuiltinPricesIsACopy(t *testing.T) {
	p := BuiltinPrices()
	delete(p, "claude-opus-5-5")
	if _, ok := Prices(nil).lookup("claude-opus-5-5"); !ok {
		t.Error("changing the copy changed the table")
	}
}
